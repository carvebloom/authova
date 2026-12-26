import runpy
from pathlib import Path
import unittest
from unittest.mock import Mock


Lab = runpy.run_path(
    str(Path(__file__).resolve().parents[1] / "automatic-failover.py")
)["Lab"]


class RefusalEvidence(unittest.TestCase):
    def test_requires_attributed_live_rejection(self):
        def snapshot(rejections, ready=0):
            return {
                'authova_router_state{reason="insufficient_votes"}': 1,
                "authova_router_writer_available": ready,
                "authova_router_no_writer_rejections_total": rejections,
            }

        for label, result, count, ready, alive in [
            ("TLS or command failed locally", None, 3, 0, True),
            ("unrelated connection", None, 5, 0, True),
            ("client actually succeeded", "1", 4, 0, True),
            ("quorum recovered mid-test", None, 4, 1, True),
            ("router stopped", None, 4, 0, False),
            ("bound refusal", None, 4, 0, True),
        ]:
            with self.subTest(label=label):
                fixture = Mock()
                fixture.stats.side_effect = [
                    snapshot(3),
                    snapshot(3),
                    snapshot(count),
                    snapshot(count, ready),
                ]
                if not alive:
                    fixture.router_alive.side_effect = RuntimeError("router exited")
                if label == "bound refusal":
                    Lab.refusal(fixture, "mysql", lambda: result)
                else:
                    with self.assertRaises(RuntimeError):
                        Lab.refusal(fixture, "mysql", lambda: result)
