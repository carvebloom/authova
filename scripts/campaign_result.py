"""Only aggregate numbers and fixed, source-owned labels enter CI summaries."""
from contextlib import contextmanager
import json
import os
import time


@contextmanager
def campaign_result(name):
    started = time.monotonic()
    metrics = {}
    status = "failed"
    try:
        yield metrics
        status = "passed"
    finally:
        record = {"schema": "authova-campaign/v1", "name": name, "status": status,
                  "elapsed_s": round(time.monotonic() - started, 3), "metrics": metrics}
        line = json.dumps(record, allow_nan=False, sort_keys=True)
        print("campaign result", line, flush=True)
        if os.getenv("GITHUB_STEP_SUMMARY"):
            with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as f:
                print(f"### {name}\n\n```json\n{line}\n```\n", file=f)
