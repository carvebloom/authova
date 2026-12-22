"""Opt-in, isolated primary loss and quorum loss campaign. No host ports."""

import json
import os
import secrets
import subprocess
import tempfile
import time
import uuid
from pathlib import Path

MYSQL = "mysql:8.4.11"
VALKEY = "valkey/valkey:9.1-alpine"
TOOL = "alpine:3.23"


def docker(*args, stdin=None, optional=False):
    r = subprocess.run(
        ["docker", *args], input=stdin, text=True, capture_output=True, timeout=45
    )
    if r.returncode and not optional:
        raise RuntimeError(f"docker {args[0]} exited {r.returncode}")
    return r.stdout.strip() if not r.returncode else None


def wait(label, predicate, seconds=60):
    start = time.monotonic()
    while time.monotonic() - start < seconds:
        if predicate():
            print(label, round(time.monotonic() - start, 3), flush=True)
            return
        time.sleep(0.4)
    raise RuntimeError(label)


def check(ok, label):
    if not ok:
        raise RuntimeError(label)


def prepare(root):
    arch = docker("image", "inspect", TOOL, "--format", "{{.Architecture}}")
    subprocess.run(
        ["go", "build", "-trimpath", "-o", root / "router", "./cmd/authova-router"],
        check=True,
        env=dict(os.environ, GOARCH=arch, GOOS="linux", CGO_ENABLED="0"),
        timeout=180,
    )
    (root / "openssl.cnf").write_text("""[req]
distinguished_name=dn
x509_extensions=ext
[dn]
[ext]
basicConstraints=critical,CA:TRUE
subjectAltName=DNS:localhost,IP:127.0.0.1
""")
    subprocess.run(
        [
            "openssl",
            "req",
            "-x509",
            "-newkey",
            "rsa:2048",
            "-nodes",
            "-days",
            "1",
            "-config",
            "openssl.cnf",
            "-subj",
            "/CN=localhost",
            "-keyout",
            "key",
            "-out",
            "crt",
        ],
        cwd=root,
        stderr=subprocess.DEVNULL,
        check=True,
    )
    # Only disposable credentials inside a 0700 parent, shared with fixture UIDs.
    for file in ("key", "crt"):
        (root / file).chmod(0o444)
    (root / "pw").write_text(secrets.token_hex(16))
    (root / "pw").chmod(0o600)


class Lab:
    def __init__(self, root):
        self.root = root
        self.name = "avha-" + secrets.token_hex(6)
        self.net = docker("network", "create", "--internal", self.name)
        self.ids = {}

    def start(self, name, image, *args, share=None):
        network = "container:" + self.ids[share] if share else self.net
        opts = [] if share else ["--hostname", self.name + name]
        if image == MYSQL:
            opts.extend(["--tmpfs", "/var/lib/mysql:size=768m"])
        self.ids[name] = docker(
            "run",
            "-d",
            "--pull=never",
            "--network",
            network,
            *opts,
            "--name",
            self.name + name,
            "-v",
            f"{self.root}:/lab:ro",
            image,
            *args,
        )

    def ip(self, name):
        return docker(
            "inspect",
            self.ids[name],
            "--format",
            "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}",
        )

    def router_alive(self, name):
        state = docker("inspect", self.ids[name], "--format", "{{.State.Running}}")
        check(state == "true", "router exited")
        return True

    def kill(self, name):
        docker("kill", self.ids[name])

    def close(self):
        for ident in reversed(list(self.ids.values())):
            docker("rm", "-fv", ident)
        docker("network", "rm", self.net)
        print("owned cleanup PASS", flush=True)

    def router(self, kind, group, observers, targets, client):
        monitor = dict(
            User="probe",
            PasswordFile="/lab/pw",
            ServerName="localhost",
        )
        cfg = dict(
            Kind=kind,
            Group=group,
            Observers=observers,
            Monitor=monitor,
            CAFile="/lab/crt",
            Listen="127.0.0.1:13306" if kind == "mysql" else "127.0.0.1:16379",
        )
        if targets:
            cfg.update(Targets=targets, DataMonitor=monitor, EpochFile="/tmp/epoch")
        (self.root / kind).write_text(json.dumps(cfg))
        self.start(kind, TOOL, "/lab/router", "/lab/" + kind, share=client)


