"""Compare only same-class main runs. Keep one agreed reference for two observations."""
import argparse
import json
import os
from pathlib import Path
import subprocess

from login_trends import regressions, validate_campaign


def gh(*args):
    return subprocess.check_output(["gh", *args], text=True, timeout=45)


def previous(directory, name):
    runs = json.loads(gh("run", "list", "--workflow", "login-performance.yml",
                         "--branch", "main", "--status", "success", "--limit", "12",
                         "--json", "databaseId,event"))
    for run in runs:
        if run["event"] not in ("schedule", "workflow_dispatch"):
            continue
        rid = str(int(run["databaseId"]))
        if rid == os.environ["GITHUB_RUN_ID"]:
            continue
        data = json.loads(gh("api", f"repos/{{owner}}/{{repo}}/actions/runs/{rid}/artifacts"))
        if not any(a["name"] == name and not a["expired"] for a in data["artifacts"]):
            continue
        target = directory / rid
        gh("run", "download", rid, "--name", name, "--dir", str(target))
        yield json.loads((target / "login.json").read_text())


def compare(current, history):
    label, = current
    now = current[label]
    validate_campaign("capacity", now)
    samples = []
    for record in history:
        if set(record) != {label}:
            continue
        row = record[label]
        validate_campaign("capacity", row)
        samples.append(row)
        if len(samples) == 2:
            break
    if not samples:
        return "notice", "No matching historical baseline"
    reference = samples[-1]
    issues = set(regressions(reference, now))
    repeated = issues.intersection(regressions(reference, samples[0]))
    if repeated:
        return "warning", f"Two runs regressed over 10 percent: {sorted(repeated)}"
    if issues:
        return "notice", f"Single run drift over 10 percent: {sorted(issues)}"
    return "notice", "No regression over 10 percent"


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("current", type=Path)
    parser.add_argument("artifact")
    args = parser.parse_args()
    level, text = compare(json.loads(args.current.read_text()),
                          previous(args.current.parent, args.artifact))
    print(f"::{level}::{text}")
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as f:
        print(text, file=f)
