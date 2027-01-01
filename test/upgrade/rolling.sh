#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
# shellcheck source=SCRIPTDIR/../e2e/lib.sh
. "$root/test/e2e/lib.sh"
# shellcheck source=SCRIPTDIR/lib.sh
. "$here/lib.sh"

db="${DB:-postgres}"
e2e_setup_path "$root"
new_bin="${PKG_E2E_BIN:-$root/bin/packhouse}"
[ -x "$new_bin" ] || e2e_fail "$new_bin not found; run make build first"
new_bin="$(cd "$(dirname "$new_bin")" && pwd)/$(basename "$new_bin")"
settle="${ROLLING_SETTLE:-8}"

step() { echo "== $(date -u +%H:%M:%S) $*"; }

old_ref="$(pick_old_ref "$root")"
old_commit="$(git -C "$root" rev-parse --short "$old_ref^{commit}")"
stamp="$(date +%s)$$"
name="pkg_rolling_$stamp"
prefix="roll$stamp-"
ports=("$(e2e_free_port)" "$(e2e_free_port)")
urls=("http://localhost:${ports[0]}" "http://localhost:${ports[1]}")
pids=("" "")
work="$(mktemp -d)"
ctl="$work/ctl"
mkdir -p "$ctl"
old_tree="$work/old"
logs="${E2E_LOG_DIR:-$root/.cache/e2e}"
mkdir -p "$logs"
log_of() { printf '%s/rolling-%s-replica%s.log' "$logs" "$db" "$1"; }
: >"$(log_of 1)"
: >"$(log_of 2)"
traffic_pid=""

stop_replica() {
  local i="$1"
  if [ -n "${pids[$i]}" ] && kill -0 "${pids[$i]}" 2>/dev/null; then
    kill -TERM "${pids[$i]}"
    wait "${pids[$i]}" 2>/dev/null || true
  fi
  pids[i]=""
}

start_replica() {
  local i="$1" bin="$2"
  e2e_start "$bin" "$work/replica$i.yaml" "$(log_of $((i + 1)))" "${urls[$i]}"
  pids[i]="$E2E_SERVER_PID"
  E2E_SERVER_PID=""
}

cleanup() {
  touch "$ctl/stop"
  [ -z "$traffic_pid" ] || wait "$traffic_pid" 2>/dev/null || true
  stop_replica 0
  stop_replica 1
  git -C "$root" worktree remove --force "$old_tree" >/dev/null 2>&1 || true
  [ "${E2E_KEEP:-0}" = 1 ] || e2e_drop_database "$db" "$name"
  rm -rf "$work"
}
trap cleanup EXIT

write_replica_config() {
  local i="$1"
  local file="$work/replica$i.yaml"
  e2e_write_config "$file" "$db" "$name" "${ports[$i]}" "$prefix"
  sed -i 's/^  drain_delay: 0s$/  drain_delay: 3s/' "$file"
  grep -q 'drain_delay: 3s' "$file" || e2e_fail "could not set http.drain_delay in $file"
}

version_of() {
  curl -fsS "$1/api/v1/system/info" | python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])'
}

drains() {
  grep -q 'drain_delay' <<<"$("$1" config-reference 2>/dev/null)"
}

restart_replica() {
  local i="$1" from="$2" to="$3"
  if drains "$from"; then
    step "replica $((i + 1)): SIGTERM; it fails /readyz, drains and stops"
    stop_replica "$i"
  else
    step "replica $((i + 1)): this release cannot drain; take it out of rotation, then SIGTERM"
    touch "$ctl/out-$i"
    sleep 3
    stop_replica "$i"
  fi
  step "replica $((i + 1)): start the new release"
  start_replica "$i" "$to"
  rm -f "$ctl/out-$i"
  echo "replica $((i + 1)) now runs $(version_of "${urls[$i]}")"
}

step "building the old release $old_ref ($old_commit)"
build_old_release "$root" "$old_commit" "$old_tree" "$work/packhouse-old"
old_bin="$work/packhouse-old"

step "old release: migrate, bootstrap and start two replicas on $db"
e2e_create_database "$db" "$name"
write_replica_config 0
write_replica_config 1
e2e_prepare "$old_bin" "$work/replica0.yaml" >>"$(log_of 1)" 2>&1 || { tail -n 50 "$(log_of 1)" >&2; e2e_fail "old migrate or bootstrap failed"; }
start_replica 0 "$old_bin"
start_replica 1 "$old_bin"
token="$(e2e_admin_token "${urls[0]}" "$work")"
[ -n "$token" ] || e2e_fail "no token"
echo "replicas run $(version_of "${urls[0]}") and $(version_of "${urls[1]}")"

probe="/repository/maven-releases/com/company/rolling/probe/1.0/probe-1.0.jar"
head -c 262144 /dev/urandom >"$work/probe.jar"
curl -fsS -o /dev/null -H "Authorization: Bearer $token" -T "$work/probe.jar" "${urls[1]}$probe"
probe_sha256="$(sha256sum "$work/probe.jar" | awk '{ print $1 }')"

step "traffic: downloads and publishes round robin over the ready replicas"
python3 "$here/traffic.py" "${urls[0]},${urls[1]}" "$token" "$probe" "$probe_sha256" "$ctl" "$work/traffic.json" &
traffic_pid=$!
sleep "$settle"

step "new release: migrate while both old replicas serve"
"$new_bin" --config "$work/replica0.yaml" migrate | tee -a "$(log_of 1)"
sleep "$settle"

restart_replica 0 "$old_bin" "$new_bin"
step "mixed versions: replica 1 new, replica 2 old"
sleep "$settle"
restart_replica 1 "$old_bin" "$new_bin"
sleep "$settle"
step "new release: restart replica 1 again to drain through /readyz under traffic"
restart_replica 0 "$new_bin" "$new_bin"
sleep "$settle"

touch "$ctl/stop"
wait "$traffic_pid" || e2e_fail "the traffic driver failed"
traffic_pid=""
cat "$work/traffic.json"
python3 - "$work/traffic.json" <<'PY'
import json, sys
s = json.load(open(sys.argv[1]))
problems = []
if s["failures"]:
    problems.append("%d requests failed, first: %s" % (len(s["failures"]), s["failures"][:5]))
if s["downloads"] < 50 or s["publishes"] < 10:
    problems.append("too little traffic: %d downloads, %d publishes" % (s["downloads"], s["publishes"]))
if s["unready_periods"] < 2:
    problems.append("the replicas never reported draining through /readyz")
if min(s["served_by"].values()) == 0:
    problems.append("a replica served no requests: %s" % s["served_by"])
if problems:
    print("\n".join(problems), file=sys.stderr)
    sys.exit(1)
PY
echo "== rolling upgrade from $old_ref ($old_commit) to $(git -C "$root" rev-parse --short HEAD) on $db passed with zero failed requests"
