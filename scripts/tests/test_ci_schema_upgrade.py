"""Exercise the migration stage protocol without Docker or a database."""

from contextlib import contextmanager
from dataclasses import replace
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ci"))
from schema_upgrade import (APP_WRITERS, GUARDED_MIGRATION, ROLES, Backup, Catalog,
                            NativeResult, Plan, Refused, Restore, Snapshot, Trio, execute)


def image(char):
    return "sha256:" + char * 64


def plan_for(direction):
    v1, v2 = Catalog(1, False, "1" * 64), Catalog(2, False, "2" * 64)
    old = Trio(image("1"), image("2"), image("3"))
    forward = Trio(image("a"), image("b"), image("a"))
    active = forward if direction == "fallback" else old
    before = Snapshot("source-mysql", "a" * 64, "b" * 64,
                      v2 if direction == "fallback" else v1, active,
                      "c" * 64, "d" * 64, True, frozenset(ROLES),
                      APP_WRITERS | {"scheduled-cleanup"})
    return Plan("e" * 64, before, v1, v2, forward, image("f"), "3" * 64, "4" * 64)


class FakeHost:
    def __init__(self, plan):
        self.plan = plan
        self.state = plan.before
        self.claimed = False
        self.leased = False
        self.events = []
        self.intercept = lambda step, result: result
        self.change_after_ack = lambda step: None

    @contextmanager
    def claim(self, plan, direction):
        if self.claimed:
            raise Refused("OPERATION_ALREADY_CONSUMED")
        self.claimed = True
        self.leased = True
        try:
            yield
        finally:
            self.leased = False

    def inspect(self):
        if not self.leased:
            raise Refused("LEASE_INACTIVE")
        return self.state

    def intent(self, operation, step, expected):
        self.events.append(("intent", step.name))

    def ack(self, operation, step, result, after):
        self.events.append(("ack", step.name))
        self.change_after_ack(step)

    def invoke(self, step, expected):
        if self.state != expected or self.events[-1] != ("intent", step.name):
            raise Refused("HOST_CAS_OR_INTENT")
        self.events.append(("invoke", step.name))
        result = NativeResult(0, True, True, True, "f" * 64)
        if step.name == "hold-ingress":
            self.state = replace(expected, ingress_open=False)
        elif step.name == "quiesce-all-writers":
            self.state = replace(expected, running=frozenset(("console",)), writers=frozenset())
        elif step.name == "consistent-backup":
            result = replace(result, backup=Backup("0" * 64, expected.database, expected.catalog,
                                                   expected.storage_binding))
        elif step.name == "independent-restore-check":
            result = replace(result, restore=Restore(step.backup.artifact, "other-mysql", "9" * 64,
                                                     expected.catalog, True))
        elif step.name == "guarded-migrate":
            if step.argv != GUARDED_MIGRATION or step.images != self.plan.forward:
                raise Refused("WRONG_MIGRATION_COMMAND")
            self.state = replace(expected, catalog=self.plan.version2)
        elif step.name.startswith("switch-"):
            console = "8" * 64 if step.name == "switch-core-console-worker" else expected.console_instance
            self.state = replace(expected, images=step.images, running=frozenset(ROLES),
                                 deployment="7" * 64, writers=APP_WRITERS, console_instance=console)
        elif step.name == "publish-control":
            self.state = replace(expected, control="6" * 64)
        elif step.name == "open-ingress":
            self.state = replace(expected, ingress_open=True)
        return self.intercept(step, result)


