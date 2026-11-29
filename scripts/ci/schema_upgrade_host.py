"""Offline argv and singleton checks for the Authova production host adapter.

Inputs come from the admitted host's private inspection and sealed Compose
layers. This module does not execute commands, read configuration, or confer
approval. The caller holds the lease and rechecks input and target identity
before every native invocation.
"""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import PurePosixPath
import re

from schema_upgrade import GUARDED_MIGRATION, ROLES, Stage, Trio, digest, require


PROJECT = "authova-local-production-20261114"
DAEMON = "e5f1dd67-f739-478a-9b2c-21e775f2f91b"
ARCHITECTURE = "linux aarch64"


def verify_daemon(response: str) -> None:
    require(response.split() == [DAEMON, *ARCHITECTURE.split()], "UPGRADE_DAEMON")


def service_query(role: str) -> tuple[str, ...]:
    require(role in ROLES, "UPGRADE_ROLE")
    return ("ps", "--all", "--quiet", "--no-trunc", "--filter",
            "label=com.docker.compose.project=" + PROJECT, "--filter",
            "label=com.docker.compose.service=" + role)


@dataclass(frozen=True)
class Service:
    role: str
    cid: str
    image: str
    started_at: str
    restart_count: int
    running: bool
    status: str


def inspect_service(role: str, chosen: str, response: list) -> Service:
    """Bind a singleton selection and exact inspect response to one role."""
    require(role in ROLES and digest(chosen), "UPGRADE_SERVICE_SELECTOR")
    require(type(response) is list and len(response) == 1
            and type(response[0]) is dict and response[0].get("Id") == chosen,
            "UPGRADE_SERVICE_INSPECT")
    record = response[0]
    require(record.get("Name") == "/" + PROJECT + "-" + role + "-1",
            "UPGRADE_SERVICE_NAME")
    config, state = record.get("Config"), record.get("State")
    require(type(config) is dict and type(state) is dict, "UPGRADE_SERVICE_SHAPE")
    labels = config.get("Labels")
    require(type(labels) is dict
            and labels.get("com.docker.compose.project") == PROJECT
            and labels.get("com.docker.compose.service") == role
            and labels.get("com.docker.compose.container-number") == "1"
            and labels.get("com.docker.compose.oneoff") == "False",
            "UPGRADE_SERVICE_OWNERSHIP")
    image = record.get("Image")
    require(isinstance(image, str) and image.startswith("sha256:") and digest(image[7:]),
            "UPGRADE_SERVICE_IMAGE")
    if role in ("core", "worker"):
        require(config.get("Cmd") == ["worker" if role == "worker" else "serve"],
                "UPGRADE_SERVICE_COMMAND")
    count, started, running, status = (record.get("RestartCount"), state.get("StartedAt"),
                                       state.get("Running"), state.get("Status"))
    require(type(count) is int and count >= 0 and isinstance(started, str) and started
            and type(running) is bool and status in ("running", "exited")
            and running == (status == "running"), "UPGRADE_SERVICE_LIFECYCLE")
    return Service(role, chosen, image, started, count, running, status)


def writer_stop_argv(core: Service, worker: Service, active_writers: frozenset[str]) -> tuple[str, ...]:
    """Plan exact-CID stops after the independently verified external writer hold."""
    require(core.role == "core" and worker.role == "worker"
            and digest(core.cid) and digest(worker.cid) and core.cid != worker.cid
            and core.running and worker.running, "UPGRADE_WRITER_STATE")
    require(type(active_writers) is frozenset and active_writers == {core.cid, worker.cid},
            "UPGRADE_WRITER_CENSUS")
    return ("stop", "--time", "30", core.cid, worker.cid)


def qualify_writer_stop(before: Service, after: Service) -> None:
    require(before.running and after.status == "exited" and not after.running
            and (after.role, after.cid, after.image, after.started_at, after.restart_count)
            == (before.role, before.cid, before.image, before.started_at, before.restart_count),
            "UPGRADE_WRITER_STOP_READBACK")


def _layer_path(raw):
    return (type(raw) is str and raw.startswith("/") and not raw.startswith("//")
            and str(PurePosixPath(raw)) == raw and ".." not in PurePosixPath(raw).parts
            and not any(ord(c) < 32 or ord(c) == 127 for c in raw))


def switch_argv(step: Stage, sealed_layers: tuple[str, ...], declared_images: Trio,
                retained_console: Service) -> tuple[str, ...]:
    """Use only the bound resolved layer stack, never a shell or user argv."""
    require(step.name in ("switch-core-console-worker", "switch-core-worker")
            and step.argv == () and step.backup is None, "UPGRADE_SWITCH_STAGE")
    require(step.images is not None and step.images.valid() and step.images == declared_images
            and declared_images.core == declared_images.worker, "UPGRADE_SWITCH_IMAGES")
    require(type(sealed_layers) is tuple and len(sealed_layers) >= 2
            and all(_layer_path(path) for path in sealed_layers)
            and len(set(sealed_layers)) == len(sealed_layers), "UPGRADE_SWITCH_LAYERS")
    if step.name == "switch-core-worker":
        require(retained_console.role == "console" and retained_console.running
                and retained_console.image == declared_images.console,
                "UPGRADE_FALLBACK_CONSOLE")
        roles = ("core", "worker")
    else:
        roles = ROLES
    flags = tuple(arg for path in sealed_layers for arg in ("-f", path))
    return ("compose", "--project-name", PROJECT, "--env-file", "/dev/null", *flags,
            "up", "--detach", "--no-deps", "--no-build", "--pull", "never",
            "--wait", "--wait-timeout", "90", *roles)


def migrator_args(step: Stage, forward: Trio, entrypoint: tuple[str, ...]) -> tuple[str, ...]:
    """Arguments after the pinned image's existing `authova` entrypoint."""
    require(step.name == "guarded-migrate" and step.argv == GUARDED_MIGRATION
            and entrypoint == ("authova",)
            and step.images == forward and forward.valid() and forward.core == forward.worker
            and step.backup is None, "UPGRADE_MIGRATOR")
    return GUARDED_MIGRATION[1:]
