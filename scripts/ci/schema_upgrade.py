"""Sequence a reviewed Authova 1→2 release on an admitted host.

The host adapter owns approval verification, the exclusive lease, durable
journaling, native commands and the authoritative writer inventory. This
module has no CLI or direct access to a daemon, credentials or an approval key.
"""

from __future__ import annotations

from contextlib import AbstractContextManager
from dataclasses import dataclass, replace
import re
from typing import Protocol


GUARDED_MIGRATION = ("authova", "migrate", "--expect-from=1", "--expect-to=2")
ROLES = ("core", "console", "worker")
APP_WRITERS = frozenset(("core", "worker"))


class Refused(RuntimeError):
    """The admitted runner must stop and reconcile the durable stage intent."""


def require(ok, code):
    if not ok:
        raise Refused(code)


def digest(value):
    return isinstance(value, str) and re.fullmatch("[0-9a-f]{64}", value) is not None


@dataclass(frozen=True)
class Trio:
    core: str
    console: str
    worker: str

    def valid(self):
        return all(isinstance(image, str) and re.fullmatch("sha256:[0-9a-f]{64}", image) for image in (
            self.core, self.console, self.worker
        ))


@dataclass(frozen=True)
class Catalog:
    version: int
    dirty: bool
    history: str


@dataclass(frozen=True)
class Snapshot:
    database: str
    # Digest of the verified mount, key-ref and network identity projection.
    storage_binding: str
    control: str
    catalog: Catalog
    images: Trio
    # Bound CIDs/start identities and verified service configuration. Adapter
    # includes the worker command, which must be the literal "worker".
    deployment: str
    # Stable CID/start/config identity of the Console, independent of health.
    console_instance: str
    ingress_open: bool
    running: frozenset[str]
    # Complete active writer set, including maintenance and scheduled jobs.
    writers: frozenset[str]


@dataclass(frozen=True)
class Plan:
    operation: str
    before: Snapshot
    version1: Catalog
    version2: Catalog
    forward: Trio
    fallback_core: str
    forward_bundle: str
    fallback_bundle: str

    @property
    def fallback(self):
        return Trio(self.fallback_core, self.forward.console, self.fallback_core)


@dataclass(frozen=True)
class Backup:
    artifact: str
    database: str
    catalog: Catalog
    storage_binding: str


@dataclass(frozen=True)
class Restore:
    backup_artifact: str
    database: str
    storage_binding: str
    catalog: Catalog
    isolated: bool


@dataclass(frozen=True)
class Stage:
    name: str
    images: Trio | None = None
    argv: tuple[str, ...] = ()
    backup: Backup | None = None


@dataclass(frozen=True)
class NativeResult:
    exit_code: int | None
    known_return: bool
    timely: bool
    io_closed: bool
    evidence: str
    backup: Backup | None = None
    restore: Restore | None = None


class AdmittedHost(Protocol):
    def claim(self, plan: Plan, direction: str) -> AbstractContextManager[None]:
        """Verify approval, resolve exact bundle pins and acquire a fresh operation.

        Release the exclusive lease on exit, including on a refusal. Retain
        unresolved durable intents and reject an already consumed operation.
        """

    def inspect(self) -> Snapshot:
        """Read target, verified configuration and complete writer inventory."""

    def intent(self, operation: str, step: Stage, expected: Snapshot) -> None:
        """Persist once, fail on duplicate or stale authority."""

    def invoke(self, step: Stage, expected: Snapshot) -> NativeResult:
        """Use a pinned native implementation and recheck CAS before acting.

        Accept rechecks real health/OIDC/static and runtime semantics without
        opening public ingress. Restore check uses a different isolated storage
        identity. Recompute/validate deployment binding, workers and config
        from actual state, never echo the requested target as its readback.
        Quiesce stops every writer and Core/Worker while preserving Console.
        """

    def ack(self, operation: str, step: Stage, result: NativeResult, after: Snapshot) -> None:
        """Durably bind known exit and verified postcondition to the intent."""


