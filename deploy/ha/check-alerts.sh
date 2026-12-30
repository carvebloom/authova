#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
: "${PROMTOOL_IMAGE:?set a local Prometheus image with /bin/promtool}"
promtool() {
    docker run --rm --network none --pull=never --entrypoint /bin/promtool \
        -v "$PWD:/rules:ro" -w /rules/observability "$PROMTOOL_IMAGE" "$@"
}
promtool check config ../ha/monitoring.yaml
promtool check rules authova-alerts.yaml
promtool test rules alerts.test.yaml
# Check the actual dashboard expressions against the same PromQL parser.
tmp=$(mktemp -d)
trap 'rm -f "$tmp/panels.yaml"; rmdir "$tmp"' EXIT
python3 - "$tmp/panels.yaml" <<'PY'
import json, sys
from pathlib import Path
panels = json.loads(Path("observability/grafana-dashboard.json").read_text())["panels"]
rules = []
seen = set()
for panel in panels:
    if panel["id"] in seen or not panel["targets"]:
        raise SystemExit("duplicate or empty dashboard panel")
    seen.add(panel["id"])
    for target in panel["targets"]:
        expr = target["expr"].replace("$deployment", "test").replace("$__rate_interval", "5m")
        rules.append({"record": "preview_panel_" + str(len(rules)), "expr": expr})
if not rules:
    raise SystemExit("empty dashboard")
Path(sys.argv[1]).write_text(json.dumps({"groups": [{"name": "dashboard", "rules": rules}]}))
PY
docker run --rm -i --network none --pull=never --entrypoint /bin/promtool \
    "$PROMTOOL_IMAGE" check rules < "$tmp/panels.yaml"
