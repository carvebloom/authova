"""Compare offline schema-contract output from trusted, pinned Core binaries."""
import argparse
import json
from pathlib import Path
import re
import sys


def unique(pairs):
    result = dict(pairs)
    if len(pairs) != len(result):
        raise ValueError("duplicate key")
    return result


def read_contract(path):
    with path.open("rb") as f:
        raw = f.read(1025)
    if len(raw) > 1024:
        raise ValueError("oversize")
    data = json.loads(raw.decode("utf-8"), object_pairs_hook=unique)
    if not isinstance(data, dict) or set(data) != {"schema_version", "mysql_catalog_sha256"}:
        raise ValueError("shape")
    version = data["schema_version"]
    digest = data["mysql_catalog_sha256"]
    if type(version) is not int or version < 1 or not isinstance(digest, str) or not re.fullmatch("[a-f0-9]{64}", digest):
        raise ValueError("fields")
    return version, digest


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for role in ("current", "candidate", "rollback"):
        parser.add_argument(role, type=Path)
    args = parser.parse_args()
    try:
        current, candidate, rollback = map(read_contract, (args.current, args.candidate, args.rollback))
    except (OSError, ValueError):
        print("INVALID_OR_MISSING_CONTRACT", file=sys.stderr)
        return 2
    if candidate != rollback:
        print("INCOMPATIBLE_ROLLBACK", file=sys.stderr)
        return 1
    if current != candidate:
        print("OFFLINE_UPGRADE_REQUIRED" if current[0] < candidate[0] else "SCHEMA_CONFLICT", file=sys.stderr)
        return 1
    print("SAME_SCHEMA_ONLY")
    return 0


if __name__ == "__main__":
    sys.exit(main())
