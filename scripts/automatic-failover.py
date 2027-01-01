"""Isolated primary loss and quorum loss. Only --browser publishes a loopback BFF."""

import argparse
from concurrent.futures import ThreadPoolExecutor
import threading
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
            elapsed = time.monotonic() - start
            print(label, round(elapsed, 3), flush=True)
            limits = {"mysql auto-promoted": 15, "second mysql election": 15,
                      "valkey auto-promoted": 5, "second Valkey election": 5}
            if label in limits:
                verdict = "PASS" if elapsed <= limits[label] else "MISS"
                print("recovery objective", label, limits[label], verdict, flush=True)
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
        timeout=300,
    )
    (root / "openssl.cnf").write_text("""[req]
distinguished_name=dn
x509_extensions=ext
[dn]
[ext]
basicConstraints=critical,CA:TRUE
subjectAltName=DNS:localhost,DNS:edge,IP:127.0.0.1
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
    def __init__(self, root, browser=False, process_loss=False):
        self.process_loss = process_loss
        self.browser = browser
        self.root = root
        self.name = "avha-" + secrets.token_hex(6)
        # Explicit IPAM allows reconnecting a voter to its exact original IP.
        subnet = f"10.{secrets.randbelow(240) + 10}.{secrets.randbelow(256)}.0/24"
        self.prefix = subnet.removesuffix("0/24")
        self.net = docker(
            "network", "create", "--internal", "--subnet", subnet, self.name
        )
        self.ids = {}

    def start(self, name, image, *args, share=None):
        if self.process_loss and name in ("m1", "m2", "m3"):
            # Keep the IP and TCP stack alive after SIGKILL of mysqld.
            # Node loss (the default) also tears down the network endpoint.
            share = "host-" + name
            self.start(share, TOOL, "sleep", "600")
        network = "container:" + self.ids[share] if share else self.net
        opts = [] if share else ["--hostname", self.name + name]
        # MySQL uses a fresh anonymous volume to retain the same GTID history
        # across container restart. Cleanup removes it by the owning CID.
        endpoint = name.removeprefix("host-")
        if not share and endpoint in ("m1", "m2", "m3", "v1", "v2", "s1", "s2", "s3"):
            opts.extend(
                [
                    "--ip",
                    self.prefix
                    + str({"m": 10, "v": 20, "s": 30}[endpoint[0]] + int(endpoint[1])),
                ]
            )
        if name == "vc" and self.browser:
            opts.extend(["-p", "127.0.0.1::8090"])
            network = "bridge"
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

        if name == "vc" and self.browser:
            docker("network", "connect", self.net, self.ids[name])

    def stats(self, kind):
        body = docker(
            "exec", self.ids[kind], "wget", "-qO-", f"http://{self.metrics_address(kind)}/metrics"
        )
        return {
            key: float(value)
            for key, value in (line.split() for line in body.splitlines())
        }

    def refusal(self, kind, request):
        def blocked():
            stat = self.stats(kind)
            return (
                stat["authova_router_writer_available"] == 0
                and stat.get('authova_router_state{reason="insufficient_votes"}') == 1
            )

        wait(kind + " minority closed", blocked, 12)
        key = "authova_router_no_writer_rejections_total"
        before = self.stats(kind)[key]
        check(request() is None, kind + " client unexpectedly succeeded")
        check(
            self.stats(kind)[key] == before + 1 and blocked(),
            kind + " missing router refusal",
        )
        self.router_alive(kind)

    def restart(self, name, ip):
        docker("start", self.ids[name])
        check(self.ip(name) == ip, "private endpoint changed")

    def ip(self, name):
        if "host-" + name in self.ids:
            name = "host-" + name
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
        try:
            if hasattr(self, "actor"):
                self.actor.close()
        finally:
            removed = [
                docker("rm", "-fv", i, optional=True) == i
                for i in reversed(list(self.ids.values()))
            ]
            docker("network", "rm", self.net)
            check(all(removed), "incomplete fixture cleanup")
        print("owned cleanup PASS", flush=True)

    def metrics_address(self, kind):
        # Browser mode puts both routers in the Console network namespace.
        return "127.0.0.1:19081" if self.browser and kind == "mysql" else "127.0.0.1:19080"

    def router(self, kind, group, observers, targets, client):
        monitor = dict(
            User="probe",
            PasswordFile="/lab/pw",
            ServerName="localhost",
        )
        cfg = dict(
            Kind=kind,
            MetricsListen=self.metrics_address(kind),
            Group=group,
            Policy=dict(ProbeIntervalMS=400, ProbeTimeoutMS=330, LeaseMS=1200),
            Observers=observers,
            Monitor=monitor,
            CAFile="/lab/crt",
            Listen="127.0.0.1:13306" if kind == "mysql" else "127.0.0.1:16379",
        )
        if targets:
            cfg.update(Targets=targets, DataMonitor=monitor, EpochFile="/tmp/epoch")
        (self.root / kind).write_text(json.dumps(cfg))
        self.start(kind, TOOL, "/lab/router", "/lab/" + kind, share=client)


def fail_under_reads(lab, node, read, expected, promoted):
    # Only disposable read probes may retry. Never replay a mutation on loss.
    stop = threading.Event()
    started = [threading.Event() for _ in range(4)]

    def reader(ready):
        success = refused = 0
        while not stop.is_set():
            value = read()
            if value is None:
                refused += 1
            elif value == expected:
                success += 1
                ready.set()
            else:
                raise RuntimeError("incorrect failover witness")
            stop.wait(0.08)
        return success, refused

    with ThreadPoolExecutor(max_workers=len(started) + 1) as pool:
        futures = [pool.submit(reader, ready) for ready in started]
        try:
            check(all(event.wait(10) for event in started), "concurrent readers")
            loss_started = time.monotonic()
            lab.kill(node)
            recovery = None
            if node == "m1" and lab.browser:
                recovery = pool.submit(lab.actor.command, "mysql-read")
            promoted(loss_started)
            check(read() == expected, "post-election witness")
        finally:
            stop.set()
        if recovery:
            recovery.result()
        results = [f.result() for f in futures]
        print(node, "concurrent reads", sum(r[0] for r in results),
              "unavailable", sum(r[1] for r in results), flush=True)


def mysql(lab, template=False, *, grace=0):
    # Exercise the actual deployable option file, never a live MySQL server.
    profile = "mysql-fast-failover.cnf"
    (lab.root / profile).write_bytes((Path("deploy/ha") / profile).read_bytes())
    (lab.root / profile).chmod(0o444)
    options = ["--loose-group-replication-member-expel-timeout=1"] if grace else [
        "--defaults-extra-file=/lab/" + profile
    ]
    print("mysql expel grace seconds", grace, flush=True)
    group = str(uuid.uuid4())
    nodes = ["m1", "m2", "m3"]
    # Use the reserved address for each voter even when its container exits
    # and Docker removes the corresponding DNS record.
    peers = {n: lab.prefix + str(10 + i) + ":33061" for i, n in enumerate(nodes, 1)}
    seeds = ",".join(peers.values())
    for i, n in enumerate(nodes, 1):
        lab.start(
            n,
            MYSQL,
            "sh",
            "-ec",
            '''export MYSQL_ALLOW_EMPTY_PASSWORD=yes MYSQL_ROOT_HOST=localhost
if [ -d /var/lib/mysql/mysql ]; then set -- "$@" --super-read-only=ON; fi
exec docker-entrypoint.sh mysqld "$@"''',
            "sh",
            *options,
            f"--server-id={i}",
            "--gtid-mode=ON",
            "--enforce-gtid-consistency=ON",
            "--plugin-load-add=group_replication.so",
            "--loose-group-replication-recovery-use-ssl=ON",
            "--loose-group-replication-start-on-boot=OFF",
            "--loose-group-replication-consistency=BEFORE_ON_PRIMARY_FAILOVER",
            f"--loose-group-replication-group-name={group}",
            f"--loose-group-replication-group-seeds={seeds}",
            f"--loose-group-replication-local-address={peers[n]}",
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
        check(
            sql(n, "SELECT @@group_replication_member_expel_timeout,@@group_replication_consistency")
            == f"{grace}\tBEFORE_ON_PRIMARY_FAILOVER", "unexpected replication policy",
        )
        # The image entrypoint records its own initialization transactions.
        # This runs on each new, private anonymous volume before it joins the group.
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
    if lab.browser:
        valkey(lab, template=True)
    lab.start("mc", MYSQL, "sleep", "600", share="vc" if lab.browser else None)
    lab.router("mysql", group, [lab.ip(n) + ":3306" for n in nodes], None, "vc" if lab.browser else "mc")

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
    if template:
        from ha_template import exercise

        valkey(lab, template=True)
        exercise(lab, sql, docker, wait, check, TOOL)
        return
    if lab.browser:
        from failover_browser import Browser

        lab.actor = Browser(lab, docker, wait, check)
        lab.actor.start(replicated=True)

    # A short stall must not cause a new writer or drop a member.
    docker("pause", lab.ids["m1"])
    try:
        time.sleep(2)
    finally:
        docker("unpause", lab.ids["m1"])
    wait("mysql short stall recovered", lambda: client("SELECT @@server_id") == "1")
    check(lab.stats("mysql")["authova_router_writer_changes_total"] == 0
          and all(sql(n, "SELECT COUNT(*) FROM performance_schema.replication_group_members "
                     "WHERE MEMBER_STATE='ONLINE'") == "3" for n in nodes),
          "unexpected election during short stall")

    write_times = []

    def witness(start, number, total):
        # Never retry a write, even if the connection is lost after commit.
        check(client(f"INSERT INTO witness.events VALUES ({number}); "
                     "SELECT SUM(id) FROM witness.events") == str(total), "mysql witness")
        elapsed = time.monotonic() - start
        write_times.append(elapsed)
        print("mysql kill to write/readback", len(write_times), round(elapsed, 3), flush=True)

    def first_promotion(started):
        # Observe one surviving member separately. It cannot authorize routing:
        # require the existing quorum router and verified TLS client too.
        start = time.monotonic()
        reported = set()

        def observed():
            row = sql("m2", f"""SELECT
                COUNT(IF(MEMBER_ID='{original_uuid}',1,NULL)),
                COUNT(IF(MEMBER_ID='{original_uuid}' AND MEMBER_STATE='UNREACHABLE',1,NULL)),
                COUNT(IF(MEMBER_ID<>'{original_uuid}' AND MEMBER_ROLE='PRIMARY'
                    AND MEMBER_STATE='ONLINE',1,NULL))
                FROM performance_schema.replication_group_members""", True)
            if row is None:
                return False
            present, suspected, primary = map(int, row.split())
            for event, ready in (("unreachable", suspected), ("removed", not present)):
                if ready and event not in reported:
                    print("mysql secondary observed old primary", event,
                          round(time.monotonic() - start, 3), flush=True)
                    reported.add(event)
            return primary == 1

        with ThreadPoolExecutor(max_workers=1) as pool:
            election = pool.submit(wait, "mysql secondary observed new primary", observed)
            wait("mysql auto-promoted", lambda: client("SELECT @@server_id") in {"2", "3"})
            election.result()
        witness(started, 2, 3)

    original_uuid = str(uuid.UUID(sql("m1", "SELECT @@server_uuid")))
    previous = lab.ip("m1")
    fail_under_reads(
        lab, "m1", lambda: client("SELECT id FROM witness.events WHERE id=1"), "1",
        first_promotion,
    )
    if lab.browser:
        lab.actor.logout()
    promoted = int(client("SELECT @@server_id"))
    lab.restart("m1", previous)
    wait(
        "old MySQL restarted",
        lambda: sql("m1", "SELECT @@global.skip_networking", True) == "0",
    )
    check(
        sql("m1", "SELECT @@global.super_read_only") == "1",
        "returning primary not fenced",
    )
    sql("m1", "START GROUP_REPLICATION")
    wait(
        "old MySQL rejoined fenced",
        lambda: sql(
            "m1",
            "SELECT COUNT(*) FROM performance_schema.replication_group_members WHERE MEMBER_ID=@@server_uuid AND MEMBER_STATE='ONLINE' AND MEMBER_ROLE='SECONDARY' AND @@super_read_only=1",
        )
        == "1",
    )
    check(
        sql("m1", "SELECT SUM(id) FROM witness.events") == "3",
        "old member not caught up",
    )
    wait(
        "route stable after rejoin",
        lambda: client("SELECT @@server_id") == str(promoted),
    )
    second_started = time.monotonic()
    lab.kill("m" + str(promoted))
    wait(
        "second mysql election",
        lambda: client("SELECT @@server_id") in {"1", str(5 - promoted)},
    )
    witness(second_started, 3, 6)
    promoted = int(client("SELECT @@server_id"))
    for n in nodes:
        if (
            n != "m" + str(promoted)
            and docker("inspect", lab.ids[n], "--format", "{{.State.Running}}")
            == "true"
        ):
            lab.kill(n)
    check(
        lab.stats("mysql")["authova_router_writer_changes_total"] == 2,
        "MySQL transition metrics",
    )
    lab.refusal("mysql", lambda: client("SELECT 1"))
    check(sql("m" + str(promoted), "SELECT 1") == "1", "surviving mysql unavailable")
    return write_times


def valkey(lab, template=False):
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
        if template and not sentinel:
            for row in Path("deploy/valkey.acl.example").read_text().splitlines():
                if row.startswith("user authova_"):
                    acl += (
                        " ".join(
                            ">" + pw if x.startswith("#REPLACE_") else x
                            for x in row.split()
                        )
                        + "\n"
                    )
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

    start(
        "v1",
        f"tls-port 6379\nrequirepass {pw}\nmasterauth {pw}\nrepl-diskless-sync-delay 0\n",
    )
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
    if template:
        return
    initial = lab.stats("valkey")
    wait(
        "stable probes",
        lambda: lab.stats("valkey")["authova_router_probe_rounds_total"]
        >= initial["authova_router_probe_rounds_total"] + 4,
    )
    check(
        lab.stats("valkey")["authova_router_probe_clients_total"]
        == initial["authova_router_probe_clients_total"],
        "client churn",
    )
    if lab.browser:
        from failover_browser import Browser

        browser = Browser(lab, docker, wait, check)
        lab.actor = browser
        browser.start()
    old = epoch()
    check(client("SET", "before", "ok") == "OK", "valkey write")
    wait("replica witness", lambda: cli("v2", 6379, "GET", "before") == "ok")
    fail_under_reads(
        lab, "v1", lambda: client("GET", "before"), "ok",
        lambda _: wait("valkey auto-promoted", lambda: client("GET", "before") == "ok"),
    )
    check(
        old != epoch()
        and client("SET", "after", "new") == "OK"
        and client("GET", "after") == "new",
        "valkey promotion",
    )
    if lab.browser:
        # A readback on the promoted node distinguishes epoch invalidation
        # from the easy case where no session was replicated at all.
        check(
            cli(
                "v2",
                6379,
                "EVAL",
                "return #redis.call('KEYS','authova:console:*')",
                "0",
            )
            == "1",
            "replicated browser session missing",
        )
        browser.finish()
    # Fence the returning node as a replica even before Sentinel sees it.
    with (lab.root / "v1").open("a") as cfg:
        cfg.write(f"replicaof {lab.ip('v2')} 6379\n")
    lab.restart("v1", primary)
    wait(
        "old Valkey rejoins as replica",
        lambda: "master_link_status:up"
        in (cli("v1", 6379, "info", "replication") or ""),
    )
    check(cli("v1", 6379, "GET", "after") == "new", "old valkey replica not caught up")
    second = epoch()
    lab.kill("v2")
    wait("second Valkey election", lambda: client("GET", "after") == "new")
    check(
        epoch() != second
        and client("SET", "last", "ok") == "OK"
        and client("GET", "last") == "ok",
        "second valkey data",
    )
    # Disconnect two live voters without stopping their processes.
    voter_ips = {n: lab.ip(n) for n in nodes[:2]}
    for n in voter_ips:
        docker("network", "disconnect", lab.net, lab.ids[n])
        lab.router_alive(n)
    lab.refusal("valkey", lambda: client("PING"))
    check(cli("v1", 6379, "PING") == "PONG", "surviving Valkey unavailable")
    for n in voter_ips:
        docker("network", "connect", "--ip", voter_ips[n], lab.net, lab.ids[n])
        check(lab.ip(n) == voter_ips[n], "sentinel address changed")
    wait("partition healed", lambda: client("GET", "last") == "ok")
    check(
        client("SET", "healed", "yes") == "OK" and client("GET", "healed") == "yes",
        "post-partition write",
    )
    stats = lab.stats("valkey")
    check(
        stats["authova_router_writer_changes_total"] == 2
        and stats["authova_router_last_recovery_seconds"] > 0,
        "valkey transition metrics",
    )


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--mysql-slo", action="store_true",
                        help="require both MySQL write recoveries within 15 seconds")
    parser.add_argument("--mysql-reference", action="store_true",
                        help="run the original one-second grace control")
    parser.add_argument("--process-loss", action="store_true")
    parser.add_argument("--browser", action="store_true")
    parser.add_argument(
        "--lane", choices=["all", "mysql", "valkey", "template"], default="all"
    )
    args = parser.parse_args()
    if args.mysql_slo and args.lane not in ("mysql", "all"):
        parser.error("--mysql-slo needs --lane mysql or all")
    if args.mysql_reference and args.lane != "mysql":
        parser.error("--mysql-reference needs --lane mysql")
    if args.process_loss and args.lane != "mysql":
        parser.error("--process-loss needs --lane mysql")
    if args.lane == "template" and args.browser:
        parser.error("use --browser with mysql, valkey or all")
    from campaign_result import campaign_result
    with campaign_result("failover-" + args.lane) as metrics:
        metrics.update(browser=args.browser, process_loss=args.process_loss,
                       strict=args.mysql_slo, reference=args.mysql_reference)
        with tempfile.TemporaryDirectory(prefix="avha-") as folder:
            root = Path(folder) / "fixture"
            root.mkdir(mode=0o755)
            prepare(root)
            if args.browser or args.lane == "template":
                from failover_browser import build_browser

                build_browser(
                    root, docker("image", "inspect", TOOL, "--format", "{{.Architecture}}")
                )
            if args.lane == "template":
                lab = Lab(root)
                try:
                    mysql(lab, template=True)
                finally:
                    lab.close()
            for campaign in (mysql, valkey):
                if args.lane not in ("all", campaign.__name__):
                    continue
                lab = Lab(root, args.browser, args.process_loss)
                try:
                    if campaign is mysql:
                        writes = mysql(lab, grace=int(args.mysql_reference))
                        metrics["mysql_write_s"] = [round(t, 3) for t in writes]
                    else:
                        valkey(lab)
                finally:
                    lab.close()
        if args.mysql_slo:
            check(len(writes) == 2 and max(writes) <= 15, "MySQL write recovery exceeded 15s")
    print(
        "automatic failover PASS",
        args.lane,
        "browser",
        args.browser,
    )
