#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
# shellcheck source=SCRIPTDIR/lib.sh
. "$here/lib.sh"

db="${DB:-postgres}"
e2e_setup_path "$root"
bin="${PKG_E2E_BIN:-$root/bin/packhouse}"
[ -x "$bin" ] || e2e_fail "$bin not found; run make build first"
bin="$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")"

stamp="$(date +%s)$$"
name="pkg_e2e_$stamp"
prefix="e2e$stamp-"
port="$(e2e_free_port)"
url="http://localhost:$port"
work="$(mktemp -d)"
logs="${E2E_LOG_DIR:-$root/.cache/e2e}"
mkdir -p "$logs"
log="$logs/packhouse-$db.log"
: >"$log"

cleanup() {
  e2e_stop
  [ "${E2E_KEEP:-0}" = 1 ] || e2e_drop_database "$db" "$name"
  rm -rf "$work"
}
trap cleanup EXIT

echo "== packhouse $("$bin" --version | awk '{ print $3, $4 }') on $db at $url (log: $log)"
e2e_create_database "$db" "$name"
e2e_write_config "$work/packhouse.yaml" "$db" "$name" "$port" "$prefix"
e2e_prepare "$bin" "$work/packhouse.yaml" >>"$log" 2>&1 || { tail -n 50 "$log" >&2; e2e_fail "migrate or bootstrap failed"; }
e2e_start "$bin" "$work/packhouse.yaml" "$log" "$url"
token="$(e2e_admin_token "$url" "$work")"
[ -n "$token" ] || e2e_fail "no token"

failed=()
while IFS= read -r format; do
  [ -x "$root/test/e2e/formats/$format/run.sh" ] || e2e_fail "unknown format $format"
  echo "== $format"
  if ! PKG_E2E_URL="$url" PKG_E2E_TOKEN="$token" PKG_E2E_PACKHOUSE="$bin" "$root/test/e2e/formats/$format/run.sh"; then
    failed+=("$format")
  fi
done < <(e2e_formats "$root" "${FORMAT:-}")

if [ "${#failed[@]}" -gt 0 ]; then
  echo "== failed formats: ${failed[*]}; last server log lines:" >&2
  tail -n 40 "$log" >&2
  exit 1
fi
echo "== all e2e scenarios passed on $db"
