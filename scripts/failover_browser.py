"""Browser actor for the owned failover campaigns. No inputs from running services."""

import base64
import hashlib
import hmac
import json
import os
from pathlib import Path
import secrets
import selectors
import shutil
import struct
import subprocess
import time


class Browser:
    def __init__(self, lab, docker, wait, check):
        self.lab, self.docker, self.wait, self.check = lab, docker, wait, check
        self.child = None

    def start(self, replicated=False):
        lab, docker = self.lab, self.docker
        origin = "http://" + docker("port", lab.ids["vc"], "8090/tcp")
        self.check(origin.startswith("http://127.0.0.1:"), "nonlocal BFF")
        if replicated:
            db = lab.ids["m1"]
            target = "127.0.0.1:13306"
            tls = "&tls=true"
        else:
            lab.start(
                "appdb",
                "mysql:8.4.11",
                "sh",
                "-ec",
                "export MYSQL_ROOT_HOST=localhost MYSQL_ALLOW_EMPTY_PASSWORD=yes; exec docker-entrypoint.sh mysqld",
            )
            db = lab.ids["appdb"]
            target = lab.ip("appdb") + ":3306"
            tls = ""
        self.wait(
            "browser MySQL",
            lambda: docker(
                "exec", db, "mysql", "-NBe", "SELECT @@skip_networking", optional=True
            )
            == "0",
        )
        pw = secrets.token_hex(16)
        docker(
            "exec",
            "-i",
            db,
            "mysql",
            stdin=f"""CREATE DATABASE authova CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
CREATE USER 'migrator'@'%' IDENTIFIED BY '{pw}';
CREATE USER 'runtime'@'%' IDENTIFIED BY '{pw}';
GRANT ALL ON authova.* TO 'migrator'@'%';
GRANT SELECT,INSERT,UPDATE,DELETE ON authova.* TO 'runtime'@'%';""",
        )
        for name in ("master", "session"):
            (lab.root / name).write_bytes(secrets.token_bytes(32))
            (lab.root / name).chmod(0o600)
        (lab.root / "dbpw").write_text(pw)
        (lab.root / "dbpw").chmod(0o600)
        self.secret = secrets.token_bytes(20)
        self.operator = dict(
            email="operator@auto.example.test",
            password=secrets.token_urlsafe(30),
            totp_secret=base64.b32encode(self.secret).decode(),
        )
        tool = lab.ids["valkey"]
        common = f"""export AUTHOVA_MODE=development AUTHOVA_BASE_URL=http://127.0.0.1:8080 AUTHOVA_CONSOLE_URL={origin}
export AUTHOVA_MASTER_KEY_FILE=/lab/master AUTHOVA_LISTEN=127.0.0.1:8080
export AUTHOVA_VALKEY_ADDRESS=127.0.0.1:16379 AUTHOVA_VALKEY_TLS=true AUTHOVA_VALKEY_TLS_SERVER_NAME=localhost AUTHOVA_VALKEY_TLS_CA_FILE=/lab/crt AUTHOVA_VALKEY_PASSWORD_FILE=/lab/pw
export SSL_CERT_FILE=/lab/crt
export AUTHOVA_DATABASE_URL="$1:$(cat /lab/dbpw)@tcp({target})/authova?parseTime=true&charset=utf8mb4&collation=utf8mb4_bin{tls}"
"""
        for action, role in [("migrate", "migrator"), ("bootstrap", "runtime")]:
            began = time.monotonic()
            docker(
                "exec",
                "-i",
                tool,
                "sh",
                "-ec",
                common + "exec /lab/core " + action,
                "sh",
                role,
                stdin=json.dumps(self.operator) if action == "bootstrap" else "",
            )
            print("browser", action, "PASS", round(time.monotonic() - began, 3), flush=True)
        docker(
            "exec",
            "-d",
            tool,
            "sh",
            "-ec",
            common + "exec /lab/core serve",
            "sh",
            "runtime",
        )

        def ready(port, path):
            return (
                docker(
                    "exec",
                    tool,
                    "wget",
                    "-T",
                    "2",
                    "-qO-",
                    f"http://127.0.0.1:{port}/{path}",
                    optional=True,
                )
                is not None
            )

        self.wait("Core ready", lambda: ready(8080, "readyz"), 20)
        docker(
            "exec",
            "-d",
            tool,
            "sh",
            "-ec",
            common
            + """unset AUTHOVA_DATABASE_URL AUTHOVA_MASTER_KEY_FILE
export AUTHOVA_CONSOLE_LISTEN=:8090 AUTHOVA_CONSOLE_ASSETS=/lab/web AUTHOVA_CONSOLE_KEY_FILE=/lab/session AUTHOVA_VALKEY_EPOCH_FILE=/tmp/epoch
exec /lab/console""",
            "sh",
            "runtime",
        )
        self.wait("Console ready", lambda: ready(8090, "readyz"), 20)
        self.child = subprocess.Popen(
            ["node", "scripts/failover-browser.mjs", origin],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
        )
        self.login()

    def command(self, action, payload=None):
        began = time.monotonic()
        self.child.stdin.write(json.dumps(dict(action=action, payload=payload)) + "\n")
        self.child.stdin.flush()
        with selectors.DefaultSelector() as sel:
            sel.register(self.child.stdout, selectors.EVENT_READ)
            self.check(
                sel.select(45) and self.child.stdout.readline().strip() == "OK",
                "browser " + action,
            )
        print("browser", action, "PASS", round(time.monotonic() - began, 3), flush=True)

    def login(self):
        if time.time() % 30 > 23:
            time.sleep(31 - time.time() % 30)
        self.step = int(time.time()) // 30
        digest = hmac.new(
            self.secret, struct.pack(">Q", self.step), hashlib.sha1
        ).digest()
        code = struct.unpack_from(">I", digest, digest[-1] & 15)[0] & 0x7FFFFFFF
        self.command(
            "login",
            dict(
                email=self.operator["email"],
                password=self.operator["password"],
                totp=f"{code % 1000000:06d}",
            ),
        )

    def finish(self):
        self.command("expired")
        time.sleep(max(0, (self.step + 1) * 30 + 1 - time.time()))
        self.login()
        self.command("recover-read")
        self.logout()

    def logout(self):
        self.command("logout")
        self.child.stdin.close()
        self.check(self.child.wait(timeout=15) == 0, "browser exit")

    def close(self):
        if self.child and self.child.poll() is None:
            self.child.stdin.close()
            try:
                self.child.wait(timeout=15)
            except subprocess.TimeoutExpired:
                self.child.kill()
                self.child.wait()


def build_browser(root, arch):
    for name, source in [
        ("core", "./cmd/authova"),
        ("console", "./console/cmd/authova-console"),
    ]:
        subprocess.run(
            ["go", "build", "-trimpath", "-o", root / name, source],
            check=True,
            timeout=360,
            env=dict(os.environ, GOOS="linux", GOARCH=arch, CGO_ENABLED="0"),
        )
    shutil.copytree(Path("console/web/dist"), root / "web")
