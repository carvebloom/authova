"""Repeatable local login qualification against disposable MySQL and optional Valkey."""

import argparse
import os
import signal
from collections import Counter
from pathlib import Path
import re
import secrets
import subprocess
from contextlib import contextmanager

from mysql_lifecycle import gate, run, with_mysql


@contextmanager
def cache(env):
    password = secrets.token_hex(24)
    cid = run(
        "docker", "run", "-d", "--pull=never", "--memory=128m",
        "-p", "127.0.0.1::6379", "-e", "PROBE_PASSWORD",
        "valkey/valkey:9.1-alpine", "sh", "-ec",
        """printf 'requirepass %s\\nsave ""\\nappendonly no\\n' "$PROBE_PASSWORD" | valkey-server -""",
        env=dict(env, PROBE_PASSWORD=password),
    ).decode().strip()
    if not re.fullmatch("[0-9a-f]{64}", cid):
        raise RuntimeError("invalid Valkey ID")
    try:
        addr = run("docker", "port", cid, "6379/tcp").decode().strip()
        if not re.fullmatch(r"127\.0\.0\.1:\d+", addr):
            raise RuntimeError("unexpected Valkey binding")
        yield dict(env, AUTHOVA_TEST_VALKEY_ADDRESS=addr, AUTHOVA_TEST_VALKEY_PASSWORD=password)
    finally:
        run("docker", "rm", "-fv", cid)
        print("owned Valkey removed", flush=True)


def statements(sql):
    return int(sql(b"""SELECT COALESCE(SUM(COUNT_STAR),0)
        FROM performance_schema.events_statements_summary_by_user_by_event_name
        WHERE USER='authova_runtime' AND EVENT_NAME IN
        ('statement/sql/select','statement/sql/insert','statement/sql/update','statement/sql/delete')"""))


def refresh_reads(sql):
    return int(sql(b"""SELECT COALESCE(SUM(COUNT_STAR),0)
        FROM performance_schema.events_statements_summary_by_digest
        WHERE DIGEST_TEXT LIKE 'SELECT %FROM `refresh_tokens` %'"""))


def check_plan(sql, env):
    plans = {
        "refresh": b"""SELECT app_id,digest INTO @app,@digest FROM refresh_tokens LIMIT 1;
            EXPLAIN SELECT payload,used FROM refresh_tokens
            WHERE app_id=@app AND digest=@digest LIMIT 2 FOR UPDATE""",
        "identifier": b"""SELECT app_id,kind,digest INTO @app,@kind,@digest FROM identifiers LIMIT 1;
            EXPLAIN SELECT user_id FROM identifiers
            WHERE app_id=@app AND kind=@kind AND digest=@digest LIMIT 2""",
        "account": b"""SELECT app_id,id INTO @app,@id FROM users LIMIT 1;
            EXPLAIN SELECT id,payload,session_epoch,status FROM users
            WHERE app_id=@app AND id=@id LIMIT 2""",
    }
    for label, statement in plans.items():
        rows = sql(statement, env["AUTHOVA_TEST_DISPOSABLE_DATABASE"]).splitlines()
        fields = rows[0].split(b"\t") if len(rows) == 1 else []
        if len(fields) < 10 or fields[4] != b"const" or fields[6] != b"PRIMARY" or fields[9] != b"1":
            raise RuntimeError(label + " lookup lost single-row primary key plan")
        print(label, "plan PRIMARY const 1", flush=True)


@contextmanager
def launch_command(cmd, env, mysql):
    if not mysql:
        yield cmd
        return
    # Keep TCP and the real runtime grants, but avoid Docker Desktop's host
    # port forward. Only this campaign's disposable MySQL can be targeted.
    dsn, changed = re.subn(r"@tcp\(127\.0\.0\.1:[0-9]+\)", "@tcp(127.0.0.1:3306)", env["AUTHOVA_TEST_MYSQL_DSN"])
    if changed != 1 or not re.fullmatch("[0-9a-f]{64}", mysql):
        raise RuntimeError("invalid isolated MySQL endpoint")
    cid = run(
        "docker", "create", "--pull=never", "--network=container:" + mysql,
        "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=10001:10001",
        "--read-only", "--tmpfs", "/tmp:rw,noexec,nosuid,size=32m",
        "-e", "AUTHOVA_TEST_MYSQL_DSN", "-e", "AUTHOVA_TEST_DISPOSABLE_DATABASE",
        "-e", "GOMAXPROCS", "-e", "GOGC", "-v", cmd[0] + ":/login:ro",
        "alpine:3.23", "/login", *cmd[1:], env=dict(env, AUTHOVA_TEST_MYSQL_DSN=dsn)
    ).decode().strip()
    if not re.fullmatch("[0-9a-f]{64}", cid):
        raise RuntimeError("invalid load container ID")
    try:
        yield ["docker", "start", "-a", cid]
        if run("docker", "inspect", "-f", "{{.State.Status}}/{{.State.ExitCode}}", cid).strip() != b"exited/0":
            raise RuntimeError("Linux load process failed")
    finally:
        run("docker", "rm", "-fv", cid)


