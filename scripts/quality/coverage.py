"""Measure selected business branches using actual Go statement coverage."""
from pathlib import Path
import subprocess
import tempfile

MINIMUM = {
    "domain/identity_policy.go": {"ActiveFor": 100, "ChangeBan": 100, "AllowsToken": 100},
    "domain/manager_role.go": {"Valid": 100, "CanWrite": 100},
    "domain/work.go": {"ValidFor": 100, "Transition": 100},
    "application/app_management.go": {"authorize": 100},
    "application/report_batch.go": {"validateBatch": 100},
    "application/account_policy.go": {"permits": 100, "needsReview": 100, "lookupAction": 100},
    "application/governance.go": {"OperationAccess": 80, "validShape": 100},
    "application/platform_apps.go": {"apply": 100, "changeApp": 100},
    "application/jobs.go": {"matchesRecord": 100, "validPayload": 100, "accessibleBy": 100},
    "application/report_worker.go": {"accumulate": 100, "runBatch": 80},
}


def main():
    with tempfile.TemporaryDirectory(prefix="authova-cover-") as folder:
        profile = Path(folder) / "profile"
        subprocess.run(["go", "test", "-coverprofile=" + str(profile),
                        "./internal/domain", "./internal/application"], check=True)
        result = subprocess.check_output(["go", "tool", "cover", "-func=" + str(profile)], text=True)
    observed = {}
    for line in result.splitlines():
        path, name, percent = line.split()
        source = path.split(":")[0].removeprefix("github.com/carvebloom/authova/internal/")
        if name in MINIMUM.get(source, {}):
            observed[source, name] = float(percent.rstrip("%"))
    for file, targets in MINIMUM.items():
        for name, minimum in targets.items():
            actual = observed.get((file, name))
            if actual is None or actual < minimum:
                raise SystemExit(f"{file} {name} statement coverage {actual}, required {minimum}%")
            print(f"{file} {name} {actual}%")


if __name__ == "__main__":
    main()