def mysql(lab):
    group = str(uuid.uuid4())
    nodes = ["m1", "m2", "m3"]
    seeds = ",".join(lab.name + n + ":33061" for n in nodes)
    for i, n in enumerate(nodes, 1):
        lab.start(
            n,
            MYSQL,
            "sh",
            "-ec",
            '''export MYSQL_ALLOW_EMPTY_PASSWORD=yes MYSQL_ROOT_HOST=localhost
exec docker-entrypoint.sh mysqld "$@"''',
            "sh",
            f"--server-id={i}",
            "--gtid-mode=ON",
            "--enforce-gtid-consistency=ON",
            "--plugin-load-add=group_replication.so",
            "--loose-group-replication-recovery-use-ssl=ON",
            "--loose-group-replication-start-on-boot=OFF",
            "--loose-group-replication-member-expel-timeout=1",
            "--loose-group-replication-consistency=BEFORE_ON_PRIMARY_FAILOVER",
            f"--loose-group-replication-group-name={group}",
            f"--loose-group-replication-group-seeds={seeds}",
            f"--loose-group-replication-local-address={lab.name + n}:33061",
            "--ssl-ca=/lab/crt",
            "--ssl-cert=/lab/crt",
            "--ssl-key=/lab/key",
        )
    pw = (lab.root / "pw").read_text()

    def sql(n, query, optional=False):
        return docker(
            "exec",
            "-i",
            lab.ids[n],
            "mysql",
            "-NBr",
            "-uroot",
            stdin=query,
            optional=optional,
        )

    for i, n in enumerate(nodes, 1):

        def started():
            check(
                docker("inspect", lab.ids[n], "--format", "{{.State.Running}}")
                == "true",
                "mysql exited",
            )
            return sql(n, "SELECT @@global.skip_networking", True) == "0"

        wait("MySQL startup " + n, started)
        # The image entrypoint records its own initialization transactions.
        # This runs on each new, private tmpfs before it joins the group.
        sql(n, "RESET BINARY LOGS AND GTIDS")
        sql(
            n,
            f"""SET SQL_LOG_BIN=0;
CREATE USER 'joiner'@'%' IDENTIFIED BY '{pw}';
GRANT REPLICATION SLAVE ON *.* TO 'joiner'@'%';
CHANGE REPLICATION SOURCE TO SOURCE_USER='joiner',SOURCE_PASSWORD='{pw}'
FOR CHANNEL 'group_replication_recovery';""",
        )
        sql(
            n,
            ("SET GLOBAL group_replication_bootstrap_group=ON;" if i == 1 else "")
            + "START GROUP_REPLICATION; SET GLOBAL group_replication_bootstrap_group=OFF;",
        )
        wait(
            "ONLINE " + n,
            lambda: sql(
                n,
                "SELECT COUNT(*) FROM performance_schema.replication_group_members WHERE MEMBER_STATE='ONLINE'",
            )
            == str(i),
        )
    sql(
        "m1",
        f"""CREATE USER 'probe'@'%' IDENTIFIED BY '{pw}' REQUIRE SSL;
GRANT SELECT ON performance_schema.replication_group_members TO 'probe'@'%';
GRANT SELECT ON performance_schema.replication_group_member_stats TO 'probe'@'%';
CREATE DATABASE witness; CREATE TABLE witness.events (id INT PRIMARY KEY);
CREATE USER 'writer'@'%' IDENTIFIED BY '{pw}' REQUIRE SSL;
GRANT SELECT,INSERT ON witness.events TO 'writer'@'%';""",
    )
    lab.start("mc", MYSQL, "sleep", "600")
    lab.router("mysql", group, [lab.ip(n) + ":3306" for n in nodes], None, "mc")

    def client(query):
        return docker(
            "exec",
            "-i",
            lab.ids["mc"],
            "sh",
            "-ec",
            """MYSQL_PWD="$(cat /lab/pw)" exec mysql -NBr --connect-timeout=2 --ssl-mode=VERIFY_IDENTITY --ssl-ca=/lab/crt -uwriter -h127.0.0.1 -P13306""",
            stdin=query,
            optional=True,
        )

    wait("mysql primary", lambda: client("SELECT @@server_id") == "1")
    check(client("INSERT INTO witness.events VALUES (1)") == "", "mysql first write")
    lab.kill("m1")
    wait("mysql auto-promoted", lambda: client("SELECT @@server_id") in {"2", "3"})
    check(
        client(
            "INSERT INTO witness.events VALUES (2); SELECT SUM(id) FROM witness.events"
        )
        == "3",
        "mysql data",
    )
    promoted = int(client("SELECT @@server_id"))
    lab.kill("m" + str(5 - promoted))
    wait(
        "mysql minority closed",
        lambda: client("SELECT 1") is None and lab.router_alive("mysql"),
        10,
    )
    check(sql("m" + str(promoted), "SELECT 1") == "1", "surviving mysql unavailable")


