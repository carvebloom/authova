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