def load(env, sql, binary, samples, workers, hot, slots, app, extra=(), mysql=None):
    before = statements(sql)
    reads = refresh_reads(sql)
    print("profile", samples, workers, hot, slots, app, "peer" if "-login-peer" in extra else "primary", flush=True)
    cmd = [
        str(binary), "-test.v", "-test.run=^TestLoginAndRefreshIsolation$",
        "-test.timeout=5m", f"-test.parallel={workers}", f"-login-samples={samples}",
        f"-login-workers={workers}", f"-login-hot-percent={hot}",
        f"-login-slots={slots}", f"-login-app-slots={app}",
        "-login-managed", "-login-burst", "-login-strict", *extra,
    ]
    # A failed Go test can exit before t.Cleanup. Own the complete process
    # group so the two private Core children cannot outlive a failed fixture.
    with launch_command(cmd, env, mysql) as argv, subprocess.Popen(argv, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                          start_new_session=True) as result:
        try:
            raw, _ = result.communicate(timeout=315)
        finally:
            try:
                os.killpg(result.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
    output = raw.decode(errors="replace")
    for line in output.splitlines():
        # Only aggregate counters emitted by the owned admission probe.
        counters = re.fullmatch(r"\s*login_probe_test\.go:\d+: admissionStats=map\[((?:[a-z_]+:\d+ ?)*)\]", line)
        if counters:
            print("admission", counters[1], flush=True)
        if re.search(r"(login|refresh) median=|postClose |allocBytesPerAttempt=|peak=|twoAppCompletions=|rejected=|processCluster |poolWaitCount=|timing=", line):
            print(line.strip(), flush=True)
    if result.returncode or "--- PASS: TestLoginAndRefreshIsolation (" not in output or "--- SKIP:" in output:
        # Only closed status projections may leave the private test output.
        failures = re.findall(
            r"(?:login UI did not provide CSRF \(status|authorize callback failed with|password login status|rotation failed with status|code exchange status) [0-9]{3}",
            output,
        )
        failures.extend(re.findall(
            r"strict load lost \d+ flows|KDF rejections \d+ vs HTTP unavailable \d+|"
            r"context deadline exceeded|Client.Timeout exceeded|too many open files|"
            r"connection reset by peer|inactive refreshed access|userinfo transport failure|"
            r"userinfo subject mismatch or unavailable, status \d{3}|introspection status \d{3}",
            output,
        ))
        print("failure counts", dict(Counter(failures)), flush=True)
        sites = sorted(set(re.findall(r'\w+\.go:\d+:', output)))
        raise RuntimeError(f"login profile failed {result.returncode}, sites {sites[:25]}")
    count = statements(sql) - before
    print("SQL total", count, "per flow", round(count/samples, 2), flush=True)
    delta = refresh_reads(sql) - reads
    print("refresh reads", delta, flush=True)
    check_plan(sql, env)
    lifecycle = any(s.startswith("-login-process") for s in extra)
    # Performance Schema is an aggregate budget, not a per-request trace.
    # Exact lock order and read count are enforced in TestRefreshLookupOrder.
    if not samples <= delta <= 2 * samples + (2 if lifecycle else 0):
        raise RuntimeError("missing digest data or refresh SQL budget exceeded")
    # Includes user creation, two userinfo reads and introspection. The separate
    # process scenario additionally seeds two sign-ins and exercises revocation.
    if not samples < count <= 155 * samples + (900 if lifecycle else 0):
        raise RuntimeError("missing SQL observation or query budget exceeded")
    return output


def evaluate_targets(output, login_limit, refresh_limit=100):
    # Continue only after a functionally successful run. A latency miss is
    # still a failure, but other independent samples remain valuable.
    measurements = re.findall(r"(login|refresh) median=\S+ p95=([0-9.]+)(ns|µs|ms|s) ", output)
    if len(measurements) != 2 or {row[0] for row in measurements} != {"login", "refresh"}:
        raise RuntimeError("missing latency observations")
    units = {"ns": 1, "µs": 1000, "ms": 1000000, "s": 1000000000}
    limits = {"login": login_limit, "refresh": refresh_limit}
    failures = []
    for stage, value, unit in measurements:
        if round(float(value) * units[unit]) > limits[stage] * 1000000:
            failures.append(stage)
    return failures


def campaign(lane, env, directory, sql, cid, *, observe=False):
    env["AUTHOVA_TEST_MYSQL_DSN"] += "&interpolateParams=true"
    env.update(GOMAXPROCS="8", GOGC="100")
    binary = Path(directory) / "login.test"
    colocated = lane in ("colocated", "locality", "dedicated")
    if colocated:
        arch = run("docker", "inspect", "-f", "{{.Image}}", cid).decode().strip()
        arch = run("docker", "image", "inspect", "-f", "{{.Architecture}}", arch).decode().strip()
        if arch not in ("amd64", "arm64"):
            raise RuntimeError("unsupported Linux architecture")
        env.update(GOOS="linux", GOARCH=arch, CGO_ENABLED="0")
    run("go", "test", "-c", "-o", binary, "./internal/integration", env=env)
    if colocated:
        binary.chmod(0o555)
    if lane == "smoke":
        for case in (
            "TestIdentityReviewRegression",
            "TestAgentConcurrentRefreshReplay", "TestAgentRejectedRefreshDoesNotConsumeCredential",
            "TestOrganizationDirectoryAndOIDCLifecycle", "TestAgentDelegationConsentRefreshAndUserRevocation",
        ):
            gate(env, case)
    if lane == "cluster":
        core = Path(directory) / "authova"
        run("go", "build", "-o", core, "./cmd/authova", env=env)
        with cache(env) as shared:
            load(shared, sql, binary, 100, 24, 50, 4, 2, [f"-login-process-core={core}"])
    elif lane == "smoke":
        load(env, sql, binary, 100, 24, 50, 5, 2)
    elif lane == "release":
        limits = ["-login-p95-limit=5s", "-refresh-p95-limit=250ms"]
        load(env, sql, binary, 200, 200, 50, 5, 2, limits)
        load(env, sql, binary, 200, 200, 50, 4, 1, limits + ["-login-peer"])
    elif lane in ("optimized", "colocated"):
        # Opt-in, for a dedicated host. Do not change the regular CI budgets.
        env.update(GOMAXPROCS="10", GOGC="150")
        misses = []
        for iteration in range(1, 6):
            print("optimized round", iteration, flush=True)
            for mode, slots, app, extra, limit in (
                ("single", 7 if colocated else 6, 3, [], 3500),
                ("pair", 5 if colocated else 4, 2, ["-login-peer"], 3000),
            ):
                result = load(env, sql, binary, 200, 200, 50, slots, app, extra, mysql=cid if colocated else None)
                for stage in evaluate_targets(result, limit):
                    misses.append((iteration, mode, stage))
        if misses:
            raise RuntimeError(f"experimental latency objectives missed {misses}")
    elif lane in ("headroom", "locality", "dedicated"):
        env.update(GOMAXPROCS="12" if lane == "dedicated" else "10", GOGC="150")
        target = cid if colocated else None
        extra = ["-login-observe-rtt"] if observe else []
        misses = []
        for iteration in range(1, 6 if lane == "dedicated" else 2):
            burst = load(env, sql, binary, 200, 200, 50, 5, 2, ["-login-peer", *extra], mysql=target)
            misses.extend((iteration, stage) for stage in evaluate_targets(burst, 2500, 80))
        sustained = load(env, sql, binary, 2000, 50, 50, 7, 3, ["-login-sustained", *extra], mysql=target)
        rate = re.search(r"completedPerSecond=([0-9.]+)", sustained)
        if not rate or float(rate[1]) < 65:
            misses.append("throughput")
        if misses:
            raise RuntimeError(f"headroom objectives missed {misses}")
    elif lane == "tuning":
        # Reserved for a host with enough RAM for 7 or 2x5 Argon2 workers.
        load(env, sql, binary, 200, 200, 50, 7, 3)
        load(env, sql, binary, 200, 200, 50, 5, 2, ["-login-peer"])
    elif lane == "sustained":
        load(env, sql, binary, 2000, 50, 50, 5, 2, ["-login-sustained"])
        gate(dict(env, AUTHOVA_TEST_DIRECTORY_SCALE="100000"), "TestSyntheticDirectoryProjection")
    else:
        for hot, workers in ((50, 200), (90, 100), (100, 100)):
            load(env, sql, binary, 200, workers, hot, 5, 2)
        load(env, sql, binary, 200, 200, 50, 4, 1, ["-login-peer"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--lane", choices=("smoke", "cluster", "capacity", "release", "sustained", "tuning", "optimized", "colocated", "headroom", "locality", "dedicated"), required=True)
    parser.add_argument("--cpus", type=int, choices=(2, 4, 8), default=2)
    parser.add_argument("--observe-rtt", action="store_true")
    args = parser.parse_args()
    if args.observe_rtt:
        if args.lane not in ("headroom", "locality", "dedicated"):
            parser.error("--observe-rtt requires headroom, locality or dedicated")
        print("diagnostic observer enabled", flush=True)
    print("login lane", args.lane, flush=True)
    print("DB CPU ceiling", args.cpus, flush=True)
    from campaign_result import campaign_result
    with campaign_result("login-" + args.lane) as metrics:
        metrics.update(db_cpus=args.cpus, observe=args.observe_rtt)
        with_mysql(campaign=lambda *a: campaign(args.lane, *a, observe=args.observe_rtt), cpus=args.cpus)
    print("login campaign PASS", args.lane, flush=True)