def valkey(lab):
    pw = (lab.root / "pw").read_text()
    tls = """port 0
tls-cert-file /lab/crt
tls-key-file /lab/key
tls-ca-cert-file /lab/crt
tls-auth-clients no
tls-replication yes
"""

    def start(n, cfg, sentinel=False):
        grants = "+sentinel|master +sentinel|myid" if sentinel else "+role"
        acl = f"user probe on >{pw} -@all +hello +ping +client|setinfo {grants}\n"
        (lab.root / n).write_text(tls + cfg + acl)
        lab.start(
            n,
            VALKEY,
            "sh",
            "-ec",
            f"cp /lab/{n} /tmp/node.conf; exec valkey-server /tmp/node.conf"
            + (" --sentinel" if sentinel else ""),
        )

    def cli(n, port, *args):
        return docker(
            "exec",
            lab.ids[n],
            "sh",
            "-ec",
            '''VALKEYCLI_AUTH="$(cat /lab/pw)" exec valkey-cli --tls --cacert /lab/crt --sni localhost --raw "$@"''',
            "sh",
            "-p",
            str(port),
            *args,
            optional=True,
        )

    start("v1", f"tls-port 6379\nrequirepass {pw}\nrepl-diskless-sync-delay 0\n")
    primary = lab.ip("v1")
    start(
        "v2",
        f"tls-port 6379\nrequirepass {pw}\nmasterauth {pw}\nreplicaof {primary} 6379\n",
    )
    wait(
        "Valkey synced",
        lambda: "master_link_status:up"
        in (cli("v2", 6379, "info", "replication") or ""),
    )
    nodes = ["s1", "s2", "s3"]
    for n in nodes:
        start(
            n,
            f"""tls-port 26379
requirepass {pw}
sentinel monitor av {primary} 6379 2
sentinel auth-pass av {pw}
sentinel down-after-milliseconds av 2000
sentinel failover-timeout av 12000
""",
            True,
        )
    lab.start("vc", VALKEY, "sleep", "600")
    lab.router(
        "valkey",
        "av",
        [lab.ip(n) + ":26379" for n in nodes],
        [lab.ip(n) + ":6379" for n in ["v1", "v2"]],
        "vc",
    )

    def client(*args):
        return cli("vc", 16379, *args)

    def epoch():
        return docker("exec", lab.ids["valkey"], "cat", "/tmp/epoch")

    wait(
        "sentinels ready",
        lambda: all(
            (cli(n, 26379, "sentinel", "ckquorum", "av") or "").startswith("OK 3")
            for n in nodes
        ),
    )
    wait("valkey primary", lambda: client("PING") == "PONG")
    old = epoch()
    check(client("SET", "before", "ok") == "OK", "valkey write")
    wait("replica witness", lambda: cli("v2", 6379, "GET", "before") == "ok")
    lab.kill("v1")
    wait("valkey auto-promoted", lambda: client("GET", "before") == "ok")
    check(
        old != epoch()
        and client("SET", "after", "new") == "OK"
        and client("GET", "after") == "new",
        "valkey promotion",
    )
    for n in nodes[:2]:
        lab.kill(n)
    wait(
        "sentinel minority closed",
        lambda: client("PING") is None and lab.router_alive("valkey"),
        10,
    )
    check(cli("v2", 6379, "PING") == "PONG", "surviving Valkey unavailable")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="avha-") as folder:
        root = Path(folder) / "fixture"
        root.mkdir(mode=0o755)
        prepare(root)
        for campaign in (mysql, valkey):
            lab = Lab(root)
            try:
                campaign(lab)
            finally:
                lab.close()
    print("automatic failover PASS")
