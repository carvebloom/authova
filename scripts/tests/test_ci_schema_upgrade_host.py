"""Qualify the production-target command projection with synthetic evidence."""

from dataclasses import replace
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ci"))
from schema_upgrade import GUARDED_MIGRATION, Refused, Stage, Trio
from schema_upgrade_host import (DAEMON, PROJECT, inspect_service, migrator_args,
                                 qualify_writer_stop, service_query, switch_argv,
                                 verify_daemon, writer_stop_argv)


def image(digit):
    return "sha256:" + digit * 64


def inspection(role, cid, active=True):
    return [{
        "Id": cid,
        "Name": "/" + PROJECT + "-" + role + "-1",
        "Image": image("a" if role != "console" else "b"),
        "Config": {
            "Cmd": {"core": ["serve"], "worker": ["worker"], "console": []}[role],
            "Labels": {
                "com.docker.compose.project": PROJECT,
                "com.docker.compose.service": role,
                "com.docker.compose.container-number": "1",
                "com.docker.compose.oneoff": "False",
            },
            "Env": ["EXAMPLE=private"],
        },
        "RestartCount": 0,
        "State": {"StartedAt": "2026-11-29T04:03:00Z", "Running": active,
                  "Status": "running" if active else "exited"},
    }]


class SchemaUpgradeHostTests(unittest.TestCase):
    def setUp(self):
        self.core = inspect_service("core", "1" * 64, inspection("core", "1" * 64))
        self.worker = inspect_service("worker", "2" * 64, inspection("worker", "2" * 64))
        self.console = inspect_service("console", "3" * 64, inspection("console", "3" * 64))
        self.census = frozenset((self.core.cid, self.worker.cid))
        self.forward = Trio(image("e"), self.console.image, image("e"))
        self.fallback = Trio(image("f"), self.console.image, image("f"))
        self.layers = ("/owned/base.json", "/owned/override.json")

    def test_daemon_and_role_selection_are_exact(self):
        verify_daemon(DAEMON + " linux aarch64\n")
        with self.assertRaisesRegex(Refused, "UPGRADE_DAEMON"):
            verify_daemon("other-daemon linux aarch64")
        self.assertEqual(service_query("worker")[-1], "label=com.docker.compose.service=worker")
        with self.assertRaisesRegex(Refused, "UPGRADE_ROLE"):
            service_query("mysql")

    def test_foreign_non_singleton_or_wrong_command_refused(self):
        worker = inspection("worker", self.worker.cid)
        with self.assertRaisesRegex(Refused, "UPGRADE_SERVICE_INSPECT"):
            inspect_service("worker", self.worker.cid, worker * 2)
        worker[0]["Config"]["Cmd"] = ["serve"]
        with self.assertRaisesRegex(Refused, "UPGRADE_SERVICE_COMMAND"):
            inspect_service("worker", self.worker.cid, worker)
        worker[0]["Config"]["Labels"]["com.docker.compose.project"] = "foreign"
        with self.assertRaisesRegex(Refused, "UPGRADE_SERVICE_OWNERSHIP"):
            inspect_service("worker", self.worker.cid, worker)

    def test_writer_argv_selects_only_verified_core_and_worker(self):
        self.assertEqual(writer_stop_argv(self.core, self.worker, self.census),
                         ("stop", "--time", "30", self.core.cid, self.worker.cid))
        with self.assertRaisesRegex(Refused, "UPGRADE_WRITER_CENSUS"):
            writer_stop_argv(self.core, self.worker, self.census | {"external-cleanup"})
        with self.assertRaisesRegex(Refused, "UPGRADE_WRITER_STATE"):
            writer_stop_argv(self.core, self.console, frozenset((self.core.cid, self.console.cid)))

    def test_writer_stop_refuses_changed_start_or_replaced_instance(self):
        stopped = inspect_service("worker", self.worker.cid,
                                  inspection("worker", self.worker.cid, active=False))
        qualify_writer_stop(self.worker, stopped)
        for drift in (replace(stopped, started_at="later"), replace(stopped, cid="4" * 64),
                      replace(stopped, restart_count=1)):
            with self.assertRaisesRegex(Refused, "UPGRADE_WRITER_STOP_READBACK"):
                qualify_writer_stop(self.worker, drift)

    def test_forward_argv_preserves_layer_order_and_targets_three_roles(self):
        argv = switch_argv(Stage("switch-core-console-worker", self.forward),
                           self.layers, self.forward, self.console)
        self.assertEqual(argv, ("compose", "--project-name", PROJECT, "--env-file", "/dev/null",
                                "-f", self.layers[0], "-f", self.layers[1], "up", "--detach",
                                "--no-deps", "--no-build", "--pull", "never",
                                "--wait", "--wait-timeout", "90", "core", "console", "worker"))

    def test_fallback_excludes_console_and_refuses_console_image_drift(self):
        step = Stage("switch-core-worker", self.fallback)
        argv = switch_argv(step, self.layers, self.fallback, self.console)
        self.assertNotIn("console", argv)
        self.assertEqual(argv[-2:], ("core", "worker"))
        with self.assertRaisesRegex(Refused, "UPGRADE_FALLBACK_CONSOLE"):
            switch_argv(step, self.layers, self.fallback, replace(self.console, image=image("d")))

    def test_reject_path_escape_custom_argv_and_wrong_rendered_worker(self):
        step = Stage("switch-core-console-worker", self.forward)
        for path in ("../foreign", "/owned/../foreign", "/owned//base.json", "/owned/new\nline"):
            with self.assertRaisesRegex(Refused, "UPGRADE_SWITCH_LAYERS"):
                switch_argv(step, (self.layers[0], path), self.forward, self.console)
        with self.assertRaisesRegex(Refused, "UPGRADE_SWITCH_STAGE"):
            switch_argv(replace(step, argv=("up", "mysql")), self.layers, self.forward, self.console)
        with self.assertRaisesRegex(Refused, "UPGRADE_SWITCH_IMAGES"):
            switch_argv(step, self.layers, replace(self.forward, worker=image("d")), self.console)

    def test_migrator_keeps_single_entrypoint_and_literal_version_pair(self):
        step = Stage("guarded-migrate", self.forward, GUARDED_MIGRATION)
        self.assertEqual(migrator_args(step, self.forward, ("authova",)),
                         ("migrate", "--expect-from=1", "--expect-to=2"))
        for rejected, entrypoint in ((replace(step, images=self.fallback), ("authova",)),
                                     (replace(step, argv=("authova", "migrate")), ("authova",)),
                                     (step, ("sh",))):
            with self.assertRaisesRegex(Refused, "UPGRADE_MIGRATOR"):
                migrator_args(rejected, self.forward, entrypoint)


if __name__ == "__main__":
    unittest.main()
