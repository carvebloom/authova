import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class RolloutGate(unittest.TestCase):
    def test_only_identical_valid_contracts_pass(self):
        gate = Path(__file__).resolve().parents[1] / "check-rollout.py"
        v8 = json.dumps({"schema_version": 8, "mysql_catalog_sha256": "a" * 64})
        v7 = v8.replace(" 8", " 7")
        with tempfile.TemporaryDirectory() as root:
            paths = [Path(root) / role for role in ("current", "candidate", "rollback")]
            for values, code, reason in [
                ([v8, v8, v8], 0, "SAME_SCHEMA_ONLY"),
                ([v7, v8, v8], 1, "OFFLINE_UPGRADE_REQUIRED"),
                ([v8, v8, v7], 1, "INCOMPATIBLE_ROLLBACK"),
                ([v8.replace("a" * 64, "b" * 64), v8, v8], 1, "SCHEMA_CONFLICT"),
                ([v8, v8, '{"schema_version":8,' + v8[1:]], 2, "INVALID_OR_MISSING_CONTRACT"),
                ([v8, v8, ""], 2, "INVALID_OR_MISSING_CONTRACT"),
            ]:
                with self.subTest(reason=reason):
                    for path, value in zip(paths, values):
                        path.write_text(value, encoding="utf-8")
                    p = subprocess.run([sys.executable, "-B", gate, *paths], capture_output=True, text=True, timeout=5)
                    self.assertEqual((p.returncode, (p.stdout + p.stderr).strip()), (code, reason))
