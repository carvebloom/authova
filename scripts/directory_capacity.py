"""Owned directory load only. Check both host and database free space throughout."""

import argparse
from functools import partial
from pathlib import Path
import re
import shutil
import subprocess
import time

from mysql_lifecycle import run, with_mysql


def space(cid, required):
    host = shutil.disk_usage(".").free
    data = int(run("docker", "exec", cid, "df", "-Pk", "/var/lib/mysql",
                   timeout=10).splitlines()[-1].split()[3]) * 1024
    if min(host, data) < required * 1024**3:
        raise RuntimeError(f"need {required} GiB free, host={host} data={data}")
    return host, data


def campaign(env, directory, sql, cid, *, n):
    env.update(AUTHOVA_TEST_DIRECTORY_SCALE=str(n), AUTHOVA_TEST_DIRECTORY_LOAD="120s")
    binary = Path(directory) / "directory.test"
    run("go", "test", "-c", "-o", binary, "./internal/integration", env=env)
    print("free before", space(cid, 30 if n == 10000000 else 7), flush=True)
    start = time.monotonic()
    with subprocess.Popen([binary, "-test.v", "-test.timeout=90m", "-test.run=^TestSyntheticDirectoryProjection$"],
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=env) as proc:
        try:
            while True:
                try:
                    raw, _ = proc.communicate(timeout=5)
                    break
                except subprocess.TimeoutExpired:
                    space(cid, 4)
                    if time.monotonic() - start > 5420:
                        raise RuntimeError("directory test deadline")
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
    output = raw.decode(errors="replace")
    for line in output.splitlines():
        if re.fullmatch(r"\s*\w+\.go:\d+: (?:capacity |directory load |directory offset=)[\w. =µ]+", line):
            print(line.strip())
    if (proc.returncode or "--- PASS: TestSyntheticDirectoryProjection (" not in output
            or "--- SKIP:" in output or f"capacity traversed={n} " not in output
            or "directory load elapsed=" not in output):
        raise RuntimeError(f"directory campaign incomplete exit={proc.returncode}")
    print("free after", space(cid, 4))
    print("directory PASS", n)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--users", type=int, required=True, choices=(1000000, 10000000))
    args = parser.parse_args()
    with_mysql(campaign=partial(campaign, n=args.users), cpus=4)
