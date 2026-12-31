"""Local MySQL recovery gate. Only generated databases on a new disposable server."""

import argparse
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import tempfile
import time


def run(*cmd, env=None, data=None, timeout=180):
    result = subprocess.run(
        cmd, input=data, env=env, capture_output=True, timeout=timeout
    )
    if result.returncode:
        raise RuntimeError(f"{cmd[0]} {cmd[1]} exited {result.returncode}")
    return result.stdout


def gate(env, test):
    package = (
        "storage/sqlstore" if test == "TestKeyRotationRehearsal" else "integration"
    )
    events = run(
        "go",
        "test",
        "-count=1",
        "-json",
        "-timeout=13m",
        "-run",
        "^" + test + "$",
        "./internal/" + package,
        env=env,
        timeout=850,
    )
    passed = False
    for line in events.splitlines():
        event = json.loads(line)
        if event["Action"] in ("skip", "fail"):
            raise RuntimeError(test + " did not complete")
        if event.get("Test") == test and event["Action"] == "pass":
            passed = True
        if test == "TestProtocolSoak":
            sample = re.search(r"checks=(\d+) rotations=(\d+)", event.get("Output", ""))
            if sample:
                print("HTTP checks", sample[1], "rotations", sample[2], flush=True)
    if not passed:
        raise RuntimeError("missing " + test)
    print(test, "PASS", flush=True)


def exercise(cid, directory, root_password, env, soak, campaign=None):
    address = run("docker", "port", cid, "3306/tcp").decode().strip()
    if not re.fullmatch(r"127\.0\.0\.1:[0-9]+", address):
        raise RuntimeError("unexpected database binding")

    def sql(statement, database=None):
        return run(
            "docker",
            "exec",
            "-i",
            cid,
            "sh",
            "-ec",
            'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot -N "$@"',
            "sh",
            *([database] if database else []),
            data=statement,
        )

    for _ in range(75):
        try:
            if sql(b"SELECT @@skip_networking;").strip() == b"0":
                break
        except RuntimeError:
            pass
        time.sleep(1)
    else:
        raise RuntimeError("database did not start")
    source = "authova_quality_" + secrets.token_hex(6)
    target = source + "_restored"
    password = secrets.token_hex(24)
    account = "'authova_runtime'@'%'"
    create = f"CREATE USER {account} IDENTIFIED BY '{password}';"
    for db in (source, target):
        create += f"CREATE DATABASE {db} CHARACTER SET utf8mb4 COLLATE utf8mb4_bin; GRANT SELECT,INSERT,UPDATE,DELETE ON {db}.* TO {account};"
    sql(create.encode())

    def dsn(user, pw, db):
        return f"{user}:{pw}@tcp({address})/{db}?parseTime=true&charset=utf8mb4&collation=utf8mb4_bin"

    key = Path(directory) / "master"
    key.write_bytes(secrets.token_bytes(32))
    admin = dsn("root", root_password, source)
    env.update(
        AUTHOVA_TEST_DISPOSABLE_DATABASE=source,
        AUTHOVA_TEST_MYSQL_DSN=dsn("authova_runtime", password, source),
        AUTHOVA_MODE="development",
        AUTHOVA_BASE_URL="http://127.0.0.1:18080",
        AUTHOVA_CONSOLE_URL="http://127.0.0.1:18090",
        AUTHOVA_MASTER_KEY_FILE=str(key),
        AUTHOVA_IDENTITY_RECOVERY_SOURCE_DATABASE=source,
        AUTHOVA_IDENTITY_RECOVERY_RESTORED_DATABASE=target,
        AUTHOVA_RESTORE_MYSQL_DSN=dsn("authova_runtime", password, target),
        AUTHOVA_IDENTITY_RECOVERY_SNAPSHOT_DIR=directory,
    )
    run(
        "go",
        "run",
        "./cmd/authova",
        "migrate",
        env=dict(env, AUTHOVA_DATABASE_URL=admin),
    )
    if campaign is not None:
        campaign(env, directory, sql, cid)
        return
    for name in (
        "TestBoundedMaintenance",
        "TestKeyRotationRehearsal",
        "TestIdentityRecoverySnapshotFixture",
    ):
        if name == "TestKeyRotationRehearsal":
            gate(dict(env, AUTHOVA_TEST_MIGRATOR_MYSQL_DSN=admin), name)
        else:
            gate(env, name)
    dump = run(
        "docker",
        "exec",
        cid,
        "sh",
        "-ec",
        'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysqldump -uroot --single-transaction --skip-lock-tables --set-gtid-purged=OFF --no-tablespaces --column-statistics=0 "$1"',
        "sh",
        source,
    )
    gate(env, "TestIdentityRecoverySnapshotMutation")
    sql(dump, target)
    gate(env, "TestIdentityRecoverySnapshotRestored")
    if soak:
        gate(dict(env, AUTHOVA_PROTOCOL_SOAK_DURATION="10m"), "TestProtocolSoak")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--soak", action="store_true")
    args = parser.parse_args()
    with_mysql(args.soak)


def with_mysql(soak=False, campaign=None, cpus=2):
    env = {k: v for k, v in os.environ.items() if not k.startswith("AUTHOVA_")}
    pw = secrets.token_hex(24)
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix="authova-lifecycle-") as directory:
        cid = (
            run(
                "docker",
                "run",
                "-d",
                "--pull=never",
                "--memory=1450m",
                f"--cpus={cpus}",
                "-p",
                "127.0.0.1::3306",
                "-e",
                "MYSQL_ROOT_PASSWORD",
                "mysql:8.4.11",
                "--skip-log-bin",
                env=dict(env, MYSQL_ROOT_PASSWORD=pw),
            )
            .decode()
            .strip()
        )
        if not re.fullmatch("[0-9a-f]{64}", cid):
            raise RuntimeError("invalid fixture container ID")
        try:
            exercise(cid, directory, pw, env, soak, campaign)
        finally:
            run("docker", "stop", "-t", "20", cid)
            run("docker", "rm", "-v", cid)
            print("owned MySQL removed")


if __name__ == "__main__":
    main()
