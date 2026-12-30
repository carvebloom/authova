"""Exercise the actual six-service HA template on an owned internal network."""

import json
import os
import secrets
import shutil
import subprocess


def exercise(lab, sql, docker, wait, check, image):
    root = lab.root
    pw = (root / "pw").read_text()
    core, console, routers = (
        root / name for name in ("core-dir", "console-dir", "routers")
    )
    for directory in (core, console, routers):
        directory.mkdir()
    for kind, port in (("mysql", 19306), ("valkey", 19379)):
        cfg = json.loads((root / kind).read_text())
        cfg["MetricsListen"] = f"127.0.0.1:{port}"
        cfg["CAFile"] = f"/run/trust/{kind}.pem"
        cfg["Monitor"]["PasswordFile"] = "/run/secrets/" + (
            "mysql-monitor" if kind == "mysql" else "sentinel-monitor"
        )
        if kind == "valkey":
            cfg["DataMonitor"]["PasswordFile"] = "/run/secrets/role-monitor"
            cfg["EpochFile"] = "/var/lib/authova-router/valkey.epoch"
        (routers / (kind + ".json")).write_text(json.dumps(cfg))
        shutil.copyfile(root / "crt", routers / (kind + ".pem"))
    for key in ("mysql-monitor", "sentinel-monitor", "role-monitor"):
        (routers / key).write_text(pw)
    for role, directory, key in (
        ("core", core, "master"),
        ("console", console, "console"),
    ):
        (directory / (key + ".key")).write_bytes(secrets.token_bytes(32))
        (directory / "password").write_text(pw)
        shutil.copyfile(root / "crt", directory / "trust-bundle.pem")
        env = f"""AUTHOVA_BASE_URL=https://edge
AUTHOVA_CONSOLE_URL=https://console.example.test
AUTHOVA_VALKEY_USERNAME=authova_{role}
AUTHOVA_VALKEY_PASSWORD_FILE=/run/authova/password
AUTHOVA_VALKEY_TLS_CA_FILE=/run/authova/trust-bundle.pem
SSL_CERT_FILE=/run/authova/trust-bundle.pem
"""
        if role == "core":
            env += f"AUTHOVA_DATABASE_URL=runtime:{pw}@tcp(127.0.0.1:13306)/authova?parseTime=true&charset=utf8mb4&collation=utf8mb4_bin&tls=true\n"
        else:
            env += "AUTHOVA_CONSOLE_ASSETS=/web\n"
        (root / (role + ".env")).write_text(env)
    sql(
        "m1",
        f"""CREATE DATABASE authova CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
CREATE USER 'migrator'@'%' IDENTIFIED BY '{pw}' REQUIRE SSL;
CREATE USER 'runtime'@'%' IDENTIFIED BY '{pw}' REQUIRE SSL;
GRANT ALL ON authova.* TO 'migrator'@'%';
GRANT SELECT,INSERT,UPDATE,DELETE ON authova.* TO 'runtime'@'%';""",
    )
    docker(
        "exec",
        lab.ids["mysql"],
        "sh",
        "-ec",
        """
export AUTHOVA_MODE=development AUTHOVA_BASE_URL=https://edge AUTHOVA_CONSOLE_URL=https://console.example.test SSL_CERT_FILE=/lab/crt AUTHOVA_MASTER_KEY_FILE=/lab/core-dir/master.key
export AUTHOVA_DATABASE_URL="migrator:$(cat /lab/pw)@tcp(127.0.0.1:13306)/authova?parseTime=true&charset=utf8mb4&collation=utf8mb4_bin&tls=true"
exec /lab/core migrate""",
    )
    print("template migration PASS", flush=True)
    (root / "nginx.conf").write_text("""events {}
http { server { listen 443 ssl; ssl_certificate /crt; ssl_certificate_key /key;
 location / { proxy_pass http://mysql-router:8080; } } }
""")
    services = {}
    for name in (
        "mysql-router",
        "core-cache-router",
        "console-cache-router",
        "core",
        "worker",
        "console",
    ):
        binary = (
            "router"
            if name.endswith("router")
            else "core"
            if name == "worker"
            else name
        )
        mounts = [f"{root}/{binary}:/bin/owned:ro"]
        if name == "console":
            mounts.append(f"{root}/web:/web:ro")
        if name in ("core-cache-router", "console-cache-router", "console"):
            volume = "corestate" if name.startswith("core") else "consolestate"
            mounts.append(
                volume
                + ":/var/lib/authova-router"
                + (":ro" if name == "console" else "")
            )
        services[name] = dict(entrypoint=["/bin/owned"], volumes=mounts, restart="no")
    services["edge"] = dict(
        image="nginx:1.30.6-alpine",
        depends_on=["mysql-router"],
        volumes=[
            f"{root}/{n}:/"
            + ("etc/nginx/nginx.conf" if n == "nginx.conf" else n)
            + ":ro"
            for n in ("nginx.conf", "crt", "key")
        ],
    )
    services["init-state"] = dict(
        image=image,
        profiles=["prepare"],
        network_mode="none",
        volumes=["corestate:/state/core", "consolestate:/state/console"],
        command=[
            "sh",
            "-ec",
            "chmod 700 /state/core /state/console && chown 10001:10001 /state/core /state/console",
        ],
    )
    override = root / "overlay.json"
    override.write_text(
        json.dumps(
            dict(
                services=services,
                volumes={"corestate": {}, "consolestate": {}},
                networks={"default": dict(external=True, name=lab.name)},
            )
        )
    )
    env = dict(
        os.environ,
        CORE_ENV=str(root / "core.env"),
        CONSOLE_ENV=str(root / "console.env"),
        CORE_DIR=str(core),
        CONSOLE_DIR=str(console),
        ROUTER_DIR=str(routers),
        EPOCH_DIR=str(root / "state"),
        MYSQL_SAN="localhost",
        VALKEY_SAN="localhost",
        CORE_PORT="0",
        CONSOLE_PORT="0",
        ROUTER_IMAGE=image,
        CORE_IMAGE=image,
        CONSOLE_IMAGE=image,
    )
    exe = (
        ["docker-compose"] if shutil.which("docker-compose") else ["docker", "compose"]
    )

    def compose(*args):
        r = subprocess.run(
            exe
            + [
                "--env-file",
                "/dev/null",
                "-p",
                lab.name,
                "-f",
                "deploy/ha/compose.yaml",
                "-f",
                str(override),
                *args,
            ],
            timeout=120,
            capture_output=True,
            text=True,
            env=env,
        )
        if r.returncode:
            reason = next(
                (
                    word
                    for word in (
                        "permission denied",
                        "not found",
                        "unhealthy",
                        "exited",
                        "port is already allocated",
                        "invalid",
                        "incompatible",
                    )
                    if word in r.stderr.lower()
                ),
                "unknown",
            )
            raise RuntimeError("template " + args[0] + " failed: " + reason)
        return r.stdout.strip()

    def verify():
        ids = {s: compose("ps", "-q", s) for s in services if s != "init-state"}
        check(
            all(ids.values()) and len(set(ids.values())) == 7,
            "template missing service",
        )
        for name, port in (("core", 8080), ("console", 8090)):
            wait(
                name + " template ready",
                lambda: docker(
                    "exec",
                    ids[name],
                    "wget",
                    "-qO-",
                    "-T",
                    "2",
                    f"http://127.0.0.1:{port}/readyz",
                    optional=True,
                )
                is not None,
                20,
            )
        for name, cid in ids.items():
            check(
                docker(
                    "inspect", "--format", "{{.State.Running}} {{.RestartCount}}", cid
                )
                == "true 0",
                "unstable " + name,
            )
        return ids

    def epochs(ids):
        return [
            docker(
                "exec",
                ids[role + "-cache-router"],
                "cat",
                "/var/lib/authova-router/valkey.epoch",
            )
            for role in ("core", "console")
        ]

    try:
        # Only the fresh project volumes, before any router starts.
        compose("run", "--no-deps", "--pull", "never", "--rm", "-T", "init-state")
        compose("up", "--pull", "never", "--no-build", "-d")
        before = verify()
        values = epochs(before)
        compose("up", "--pull", "never", "--no-build", "--force-recreate", "-d")
        after = verify()
        check(set(before.values()).isdisjoint(after.values()), "stale namespace")
        check(
            all(len(v) == 80 for v in values) and values == epochs(after), "lost epoch"
        )
        print("template grouped restart PASS", flush=True)
    finally:
        compose("down", "--volumes", "--timeout", "25")
        check(
            not docker(
                "ps", "-aq", "--filter", "label=com.docker.compose.project=" + lab.name
            ),
            "template cleanup",
        )
