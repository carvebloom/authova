#!/bin/sh
# Opt-in only: never called by progress collection or ordinary source checks.
set -eu
umask 077
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
export AUTHOVA_LOCAL_TEST_STATE_DIR="$ROOT/.local-test/real-login-v1"
export CORE_PORT=43200 CONSOLE_PORT=43201 MAILPIT_PORT=43202
export AUTHOVA_BASE_URL=http://127.0.0.1:43200
export AUTHOVA_CONSOLE_URL=http://127.0.0.1:43201
export AUTHOVA_CONSOLE_CORE_URL=http://core:8080
export AUTHOVA_LOCAL_TEST_DATABASE_DRIVER=mysql AUTHOVA_MODE=development
export AUTHOVA_CORE_IMAGE=authova-login-core:local-v1
export AUTHOVA_CONSOLE_IMAGE=authova-login-console:local-v1
export GOMAXPROCS=2 GOFLAGS=-p=2
case "${1:-}" in
 init)
  mkdir -p "$AUTHOVA_LOCAL_TEST_STATE_DIR"
  "$ROOT/scripts/local-test.sh" init
  python3 - "$AUTHOVA_LOCAL_TEST_STATE_DIR/project-name" <<'PY'
import os,secrets,sys
p=sys.argv[1]
try:
 fd=os.open(p,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
except FileExistsError: pass
else:
 with os.fdopen(fd,'w') as f: f.write('authova-login-v1-'+secrets.token_hex(5)+'\n')
PY
 ;;
 prepare-rp)
  mkdir -p "$AUTHOVA_LOCAL_TEST_STATE_DIR/bin"
  cd "$ROOT"
  go build -p=2 -trimpath -o "$AUTHOVA_LOCAL_TEST_STATE_DIR/bin/demo-rp" ./cmd/demo-rp
 ;;
 build-core|build-console|up|down|status|restart|accept)
  test -f "$AUTHOVA_LOCAL_TEST_STATE_DIR/project-name" || { echo 'Run init first' >&2; exit 1; }
  COMPOSE_PROJECT_NAME=$(cat "$AUTHOVA_LOCAL_TEST_STATE_DIR/project-name")
  case "$COMPOSE_PROJECT_NAME" in authova-login-v1-*) ;; *) echo 'Unexpected project owner' >&2; exit 1 ;; esac
  export COMPOSE_PROJECT_NAME
  if [ "$1" = build-core ] || [ "$1" = build-console ] || [ "$1" = up ]; then
   # Root cleanenv capture owns each fixed build/up budget; never a nested manager.
   exec python3 - "$ROOT" "$1" <<'PYTHON'
import sys
sys.path.insert(0, sys.argv[1] + '/scripts')
import local_test as local
if sys.argv[2] == 'up':
    local.compose('config', '--quiet')
    local.compose('up', '-d', '--no-build', '--pull', 'never')
    local.wait_ready()
else:
    local.compose('build', '--pull=false', sys.argv[2].removeprefix('build-'))
PYTHON
  fi
  if [ "$1" = accept ]; then
   shift
   exec python3 "$ROOT/scripts/real_login_local.py" "$@"
  fi
  exec "$ROOT/scripts/local-test.sh" "$1"
 ;;
 *) echo 'Usage: real-login-local.sh init|prepare-rp|build-core|build-console|up|status|accept <original-CGT-args>|restart|down' >&2; exit 2 ;;
esac
