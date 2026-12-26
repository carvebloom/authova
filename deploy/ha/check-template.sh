#!/bin/sh
set -eu
cd "$(dirname "$0")"
tmp="$(mktemp -d)"
trap 'rm -f "$tmp/core.env" "$tmp/console.env"; rmdir "$tmp"' EXIT
touch "$tmp/core.env" "$tmp/console.env"
export ROUTER_IMAGE=example/router:test CORE_IMAGE=example/core:test CONSOLE_IMAGE=example/console:test
export CORE_ENV="$tmp/core.env" CONSOLE_ENV="$tmp/console.env" ROUTER_DIR="$tmp/routers" EPOCH_DIR="$tmp/state"
export CORE_DIR="$tmp/core" CONSOLE_DIR="$tmp/console" MYSQL_SAN=writer.db.internal VALKEY_SAN=cache.internal
if command -v docker-compose >/dev/null 2>&1; then set -- docker-compose; else set -- docker compose; fi
"$@" --env-file /dev/null -p authova-ha-check -f compose.yaml config --quiet
