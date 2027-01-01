"""Owned directory load only. Check both host and database free space throughout."""

import argparse
from contextlib import contextmanager
from functools import partial
from pathlib import Path
import re
import shutil
import subprocess
import time

from mysql_lifecycle import run, with_mysql


def minimum_space(users):
    return 30 if users == 10000000 else 7


def space(cid, required):
    host = shutil.disk_usage(".").free
    data = int(run("docker", "exec", cid, "df", "-Pk", "/var/lib/mysql",
                   timeout=10).splitlines()[-1].split()[3]) * 1024
    if min(host, data) < required * 1024**3:
        raise RuntimeError(f"need {required} GiB free, host={host} data={data}")
    return host, data


@contextmanager
def backup_probe(cid, source):
    # Measure the scan cost without retaining a second multi-GiB dataset.
    command = ('MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysqldump -uroot '
               '--single-transaction --skip-lock-tables --set-gtid-purged=OFF '
               '--no-tablespaces --column-statistics=0 "$1" >/dev/null')
    with subprocess.Popen(["docker", "exec", cid, "sh", "-ec", command, "sh", source],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as dump:
        try:
            yield dump
        finally:
            if dump.poll() is None:
                dump.kill()
                dump.wait()


def measure_scan(cid, env, sql, proc):
    def count():
        # Prepared executions do not necessarily increment statement/sql/update.
        # Sample storage-engine updates on this fixture's exact table instead.
        return int(sql(b"""SELECT COUNT_UPDATE
            FROM performance_schema.table_io_waits_summary_by_table
            WHERE OBJECT_SCHEMA=DATABASE() AND OBJECT_NAME='users'""",
                       env["AUTHOVA_TEST_DISPOSABLE_DATABASE"]))

    def rate(before, started):
        delta = count() - before
        elapsed = time.monotonic() - started
        if delta <= 0 or proc.poll() is not None:
            raise RuntimeError(f"missing directory updates delta={delta} exit={proc.poll()}")
        return round(delta / elapsed, 2)

    before, started = count(), time.monotonic()
    time.sleep(5)
    reference = rate(before, started)
    before, started = count(), time.monotonic()
    with backup_probe(cid, env["AUTHOVA_TEST_DISPOSABLE_DATABASE"]) as dump:
        while dump.poll() is None:
            try:
                dump.wait(timeout=3)
            except subprocess.TimeoutExpired:
                space(cid, 4)
                if time.monotonic() - started > 100 or proc.poll() is not None:
                    raise RuntimeError("snapshot scan exceeded the load window")
        if dump.returncode:
            raise RuntimeError("snapshot scan failed")
    print("online dump scan_s", round(time.monotonic() - started, 3),
          "updates_per_s_before", reference, "during", rate(before, started), flush=True)


def campaign(env, directory, sql, cid, *, n, mixed):
    if mixed:
        env["AUTHOVA_TEST_DIRECTORY_MIXED"] = "1"
    env.update(AUTHOVA_TEST_DIRECTORY_SCALE=str(n), AUTHOVA_TEST_DIRECTORY_LOAD="120s")
    binary = Path(directory) / "directory.test"
    run("go", "test", "-c", "-o", binary, "./internal/integration", env=env)
    print("free before", space(cid, minimum_space(n)), flush=True)
    start = time.monotonic()
    measured = False
    with subprocess.Popen([binary, "-test.v", "-test.parallel=24", "-test.timeout=90m", "-test.run=^TestSyntheticDirectoryProjection$"],
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=env) as proc:
        try:
            while True:
                try:
                    raw, _ = proc.communicate(timeout=5)
                    break
                except subprocess.TimeoutExpired as waiting:
                    space(cid, 4)
                    if mixed and not measured and b"mixed completed=200 " in (waiting.output or b""):
                        measure_scan(cid, env, sql, proc)
                        measured = True
                    if time.monotonic() - start > 5420:
                        raise RuntimeError("directory test deadline")
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
    output = raw.decode(errors="replace")
    for line in output.splitlines():
        if re.fullmatch(r"\s*\w+\.go:\d+: (?:mixed |capacity |directory load |directory offset=)[\w. =µ]+", line):
            print(line.strip())
    if mixed and not measured:
        for error in sorted(set(re.findall(r"(?:mixed [a-z]+ (?:status \d+|operation failed)|password login status \d+|revoked refresh status \d+|missing mixed samples|mixed client creation|revoked token accepted|userinfo subject mismatch or unavailable, status \d+)", output))):
            print(error)
        raise RuntimeError("mixed operations did not complete")
    if (proc.returncode or "--- PASS: TestSyntheticDirectoryProjection (" not in output
            or "--- SKIP:" in output or f"capacity traversed={n} " not in output
            or "directory load elapsed=" not in output):
        raise RuntimeError(f"directory campaign incomplete exit={proc.returncode}")
    print("free after", space(cid, 4))
    print("directory PASS", n)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--users", type=int, required=True, choices=(100000, 1000000, 10000000))
    parser.add_argument("--mixed", action="store_true")
    args = parser.parse_args()
    from campaign_result import campaign_result
    with campaign_result("directory") as metrics:
        metrics.update(users=args.users, mixed=args.mixed)
        required = minimum_space(args.users)
        free = shutil.disk_usage(".").free
        if free < required * 1024**3:
            raise SystemExit(f"need {required} GiB free on host before creating fixture, available={free}")
        with_mysql(campaign=partial(campaign, n=args.users, mixed=args.mixed), cpus=4)
