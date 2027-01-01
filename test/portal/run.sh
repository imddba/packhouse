#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
# shellcheck source=SCRIPTDIR/../e2e/lib.sh
. "$root/test/e2e/lib.sh"

db="${DB:-postgres}"
e2e_setup_path "$root"
bin="${PKG_E2E_BIN:-$root/bin/packhouse}"
[ -x "$bin" ] || e2e_fail "$bin not found; run make build first"
bin="$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")"

stamp="$(date +%s)$$"
name="pkg_portal_$stamp"
prefix="portal$stamp-"
port="$(e2e_free_port)"
url="http://localhost:$port"
work="$(mktemp -d)"
logs="${E2E_LOG_DIR:-$root/.cache/e2e}"
mkdir -p "$logs"
log="$logs/portal-$db.log"
: >"$log"

cleanup() {
  e2e_stop
  [ "${E2E_KEEP:-0}" = 1 ] || e2e_drop_database "$db" "$name"
  rm -rf "$work" "$root/web/playwright/.auth"
}
trap cleanup EXIT

echo "== packhouse $("$bin" --version | awk '{ print $3, $4 }') on $db at $url (log: $log)"
e2e_create_database "$db" "$name"
e2e_write_config "$work/packhouse.yaml" "$db" "$name" "$port" "$prefix"
e2e_prepare "$bin" "$work/packhouse.yaml" >>"$log" 2>&1 || { tail -n 50 "$log" >&2; e2e_fail "migrate or bootstrap failed"; }
e2e_start "$bin" "$work/packhouse.yaml" "$log" "$url"

status=0
PKG_E2E_URL="$url" PKG_E2E_ADMIN_PASSWORD="$E2E_ADMIN_PASSWORD" pnpm --dir "$root/web" exec playwright test "$@" || status=$?
if [ "$status" -ne 0 ]; then
  echo "== portal end-to-end tests failed; report in web/playwright-report, last server log lines:" >&2
  tail -n 40 "$log" >&2
  exit "$status"
fi
echo "== portal end-to-end tests passed on $db"
