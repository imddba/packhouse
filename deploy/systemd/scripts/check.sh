#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=SCRIPTDIR/lib.sh
. "$here/lib.sh"

usage() {
  cat <<EOF
usage: $0

Check this host after a deployment: service state, /readyz (database and every
bucket), and that the running version is the installed one. Exits non-zero on
any failure. PKG_CHECK_URL overrides the local address read from $PKG_CONFIG.
EOF
}

case "${1:-}" in
  -h | --help) usage; exit 0 ;;
  '') ;;
  *) usage >&2; exit 2 ;;
esac

require_commands systemctl curl readlink
failures=0
ok() { printf '  ok    %s\n' "$*"; }
bad() {
  printf '  FAIL  %s\n' "$*"
  failures=$((failures + 1))
}

url="$(local_url)"
echo "packhouse check against $url"

state="$(systemctl show -p ActiveState --value "$PKG_SERVICE" 2>/dev/null || true)"
if [ "$state" = active ]; then
  ok "service $PKG_SERVICE is active (pid $(systemctl show -p MainPID --value "$PKG_SERVICE"))"
else
  bad "service $PKG_SERVICE is ${state:-unknown}; see journalctl -u $PKG_SERVICE"
fi
if systemctl is-enabled --quiet "$PKG_SERVICE" 2>/dev/null; then
  ok "service $PKG_SERVICE starts at boot"
else
  bad "service $PKG_SERVICE is not enabled; run systemctl enable $PKG_SERVICE"
fi

ready="$(curl -sS --max-time 10 -w '\n%{http_code}' "$url/readyz" 2>&1 || true)"
code="${ready##*$'\n'}"
body="${ready%$'\n'*}"
if [ "$code" = 200 ]; then
  ok "/readyz returned 200"
else
  bad "/readyz returned ${code:-no response}: $body"
fi
if grep -q '"database":"ok"' <<<"$body"; then
  ok "database is reachable"
else
  bad "database: $(printf '%s' "$body" | sed -n 's/.*"database":"\([^"]*\)".*/\1/p')"
fi
buckets="$(printf '%s' "$body" | sed -n 's/.*"buckets":{\([^}]*\)}.*/\1/p' | grep -o '"[^"]*":"[^"]*"' || true)"
if [ -z "$buckets" ]; then
  bad "no buckets reported; create repositories with bootstrap --default-repositories or in the portal"
else
  while IFS= read -r entry; do
    name="$(printf '%s' "$entry" | sed 's/^"\([^"]*\)":.*/\1/')"
    status="$(printf '%s' "$entry" | sed 's/^"[^"]*":"\(.*\)"$/\1/')"
    if [ "$status" = ok ]; then
      ok "bucket $name is reachable"
    else
      bad "bucket $name: $status"
    fi
  done <<<"$buckets"
fi

installed=""
current="$(release_dir_of current)"
if [ -n "$current" ] && [ -x "$current/bin/packhouse" ]; then
  installed="$(binary_version "$current/bin/packhouse")"
fi
running="$(curl -fsS --max-time 10 "$url/api/v1/system/info" 2>/dev/null | sed -n 's/.*"version":"\([^"]*\)".*/\1/p' || true)"
if [ -z "$running" ]; then
  bad "cannot read the running version from /api/v1/system/info"
elif [ -n "$installed" ] && [ "$running" != "$installed" ]; then
  bad "running version $running differs from installed $installed; restart $PKG_SERVICE"
else
  ok "running version $running"
fi

if [ "$failures" -gt 0 ]; then
  echo "$failures check(s) failed"
  exit 1
fi
echo "all checks passed"
