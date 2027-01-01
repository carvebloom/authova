"""Local MySQL recovery gate. Only generated databases on a new disposable server."""

import argparse
from contextlib import contextmanager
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
    result = subprocess.run([
        "go",
        "test",
        "-count=1",
        "-json",
        "-timeout=13m",
        "-run",
        "^" + test + "$",
        "./internal/" + package],
        capture_output=True, env=env,
        timeout=850,
    )
    if result.returncode:
        sites = sorted(set(re.findall(rb"\b[a-z0-9_]+_test\.go:\d+:", result.stdout)))
        raise RuntimeError(f"{test} exit={result.returncode} sites={sites[:8]}")
    passed = False
    for line in result.stdout.splitlines():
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


def endpoint(cid):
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
    return address, sql


def export(cid, database, *, rows=False):
    command = ('MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysqldump -uroot '
               '--single-transaction --skip-lock-tables --set-gtid-purged=OFF '
               '--no-tablespaces --column-statistics=0 --skip-comments '
               '--order-by-primary --hex-blob ')
    if rows:
        command += '--no-create-info --skip-triggers '
    return run("docker", "exec", cid, "sh", "-ec", command + '"$1"', "sh", database)


def exercise(cid, directory, root_password, env, soak, campaign=None):
    address, sql = endpoint(cid)
    source = "authova_quality_" + secrets.token_hex(6)
    target = source + "_restored"
    password = secrets.token_hex(24)
    account = "'authova_runtime'@'%'"
    create = f"CREATE USER {account} IDENTIFIED BY '{password}';"

    def prepare(execute, db):
        grant = f"CREATE DATABASE {db} CHARACTER SET utf8mb4 COLLATE utf8mb4_bin; GRANT SELECT,INSERT,UPDATE,DELETE ON {db}.* TO {account};"
        execute((create + grant).encode())

    prepare(sql, source)

    def dsn(user, pw, db, address=address):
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
    # Quiescent source. Keep the logical dump and comparison strictly in RAM.
    started = time.monotonic()
    dump = export(cid, source)
    saved = time.monotonic()
    rows = export(cid, source, rows=True)
    if not rows or b"INSERT INTO" not in rows:
        raise RuntimeError("missing recovery rows")
    gate(env, "TestIdentityRecoverySnapshotMutation")
    failed = time.monotonic()
    with server(env, 2) as (replica, _):
        destination, restore = endpoint(replica)
        identity = b"SELECT @@server_uuid;"
        if destination == address or sql(identity) == restore(identity):
            raise RuntimeError("expected independent restore server")
        prepare(restore, target)
        ready = time.monotonic()
        restore(dump, target)
        imported = time.monotonic()
        if rows != export(replica, target, rows=True):
            raise RuntimeError("restored logical rows differ")
        restored = dsn("authova_runtime", password, target, destination)
        gate(dict(env, AUTHOVA_RESTORE_MYSQL_DSN=restored), "TestIdentityRecoverySnapshotRestored")
        verified = time.monotonic()
        print("recovery PASS independent_server=true logical_rows=equal post_snapshot_mutation=absent",
              f"dump_s={saved-started:.3f} snapshot_age_upper_s={failed-started:.3f}",
              f"startup_s={ready-failed:.3f} import_s={imported-ready:.3f}",
              f"verified_recovery_s={verified-failed:.3f}", flush=True)
    if soak:
        gate(dict(env, AUTHOVA_PROTOCOL_SOAK_DURATION="10m"), "TestProtocolSoak")
    return dict(dump_s=round(saved-started, 3), snapshot_age_upper_s=round(failed-started, 3),
                verified_recovery_s=round(verified-failed, 3), independent_server=True,
                logical_rows_equal=True, post_snapshot_mutation_absent=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--soak", action="store_true")
    args = parser.parse_args()
    from campaign_result import campaign_result
    with campaign_result("mysql-recovery") as metrics:
        metrics.update(with_mysql(args.soak))


def with_mysql(soak=False, campaign=None, cpus=2):
    env = {k: v for k, v in os.environ.items() if not k.startswith("AUTHOVA_")}
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix="authova-lifecycle-") as directory:
        with server(env, cpus) as (cid, pw):
            return exercise(cid, directory, pw, env, soak, campaign)


@contextmanager
def server(env, cpus):
    pw = secrets.token_hex(24)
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
        yield cid, pw
    finally:
        run("docker", "stop", "-t", "20", cid)
        run("docker", "rm", "-v", cid)
        print("owned MySQL removed")


if __name__ == "__main__":
    main()
