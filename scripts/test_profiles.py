#!/usr/bin/env python3
"""Authova's test selection/result gate; Go --list performs source discovery only.

Owns no databases, listeners, containers or migrations. Raw Go output stays private.
The existing fixture runners remain responsible for provisioning and cleanup.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
MODULE = "github.com/carvebloom/authova/"
UNIT = frozenset({
    "internal/application", "internal/config", "internal/diagnostic", "internal/domain",
    "internal/endpoint", "internal/federation", "internal/migrations", "internal/protojsoncompat",
    "internal/resource", "internal/schemaplan", "internal/securityevents",
    "console/internal/diagnostic", "sdk/login",
})
DATABASE = frozenset({"internal/integration", "internal/storage/sqlstore"})
# These cases need an explicitly owned Valkey fixture, not the component profile.
EXTERNAL = {
    "console/cmd/authova-console": {
        "TestConsoleSessionAcrossReplicas", "TestSessionDependencyAndCSRF", "TestPublicRefreshIsSerializedAndNeverReplayed",
        "TestRefreshCannotResurrectLogout", "TestConsoleValkeyTLSOutageRecovery",
        "TestBFFAdmissionDuringBlockedCore", "TestMeErrorsUseSameSafeProjectionAndHeaderCorrelation",
        "TestRejectedWriteCannotRehydrateOnPageReload", "TestDelayedRejectionPreservesNewCredentialGeneration",
    },
    "console/internal/valkeyconfig": {"TestValkeyTLSACL"},
    "internal/valkeyconfig": {"TestValkeyTLSACL"},
    "internal/transport": {"TestValkeyTLSOutageRecovery", "TestSharedAppRateBudgetAcrossReplicas"},
}
# Separate capacity/backup/restore/browser campaigns; never represented as DB PASS.
CAMPAIGNS = frozenset({
    "TestAgentCapacityHTTP", "TestAgentCapacityResume", "TestAgentCapacityFixture",
    "TestAgentRecoveredAuthority", "TestAgentRevokeAfterBackup", "TestAgentRestoredQuarantineCLI",
    "TestAgentDelegationSoak", "TestProtocolSoak", "TestCapacityRestore", "TestRestoredEncryptedFacts",
    "TestOTPBrowserFixture", "TestIdentityRecoverySnapshotFixture",
    "TestIdentityRecoverySnapshotMutation", "TestIdentityRecoverySnapshotRestored",
})
CONTRACT_CASES = frozenset({"TestPinnedContractCombination", "TestPinnedContractCombinationQueryCLIAndMCP",
                            "TestPinnedContractCombinationAgentResourceSDK"})
INTEGRATION_CASES = frozenset({
    "TestDatabases", "TestProductionTLS", "TestReadOnlyAgentQueries", "TestEntBoundTransactions",
    "TestAgentConcurrentRefreshReplay", "TestAgentRecoveryQuarantine", "TestCredentialWriteConcurrency",
    "TestIdentityRecoveryLifecycle", "TestOrganizationDirectoryAndOIDCLifecycle", "TestSharedRealmIsolation",
    "TestTeamInvitationAndSDK", "TestOperatorMFARecovery", "TestAccountOperations",
})
PASSWORD_STORAGE_CASES = frozenset({"TestPlatformPasswordStorage", "TestPlatformPasswordReproofStorage"})
PYTHON_UNIT_FILES = ("test_login_trends.py", "test_local_test.py", "test_test_profiles.py")
SAFE_PREFIX = "AUTHOVA_TEST_PROFILE_SAFE_V1 "
SAFE_FAILURES = {
    None: "NONE",
    "invalid Go JSON evidence": "INVALID_GO_JSON",
    "invalid Go event shape": "INVALID_EVENT_SHAPE",
    "unexpected Skip in required profile; inspect private Go evidence": "UNEXPECTED_SKIP",
    "native Go failure; inspect private Go evidence": "NATIVE_OR_TEST_FAILURE",
    "required Go package did not complete": "PACKAGE_INCOMPLETE",
    "required Go test did not pass; empty/mismatched selection is not success": "REQUIRED_TEST_INCOMPLETE",
}


class SafeObservation:
    """Observe the verifier's existing owned, closed Go-JSON inputs; no new IO.

    Names are exact source-registered top-level tests, never subtest prefixes.
    Observation limits affect only this optional projection, not the Go gate.
    """
    def __init__(self, selected):
        self.registered = {(MODULE + p, n) for p, names in selected.items() for n in names
                           if re.fullmatch(r"Test[A-Za-z0-9_]+", n) and len(n) <= 128}
        self.packages = {MODULE + p for p in selected}
        self.states = {k: set() for k in ("run", "pass", "fail", "skip")}
        self.package_passed, self.fail_events, self.events = set(), 0, 0
        self.usable, self.complete = len(self.registered) <= 1024, False

    def observe(self, event):
        self.events += 1
        if not self.usable or self.events > 100000:
            self.usable = False
            return
        if type(event) is not dict:
            self.usable = False
            return
        action, package, name = event.get("Action"), event.get("Package"), event.get("Test")
        if type(action) is not str or (package is not None and type(package) is not str) or (name is not None and type(name) is not str):
            self.usable = False
            return
        if action == "fail":
            self.fail_events += 1
        if package in self.packages and not name and action == "pass":
            self.package_passed.add(package)
        if (package, name) in self.registered and action in self.states:
            self.states[action].add((package, name))

    def summary(self, profile, dialect, native_exits, failure):
        counts = {"registered_top_level": len(self.registered), "package_passed": len(self.package_passed),
                  "fail_events": self.fail_events}
        tests = {}
        for action, label in (("run", "started"), ("pass", "passed"), ("fail", "failed"), ("skip", "skipped")):
            counts[label + "_top_level"] = len(self.states[action])
            tests[label] = sorted({n for _, n in self.states[action]})
        return {"schema": "authova-test-profile-summary/v1", "profile": profile,
                "dialect": dialect if profile in {"database", "contract"} else None,
                "native_exits": native_exits, "verification": "FAIL" if failure else "PASS",
                "verification_failure": SAFE_FAILURES.get(failure, "UNKNOWN"),
                "evidence_state": ("COMPLETE" if self.complete else "PARTIAL") if self.usable else "UNAVAILABLE",
                "counts": counts if self.usable else None, "tests": tests if self.usable else None}


def valid_safe_summary(value, selected, profile, dialect):
    """Closed consumer shape. No raw evidence locator or caller-supplied names."""
    keys = {"schema", "profile", "dialect", "native_exits", "verification", "verification_failure", "evidence_state", "counts", "tests"}
    if type(value) is not dict or set(value) != keys or value["schema"] != "authova-test-profile-summary/v1":
        return False
    if value["profile"] != profile or value["dialect"] != (dialect if profile in {"database", "contract"} else None):
        return False
    exits = value["native_exits"]
    if type(exits) is not list or not 1 <= len(exits) <= (2 if profile == "database" else 1) or any(type(n) is not int or not -255 <= n <= 255 for n in exits):
        return False
    if value["verification"] not in ("PASS", "FAIL") or value["verification_failure"] not in (*SAFE_FAILURES.values(), "UNKNOWN"):
        return False
    if (value["verification"] == "PASS") != (value["verification_failure"] == "NONE"):
        return False
    if value["verification"] == "PASS" and any(exits):
        return False
    if value["evidence_state"] == "UNAVAILABLE":
        return value["counts"] is None and value["tests"] is None
    if value["evidence_state"] not in ("COMPLETE", "PARTIAL") or (value["verification"] == "PASS" and value["evidence_state"] != "COMPLETE"):
        return False
    registered = {(p, n) for p, names in selected.items() for n in names if re.fullmatch(r"Test[A-Za-z0-9_]+", n) and len(n) <= 128}
    names = {n for _, n in registered}
    counts, tests = value["counts"], value["tests"]
    count_keys = {"registered_top_level", "package_passed", "fail_events", "started_top_level", "passed_top_level", "failed_top_level", "skipped_top_level"}
    if type(counts) is not dict or set(counts) != count_keys or any(type(n) is not int or not 0 <= n <= 100000 for n in counts.values()):
        return False
    if counts["registered_top_level"] != len(registered) or counts["package_passed"] > len(selected):
        return False
    if type(tests) is not dict or set(tests) != {"started", "passed", "failed", "skipped"}:
        return False
    for label, values in tests.items():
        if type(values) is not list or len(values) > 1024 or any(type(n) is not str or n not in names for n in values):
            return False
        if values != sorted(set(values)) or not len(values) <= counts[label + "_top_level"] <= len(registered):
            return False
    return True


def source_tests(root=ROOT, contract=False):
    """Lexical inventory, NOT Go compiler/build-tag or runtime verification."""
    result = {}
    for base in ("cmd", "internal", "console", "contracts", "sdk"):
        for directory, dirs, files in os.walk(root / base):
            dirs[:] = sorted(d for d in dirs if not d.startswith(".") and d not in {"node_modules", "vendor", "dist"})
            for name in sorted(files):
                if not name.endswith("_test.go"):
                    continue
                path = Path(directory) / name
                text = path.read_text()
                if "//go:build contractcombo" in text and not contract:
                    continue
                package = path.parent.relative_to(root).as_posix()
                names = set(re.findall(r"^func (Test\w+)\(\w+ \*testing\.T\)", text, re.M))
                if names:
                    result.setdefault(package, set()).update(names)
    return result


def selection(profile, inventory):
    if profile == "contract":
        names = {n for n in inventory.get("internal/integration", ()) if n.startswith("TestPinnedContractCombination")}
        if not CONTRACT_CASES <= names:
            raise ValueError("required contract-combination cases missing")
        return {"internal/integration": names}, []
    if not UNIT <= inventory.keys() or not DATABASE <= inventory.keys():
        raise ValueError("registered Go package missing; review TESTING.md and profile")
    packages = sorted(UNIT if profile == "unit" else
                      DATABASE | {"internal/delivery", "internal/runtimehttp"} if profile == "database" else
                      inventory.keys() - UNIT - DATABASE)
    excluded = CAMPAIGNS if profile == "database" else set().union(*EXTERNAL.values()) if profile == "component" else set()
    selected = {p: inventory[p] - excluded for p in packages}
    if not selected or any(not names for names in selected.values()):
        raise ValueError("required Go selection is empty")
    if profile == "component" and any(not names <= inventory.get(p, set()) for p, names in EXTERNAL.items()):
        raise ValueError("external-case registration drift; review profile instead of silently dropping it")
    if profile == "database" and not CAMPAIGNS <= inventory["internal/integration"]:
        raise ValueError("campaign registration drift; review separate acceptance entry")
    if profile == "database" and not INTEGRATION_CASES <= selected["internal/integration"]:
        raise ValueError("critical database-case registration drift")
    if profile == "database" and not PASSWORD_STORAGE_CASES <= selected["internal/integration"]:
        raise ValueError("required password storage-case registration drift")
    return selected, sorted(excluded)


def preflight(dialect, env, contract=False):
    if dialect != "mysql" or env.get("AUTHOVA_TEST_POSTGRES_DSN") or env.get("AUTHOVA_TEST_MIGRATOR_POSTGRES_DSN"):
        raise ValueError("only isolated MySQL fixtures are supported")
    required = ["AUTHOVA_TEST_MYSQL_DSN"]
    if not contract:
        required.extend(["AUTHOVA_TEST_VALKEY_ADDRESS", "AUTHOVA_MASTER_KEY_FILE", "AUTHOVA_TEST_MIGRATOR_MYSQL_DSN"])
    if any(not env.get(key) for key in required):
        raise ValueError("selected profile lacks required fixture configuration; no Skip fallback")
    if not contract and not re.fullmatch(r"authova_quality_[a-f0-9]{12}", env.get("AUTHOVA_TEST_DISPOSABLE_DATABASE", "")):
        raise ValueError("database profile requires the owning runner's random disposable-database marker")


def check_events(events, selected, profile, dialect, native_exit):
    if dialect != "mysql":
        raise ValueError("MySQL is required")
    packages, passed = set(), set()
    failures = 0
    for event in events:
        package = event.get("Package", "").removeprefix(MODULE)
        action, name = event.get("Action"), event.get("Test")
        if action == "fail":
            failures += 1
        if package not in selected:
            continue
        if name and action == "skip":
            raise ValueError("unexpected Skip in required profile; inspect private Go evidence")
        elif name and action == "pass":
            passed.add((package, name))
        elif not name and action == "pass":
            packages.add(package)
    if native_exit != 0 or failures:
        raise ValueError("native Go failure; inspect private Go evidence")
    if packages != set(selected):
        raise ValueError("required Go package did not complete")
    required = {(p, n) for p, names in selected.items() for n in names}
    if profile == "database":
        required.update(("internal/integration", f"{name}/mysql") for name in INTEGRATION_CASES)
        for name in ("TestEntPhysicalMapping", "TestDeliveryFailurePersistsAcrossReopen",
                     "TestOutboxAppFairness", "TestOutboxWorkerAppIsolation", "TestMaintenanceGates",
                     "TestAtlasProposedUpgrade", "TestKeyRotationRehearsal", "TestAtlasPlanningCLI"):
            required.add(("internal/storage/sqlstore", f"{name}/mysql"))
    if profile == "contract":
        required.update(("internal/integration", f"{name}/mysql") for name in selected["internal/integration"])
    if not required or not required <= passed:
        raise ValueError("required Go test did not pass; empty/mismatched selection is not success")
    return {"packages": len(packages), "passed_events": len(passed), "allowed_skip_events": 0}


COVER_PACKAGES = ("domain", "application", "protocol", "transport", "storage/sqlstore")


def coverage_summary(paths):
    # Both serial groups exercise common blocks. Count a statement only once.
    blocks = {}
    for path in paths:
        with path.open() as stream:
            if stream.readline().strip() != "mode: atomic":
                raise ValueError("unexpected integration coverage format")
            for row in stream:
                location, weight, hits = row.split()
                key = location.removeprefix(MODULE + "internal/").rsplit("/", 1)[0]
                if key not in COVER_PACKAGES:
                    raise ValueError("unexpected coverage package")
                value = int(weight)
                if location in blocks and blocks[location][1] != value:
                    raise ValueError("coverage block mismatch")
                blocks[location] = key, value, int(hits) > 0 or blocks.get(location, (None, None, False))[2]
    result = {}
    for package in COVER_PACKAGES:
        rows = [(n, hit) for key, n, hit in blocks.values() if key == package]
        total = sum(n for n, _ in rows)
        covered = sum(n for n, hit in rows if hit)
        if not total or not covered:
            raise ValueError("empty integration coverage")
        result[package] = {"covered": covered, "statements": total}
    return result


def run(profile, dialect, race, coverage=False):
    ci_resources = os.environ.get("AUTHOVA_CI_RESOURCE_PROFILE")
    if ci_resources not in (None, "serial768"):
        raise ValueError("unsupported CI resource profile; no custom Go flags or selection")
    selected, excluded = selection(profile, source_tests(contract=profile == "contract"))
    env = os.environ.copy()
    if profile in {"database", "contract"}:
        preflight(dialect, env, contract=profile == "contract")
        env["AUTHOVA_TEST_DATABASE_DIALECT"] = dialect
    else:
        # Optional integration tests must not attach to a caller's Authova instance.
        env = {k: v for k, v in env.items() if not k.startswith(("AUTHOVA_", "COMPOSE_"))}
    # Top-level Go never downloads dependencies. Existing CLI test helpers also
    # invoke migration/go.sh; its cache/network fallback is documented separately.
    parallel = 1 if ci_resources == "serial768" else 2
    env.update(GOMAXPROCS=str(parallel), GOTOOLCHAIN="local", GOPROXY="off", GOWORK="off")
    if ci_resources == "serial768":
        env.update(GOFLAGS="-p=1", GOMEMLIMIT="256MiB",
                   AUTHOVA_CI_RESOURCE_PROFILE="serial768")
    command = ["go", "test", "-json", "-count=1", f"-p={parallel}", f"-parallel={parallel}", "-timeout=10m"]
    if coverage:
        if profile != "database":
            raise ValueError("integration coverage requires database profile")
        command.extend(["-covermode=atomic", "-coverpkg=" + ",".join("./internal/" + p for p in COVER_PACKAGES)])
    if profile == "contract":
        command.extend(("-tags=contractcombo", "-run=^TestPinnedContractCombination"))
    if race:
        command.append("-race")
    if excluded:
        command.extend(("-skip", "^(" + "|".join(excluded) + ")$"))
    command.extend("./" + package for package in selected)
    parent = ROOT / ".migration" / "testing"
    parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    evidence = Path(tempfile.mkdtemp(prefix=profile + "-", dir=parent))
    # mkdtemp creates 0700; exclusive, explicitly 0600 raw outputs never become artifacts.
    def private_file(name):
        fd = os.open(evidence / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        return os.fdopen(fd, "w")
    # Preserve CI's ordering: integration mutations finish before storage/DDL
    # cases use the same owned schema. Compiler parallelism is not DB isolation.
    base_command = command[:-len(selected)]
    groups = [["internal/integration"], [p for p in selected if p != "internal/integration"]] if profile == "database" else [list(selected)]
    native_exit, outputs, native_exits = 0, [], []
    for index, group in enumerate(groups):
        filename = f"go-{index}.jsonl"
        outputs.append(evidence / filename)
        with private_file(filename) as output, private_file(f"stderr-{index}.log") as stderr:
            flags = ["-coverprofile=" + str(evidence / f"coverage-{index}.out")] if coverage else []
            result = subprocess.run(base_command + flags + ["./" + p for p in group], cwd=ROOT, env=env, stdout=output, stderr=stderr)
        native_exits.append(result.returncode)
        if result.returncode:
            native_exit = result.returncode
            break
    summary, failure = {}, None
    observed = SafeObservation(selected)
    try:
        def events():
            for path in outputs:
                with path.open() as stream:
                    for line in stream:
                        event = json.loads(line)
                        observed.observe(event)
                        yield event
            observed.complete = True
        summary = check_events(events(), selected, profile, dialect, native_exit)
        if coverage:
            summary["coverage"] = coverage_summary([evidence / f"coverage-{i}.out" for i in range(len(groups))])
    except json.JSONDecodeError:
        failure = "invalid Go JSON evidence"
    except (TypeError, AttributeError):
        failure = "invalid Go event shape"
    except ValueError as error:
        # check_events raises only fixed local messages, never Output/error text.
        failure = str(error)
    record = {"profile": profile, "dialect": dialect if profile in {"database", "contract"} else None,
              "native_exits": native_exits, "verification": "FAIL" if failure else "PASS",
              "failure": failure, **summary}
    with private_file("result.json") as output:
        json.dump(record, output)
    print(json.dumps({**record, "evidence": str(evidence.relative_to(ROOT))}))
    safe = observed.summary(profile, dialect, native_exits, failure)
    if valid_safe_summary(safe, selected, profile, dialect):
        frame = json.dumps(safe, sort_keys=True, separators=(",", ":"), allow_nan=False)
        if len(frame.encode("utf-8")) <= 65536:
            print(SAFE_PREFIX + frame)
    if failure:
        raise ValueError("Go gate failed; private evidence: " + str(evidence.relative_to(ROOT))) from None


def check_python_result(result):
    if not result.wasSuccessful() or not result.testsRun or result.skipped or result.expectedFailures:
        raise ValueError("required Python suite failed, was empty or skipped; inspect test output")


def run_python(unit_only=False):
    directory = ROOT / "scripts/tests"
    if unit_only:
        if any(not (directory / name).is_file() for name in PYTHON_UNIT_FILES):
            raise ValueError("registered Python unit file missing")
        suite = unittest.TestSuite(unittest.defaultTestLoader.discover(str(directory), pattern=name)
                                   for name in PYTHON_UNIT_FILES)
    else:
        suite = unittest.defaultTestLoader.discover(str(directory), pattern="test_*.py")
    check_python_result(unittest.TextTestRunner(verbosity=2).run(suite))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("profile", choices=("unit", "component", "database", "contract", "python", "python-unit"))
    parser.add_argument("--list", action="store_true", help="lexical source inventory only; does not run Go or read configuration")
    parser.add_argument("--dialect", choices=("mysql",), default="mysql")
    parser.add_argument("--coverage", action="store_true")
    parser.add_argument("--race", action="store_true")
    args = parser.parse_args()
    try:
        if args.profile in {"python", "python-unit"}:
            if args.list:
                raise ValueError("--list is Go source inventory only; use Python AST for static discovery")
            run_python(unit_only=args.profile == "python-unit")
        elif args.list:
            selected, excluded = selection(args.profile, source_tests(contract=args.profile == "contract"))
            print(json.dumps({"profile": args.profile, "source_tests": {p: sorted(n) for p, n in selected.items()},
                              "excluded_cases": excluded, "runtime_verified": False}, indent=2))
        else:
            run(args.profile, args.dialect, args.race, args.coverage)
    except ValueError as error:
        parser.exit(1, str(error) + "\n")


if __name__ == "__main__":
    main()
