from pathlib import Path
import runpy
import unittest


class ArchitectureBoundaries(unittest.TestCase):
    def test_layers(self):
        script = Path(__file__).resolve().parents[1] / "migration/check-boundaries.py"
        check = runpy.run_path(str(script))["crosses_boundary"]
        for layer, target, forbidden in (
            ("internal/transport", "internal/storage/sqlstore", True),
            ("internal/application", "internal/transport", True),
            ("internal/application", "internal/ports", False),
            ("internal/ports", "internal/application", True),
            ("internal/domain", "internal/ports", True),
            ("internal/transport", "internal/ent/user", True),
            ("console", "internal/runtimehttp", False),
            ("console", "internal/endpoint", False),
            ("console", "internal/endpoint/other", True),
            ("console", "internal/domain", True),
            ("contracts/sdk", "contracts/internal/other", True),
            ("contracts/mcpquery", "internal/storage", True),
        ):
            with self.subTest(layer=layer, target=target):
                self.assertEqual(check(layer, target), forbidden)