class SchemaUpgradeTests(unittest.TestCase):
    def setUp(self):
        self.plan = plan_for("upgrade")
        self.host = FakeHost(self.plan)

    def assert_stops_at(self, stage, expected="STAGE_POSTCONDITION", direction="upgrade"):
        with self.assertRaisesRegex(Refused, expected):
            execute(self.plan, self.host, direction)
        self.assertEqual(self.host.events[-1], ("invoke", stage))
        self.assertFalse(self.host.state.ingress_open)
        self.assertFalse(self.host.leased)

    def test_upgrade_orders_intent_restore_migration_and_group_switch(self):
        result = execute(self.plan, self.host, "upgrade")
        stages = ("hold-ingress", "quiesce-all-writers", "consistent-backup",
                  "independent-restore-check", "guarded-migrate", "switch-core-console-worker",
                  "accept-while-isolated", "publish-control", "open-ingress")
        self.assertEqual(self.host.events, [(verb, stage) for stage in stages
                                            for verb in ("intent", "invoke", "ack")])
        self.assertEqual(result.catalog, self.plan.version2)
        self.assertEqual(result.images, self.plan.forward)
        self.assertTrue(result.ingress_open)
        self.assertFalse(self.host.leased)
        with self.assertRaisesRegex(Refused, "OPERATION_ALREADY_CONSUMED"):
            execute(self.plan, self.host, "upgrade")

    def test_fallback_never_migrates_and_keeps_console(self):
        plan = plan_for("fallback")
        host = FakeHost(plan)
        result = execute(plan, host, "fallback")
        self.assertNotIn(("invoke", "guarded-migrate"), host.events)
        self.assertIn(("invoke", "switch-core-worker"), host.events)
        self.assertEqual(result.images, plan.fallback)
        self.assertEqual(result.console_instance, plan.before.console_instance)
        self.assertEqual(result.catalog, plan.version2)
        self.assertEqual(result.database, plan.before.database)
        self.assertEqual(result.storage_binding, plan.before.storage_binding)

    def test_writer_remaining_prevents_backups_and_migration(self):
        def intercept(step, result):
            if step.name == "quiesce-all-writers":
                self.host.state = replace(self.host.state, writers=frozenset(("scheduled-cleanup",)))
            return result
        self.host.intercept = intercept
        self.assert_stops_at("quiesce-all-writers")

    def test_restore_same_volume_is_not_independent(self):
        self.host.intercept = lambda step, result: (
            replace(result, restore=replace(result.restore, storage_binding=self.plan.before.storage_binding))
            if step.name == "independent-restore-check" else result)
        self.assert_stops_at("independent-restore-check")

    def test_backup_bound_to_another_database_refuses(self):
        self.host.intercept = lambda step, result: (
            replace(result, backup=replace(result.backup, database="other-mysql"))
            if step.name == "consistent-backup" else result)
        self.assert_stops_at("consistent-backup")

    def test_unknown_migration_exit_is_not_acknowledged_or_retried(self):
        self.host.intercept = lambda step, result: (
            replace(result, exit_code=None, known_return=False) if step.name == "guarded-migrate" else result)
        self.assert_stops_at("guarded-migrate", "STAGE_NATIVE")

    def test_dirty_catalog_prevents_switch(self):
        def intercept(step, result):
            if step.name == "guarded-migrate":
                self.host.state = replace(self.host.state, catalog=replace(self.plan.version2, dirty=True))
            return result
        self.host.intercept = intercept
        self.assert_stops_at("guarded-migrate")

    def test_drift_between_ack_and_next_intent_refuses(self):
        def drift(step):
            if step.name == "independent-restore-check":
                self.host.state = replace(self.host.state, control="7" * 64)
        self.host.change_after_ack = drift
        with self.assertRaisesRegex(Refused, "STAGE_BEFORE_CAS"):
            execute(self.plan, self.host, "upgrade")
        self.assertEqual(self.host.events[-1], ("ack", "independent-restore-check"))

    def test_old_worker_image_prevents_acceptance(self):
        def intercept(step, result):
            if step.name == "switch-core-console-worker":
                self.host.state = replace(self.host.state,
                                          images=replace(self.plan.forward, worker=self.plan.before.images.worker))
            return result
        self.host.intercept = intercept
        self.assert_stops_at("switch-core-console-worker")

    def test_recreated_console_refuses_fallback_even_with_same_image(self):
        self.plan = plan_for("fallback")
        self.host = FakeHost(self.plan)
        def intercept(step, result):
            if step.name == "switch-core-worker":
                self.host.state = replace(self.host.state, console_instance="8" * 64)
            return result
        self.host.intercept = intercept
        self.assert_stops_at("switch-core-worker", direction="fallback")

    def test_failed_acceptance_leaves_public_ingress_closed(self):
        self.host.intercept = lambda step, result: (
            replace(result, exit_code=1) if step.name == "accept-while-isolated" else result)
        self.assert_stops_at("accept-while-isolated", "STAGE_NATIVE")
        self.assertEqual(self.host.state.control, self.plan.before.control)

    def test_no_migration_without_a_durable_intent(self):
        persist = self.host.intent

        def fail_migration_intent(operation, stage, expected):
            if stage.name == "guarded-migrate":
                raise OSError("OWN injected journal failure")
            persist(operation, stage, expected)

        self.host.intent = fail_migration_intent
        with self.assertRaises(OSError):
            execute(self.plan, self.host, "upgrade")
        self.assertEqual(self.host.events[-1], ("ack", "independent-restore-check"))
        self.assertEqual(self.host.state.catalog, self.plan.version1)
        self.assertFalse(self.host.leased)


if __name__ == "__main__":
    unittest.main()
