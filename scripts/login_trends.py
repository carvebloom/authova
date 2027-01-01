"""Summarize closed login samples. Never persist HTTP bodies or test output."""

import argparse
import json
import math
import os
from pathlib import Path
import re
import statistics


def summarize(log):
    final = re.search(r"owned MySQL removed\n(?:campaign result ([^\n]+)\n)?login campaign PASS (\w+)\s*\Z", log)
    if not final or "Traceback" in log:
        raise ValueError("incomplete campaign")
    if final[1]:
        event = json.loads(final[1])
        if (event.get("name") != "login-" + final[2] or event.get("status") != "passed"
                or event.get("schema") != "authova-campaign/v1"):
            raise ValueError("campaign result mismatch")
    rows = {}
    for block in log.split("\nprofile ")[1:]:
        profile = block.splitlines()[0]
        if not re.fullmatch(r"\d+ \d+ \d+ \d+ \d+ (primary|peer)", profile):
            raise ValueError("unexpected profile")
        def one(pattern):
            values = re.findall(pattern, block)
            if len(values) != 1:
                raise ValueError("missing or duplicate measurement")
            return values[0]

        samples = int(profile.split()[0])
        if int(one(r"rejected=0 completed=(\d+)")) != samples:
            raise ValueError("incomplete flow count")
        plans = ("refresh", "account", "identifier") if final[1] else ("refresh",)
        if any(block.count(name + " plan PRIMARY const 1") != 1 for name in plans) or int(one(r"postClose goroutineDelta=(-?\d+)")) > 0:
            raise ValueError("missing cleanup or plan")
        metrics = dict(flows_s=float(one(r"completedPerSecond=([\d.]+)")),
                       sql_per_flow=int(one(r"SQL total (\d+)")) / samples,
                       allocations_B=int(one(r"allocBytesPerAttempt=(\d+)")))
        for stage in ("login", "refresh"):
            for percentile in ("p95", "p99"):
                value, unit = one(r"\b" + stage + r" median=.*? " + percentile + r"=([\d.]+)(ns|µs|ms|s)\b")
                metrics[stage + "_" + percentile + "_ms"] = float(value) * {"ns":.000001, "µs":.001, "ms":1, "s":1000}[unit]
        if not all(math.isfinite(v) and v > 0 for v in metrics.values()):
            raise ValueError("invalid metric")
        rows.setdefault(profile, []).append(metrics)
    if not rows:
        raise ValueError("empty campaign")
    return {key: dict(rounds=len(data), **{
        metric: statistics.median(d[metric] for d in data) for metric in data[0]
    }) for key, data in rows.items()}


def validate_campaign(lane, rows):
    if lane == "capacity":
        expected = dict.fromkeys(("200 200 50 5 2 primary", "200 100 90 5 2 primary",
                                  "200 100 100 5 2 primary", "200 200 50 4 1 peer"), 1)
    elif lane in ("optimized", "colocated"):
        single, pair = (6, 4) if lane == "optimized" else (7, 5)
        expected = {f"200 200 50 {single} 3 primary": 5, f"200 200 50 {pair} 2 peer": 5}
    elif lane in ("headroom", "locality", "dedicated"):
        expected = {"200 200 50 5 2 peer": 5 if lane == "dedicated" else 1, "2000 50 50 7 3 primary": 1}
    elif lane == "sustained":
        expected = {"2000 50 50 5 2 primary": 1}
    else:
        raise ValueError("unknown lane")
    if {name: row["rounds"] for name, row in rows.items()} != expected:
        raise ValueError("missing or unexpected samples")


def regressions(base, current):
    if base.keys() != current.keys():
        raise ValueError("profile mismatch")
    for profile, metrics in current.items():
        old = base[profile]
        if old.keys() != metrics.keys() or metrics["rounds"] != old["rounds"]:
            raise ValueError("sample mismatch")
        for name, value in metrics.items():
            ref = old[name]
            if type(ref) not in (int, float) or not math.isfinite(ref) or ref <= 0:
                raise ValueError("invalid baseline")
            regressed = value < ref * .9 if name == "flows_s" else value > ref * 1.1
            if regressed:
                yield profile, name


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("log", type=Path)
    parser.add_argument("--profile", required=True, choices=["capacity", "colocated", "optimized", "headroom", "locality", "dedicated", "sustained"])
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--baseline", type=Path)
    args = parser.parse_args()
    log = args.log.read_text()
    if re.findall(r"^login (?:lane|campaign PASS) (\w+)$", log, re.M) != [args.profile, args.profile]:
        raise SystemExit("profile mismatch")
    cpu, = re.findall(r"^DB CPU ceiling (\d+)$", log, re.M)
    label = f"{args.profile}-db{cpu}-{os.uname().sysname}-{os.uname().machine}"
    if "diagnostic observer enabled" in log:
        label += "-observed"
    current = summarize(log)
    validate_campaign(args.profile, current)
    with args.out.open("x") as f:
        json.dump({label:current}, f, indent=2, sort_keys=True)
    summary = "### Login " + label + "\n\n```json\n" + json.dumps(current, indent=2) + "\n```\n"
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as f:
            f.write(summary)
    if args.baseline:
        baseline = json.loads(args.baseline.read_text())
        if set(baseline) != {label}:
            raise SystemExit("environment mismatch")
        issues = list(regressions(baseline[label], current))
        if issues:
            raise SystemExit(f"login regressions over 10%: {issues}")
