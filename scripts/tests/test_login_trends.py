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
