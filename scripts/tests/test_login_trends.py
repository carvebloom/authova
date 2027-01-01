from pathlib import Path
import runpy
import unittest

trends = runpy.run_path(str(Path(__file__).resolve().parents[1] / "login_trends.py"))
summarize, regressions = trends["summarize"], trends["regressions"]

LOG = """
profile 200 200 50 5 2 peer
rejected=0 completed=200
allocBytesPerAttempt=1234 gcCycles=7
peak=200 completedPerSecond=80.00
login median=1s p95=2s p99=2.2s
refresh median=7ms p95=9ms p99=11111µs
postClose goroutineDelta=0
SQL total 28200 per flow 141
refresh plan PRIMARY const 1
owned MySQL removed
login campaign PASS headroom
"""


class Trends(unittest.TestCase):
    def test_closed_campaign_and_all_point_plans(self):
        event = 'campaign result {"name":"login-headroom","schema":"authova-campaign/v1","status":"passed"}'
        current = LOG.replace("owned MySQL removed", "account plan PRIMARY const 1\nidentifier plan PRIMARY const 1\nowned MySQL removed\n" + event)
        self.assertEqual(summarize(current), summarize(LOG))
        for invalid in ("passed", "login-headroom", "identifier plan", "account plan"):
            with self.assertRaises(ValueError):
                summarize(current.replace(invalid, "bad"))

    def test_aggregate(self):
        base = summarize(LOG)
        name, = base
        self.assertEqual(base[name]["refresh_p99_ms"], 11.111)
        self.assertEqual(base[name]["sql_per_flow"], 141)
        self.assertEqual(base[name]["login_p95_ms"], 2000)
        changed = summarize(LOG.replace("80.00", "65.00").replace("p95=2s", "p95=3s"))
        self.assertEqual(set(regressions(base, changed)), {(name, "flows_s"), (name, "login_p95_ms")})
        self.assertFalse(list(regressions(base, base)))

    def test_partial_results_or_incompatible_budget(self):
        for missing in ("completed=200", "campaign PASS", "removed", "p99=2.2s", "rejected=0", "goroutineDelta=0"):
            with self.assertRaises(ValueError):
                summarize(LOG.replace(missing, ""))
        with self.assertRaises(ValueError):
            list(regressions(summarize(LOG), summarize(LOG.replace("peer", "primary"))))

    def test_missing_or_repeated_profile(self):
        rows = summarize(LOG)
        validate = trends["validate_campaign"]
        with self.assertRaises(ValueError):
            validate("headroom", rows)
        rows["2000 50 50 7 3 primary"] = {"rounds": 1}
        validate("headroom", rows)
        rows["2000 50 50 7 3 primary"]["rounds"] = 2
        with self.assertRaises(ValueError):
            validate("headroom", rows)

    def test_dedicated_requires_all_five_rounds(self):
        rows = {"200 200 50 5 2 peer": {"rounds": 4}, "2000 50 50 7 3 primary": {"rounds": 1}}
        with self.assertRaises(ValueError):
            trends["validate_campaign"]("dedicated", rows)
        rows["200 200 50 5 2 peer"]["rounds"] = 5
        trends["validate_campaign"]("dedicated", rows)


class History(unittest.TestCase):
    @staticmethod
    def compare(current, history):
        import sys
        from unittest.mock import patch
        with patch.object(sys, "path", [str(Path(__file__).resolve().parents[1]), *sys.path]):
            compare = runpy.run_path(str(Path(__file__).resolve().parents[1] / "login_history.py"))["compare"]
        return compare(current, history)

    def test_repeated_drift_and_incompatible_runs(self):
        def sample(rate):
            return {"capacity-db2": {
                key: {"rounds": 1, "flows_s": rate, "login_p95_ms": 300}
                for key in ("200 200 50 5 2 primary", "200 100 90 5 2 primary",
                            "200 100 100 5 2 primary", "200 200 50 4 1 peer")
            }}
        old, now = sample(100), sample(80)
        self.assertIn("No matching", self.compare(now, [{"other": {}}])[1])
        self.assertIn("Single", self.compare(now, [old])[1])
        self.assertEqual(self.compare(now, [now, old])[0], "warning")
        self.assertEqual(self.compare(old, [now, old])[0], "notice")
        self.assertIn("No regression", self.compare(sample(90), [old])[1])
        with self.assertRaises(ValueError):
            self.compare(now, [{"capacity-db2": {}}])


class CampaignRecord(unittest.TestCase):
    def test_failure_cannot_be_reported_as_pass_or_leak_exception(self):
        import contextlib
        import io
        import json
        import os
        from unittest.mock import patch
        capture = runpy.run_path(str(Path(__file__).resolve().parents[1] / "campaign_result.py"))["campaign_result"]
        output = io.StringIO()
        with patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": ""}), contextlib.redirect_stdout(output):
            with self.assertRaises(RuntimeError):
                with capture("login-capacity") as metrics:
                    metrics["db_cpus"] = 2
                    raise RuntimeError("SENSITIVE_TEST_CANARY")
        self.assertNotIn("CANARY", output.getvalue())
        record = json.loads(output.getvalue().split(" ", 2)[2])
        self.assertEqual(record["status"], "failed")
        self.assertEqual(record["metrics"], {"db_cpus": 2})