def _validate(plan, direction):
    state = plan.before
    require(direction in ("upgrade", "fallback"), "DIRECTION")
    require(digest(plan.operation) and digest(plan.forward_bundle) and digest(plan.fallback_bundle)
            and plan.forward_bundle != plan.fallback_bundle, "ARTIFACT_BINDING")
    require(plan.forward.valid() and plan.fallback.valid()
            and plan.forward.core == plan.forward.worker
            and plan.forward.core != plan.fallback_core, "IMAGE_ROLE_BINDING")
    require(type(plan.version1.version) is int and type(plan.version2.version) is int
            and plan.version1.version == 1 and plan.version2.version == 2
            and plan.version1.dirty is False and plan.version2.dirty is False
            and digest(plan.version1.history) and digest(plan.version2.history)
            and plan.version1.history != plan.version2.history, "CATALOG_BINDING")
    require(state.catalog == (plan.version1 if direction == "upgrade" else plan.version2),
            "SOURCE_SCHEMA")
    require(state.database and digest(state.storage_binding) and digest(state.control)
            and digest(state.deployment) and digest(state.console_instance)
            and state.images.valid() and state.running == frozenset(ROLES)
            and APP_WRITERS <= state.writers, "SOURCE_RUNTIME")
    require(direction == "upgrade" or state.images == plan.forward, "FALLBACK_SOURCE_IMAGES")


def _advance(host, operation, before, stage, check):
    require(host.inspect() == before, "STAGE_BEFORE_CAS")
    host.intent(operation, stage, before)
    result = host.invoke(stage, before)
    require(result.known_return is True and type(result.exit_code) is int
            and result.exit_code == 0 and result.timely is True
            and result.io_closed is True and digest(result.evidence), "STAGE_NATIVE")
    after = host.inspect()
    require(check(after, result), "STAGE_POSTCONDITION")
    host.ack(operation, stage, result, after)
    return after, result


def execute(plan: Plan, host: AdmittedHost, direction: str) -> Snapshot:
    """Advance only on known success and independent matching readback.

    No automatic replay, rollback, restore or ingress reopen follows failure.
    A fallback is a separately approved operation against a fresh v2 snapshot.
    """
    _validate(plan, direction)
    with host.claim(plan, direction):
        return _execute(plan, host, direction)


def _execute(plan, host, direction):
    state = plan.before

    def advance(stage, check):
        nonlocal state
        state, result = _advance(host, plan.operation, state, stage, check)
        return result

    def transition(name, expected):
        advance(Stage(name), lambda after, _: after == expected)

    transition("hold-ingress", replace(state, ingress_open=False))
    transition("quiesce-all-writers", replace(state, running=frozenset(("console",)), writers=frozenset()))
    require(not state.ingress_open and not state.writers, "QUIESCENCE")

    def check_backup(after, result):
        b = result.backup
        return (after == state and b is not None and digest(b.artifact)
                and (b.database, b.catalog, b.storage_binding)
                == (state.database, state.catalog, state.storage_binding))

    backup = advance(Stage("consistent-backup"), check_backup).backup

    def check_restore(after, result):
        r = result.restore
        return (after == state and r is not None and r.backup_artifact == backup.artifact
                and r.isolated is True and r.database and r.database != state.database
                and digest(r.storage_binding) and r.storage_binding != state.storage_binding
                and r.catalog == state.catalog)

    advance(Stage("independent-restore-check", backup=backup), check_restore)
    if direction == "upgrade":
        expected = replace(state, catalog=plan.version2)
        advance(Stage("guarded-migrate", images=plan.forward, argv=GUARDED_MIGRATION),
                lambda after, _: after == expected)

    target = plan.forward if direction == "upgrade" else plan.fallback
    selected = tuple(role for role in ROLES if direction == "upgrade" or role != "console")
    step = Stage("switch-" + "-".join(selected), images=target)

    def check_switched(after, _):
        console_ok = (after.console_instance == state.console_instance if direction == "fallback"
                      else digest(after.console_instance) and after.console_instance != state.console_instance)
        return (digest(after.deployment) and after.deployment != state.deployment
                and console_ok
                and after == replace(state, images=target, deployment=after.deployment,
                                     console_instance=after.console_instance,
                                     running=frozenset(ROLES), writers=APP_WRITERS))

    advance(step, check_switched)
    transition("accept-while-isolated", state)

    def check_published(after, _):
        return digest(after.control) and after.control != state.control and after == replace(state, control=after.control)

    advance(Stage("publish-control", images=target), check_published)
    transition("open-ingress", replace(state, ingress_open=True))
    return state
