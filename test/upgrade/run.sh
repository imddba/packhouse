#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
# shellcheck source=SCRIPTDIR/../e2e/lib.sh
. "$root/test/e2e/lib.sh"

db="${DB:-postgres}"
e2e_setup_path "$root"
new_bin="${PKG_E2E_BIN:-$root/bin/packhouse}"
[ -x "$new_bin" ] || e2e_fail "$new_bin not found; run make build first"
new_bin="$(cd "$(dirname "$new_bin")" && pwd)/$(basename "$new_bin")"

step() { echo "== $*"; }

pick_old_ref() {
  local tag base
  if [ -n "${UPGRADE_FROM:-}" ]; then
    printf '%s' "$UPGRADE_FROM"
    return
  fi
  tag="$(git -C "$root" describe --tags --abbrev=0 --match 'v[0-9]*' HEAD^ 2>/dev/null || true)"
  if [ -n "$tag" ]; then
    printf '%s' "$tag"
    return
  fi
  base="$(git -C "$root" merge-base HEAD origin/main 2>/dev/null || true)"
  if [ -n "$base" ] && [ "$base" != "$(git -C "$root" rev-parse HEAD)" ]; then
    printf '%s' "$base"
    return
  fi
  git -C "$root" rev-parse "HEAD~${UPGRADE_DEPTH:-10}" 2>/dev/null || git -C "$root" rev-list --max-parents=0 HEAD | tail -n 1
}

old_ref="$(pick_old_ref)"
old_commit="$(git -C "$root" rev-parse --short "$old_ref^{commit}")"
stamp="$(date +%s)$$"
name="pkg_upgrade_$stamp"
prefix="up$stamp-"
port="$(e2e_free_port)"
url="http://localhost:$port"
work="$(mktemp -d)"
old_tree="$work/old"
logs="${E2E_LOG_DIR:-$root/.cache/e2e}"
mkdir -p "$logs"
log="$logs/upgrade-$db.log"
: >"$log"

cleanup() {
  e2e_stop
  git -C "$root" worktree remove --force "$old_tree" >/dev/null 2>&1 || true
  [ "${E2E_KEEP:-0}" = 1 ] || e2e_drop_database "$db" "$name"
  rm -rf "$work"
}
trap cleanup EXIT

step "building the old release $old_ref ($old_commit)"
git -C "$root" worktree add --detach "$old_tree" "$old_commit" >/dev/null 2>&1
(cd "$old_tree" && CGO_ENABLED=0 go build -trimpath -ldflags "-X example.com/packhouse/internal/buildinfo.Version=old-$old_commit" -o "$work/packhouse-old" ./cmd/packhouse)
old_bin="$work/packhouse-old"

formats=()
while IFS= read -r f; do
  [ -x "$old_tree/test/e2e/formats/$f/run.sh" ] && formats+=("$f")
done < <(e2e_formats "$root" "${FORMAT:-}")
[ "${#formats[@]}" -gt 0 ] || e2e_fail "the old release has none of the selected formats"
echo "formats present in both releases: ${formats[*]}"

failed_formats=()

run_scenarios() {
  local tree="$1" bin="$2" label="$3" f
  failed_formats=()
  for f in "${formats[@]}"; do
    step "$label: $f scenarios"
    if ! PKG_E2E_URL="$url" PKG_E2E_TOKEN="$token" PKG_E2E_PACKHOUSE="$bin" "$tree/test/e2e/formats/$f/run.sh"; then
      failed_formats+=("$f")
    fi
  done
}

probe_versions() {
  local f="$1"
  case "$f" in
    maven) curl -fsS "$url/repository/maven-public/com/company/demo/demo-lib/maven-metadata.xml" | sed -n 's/.*<version>\([^<]*\)<\/version>.*/\1/p' ;;
    go) curl -fsS "$url/repository/go-group/git.example.com/e2e/!greeter/@v/list" ;;
    npm) curl -fsS -H "Authorization: Bearer $token" "$url/repository/npm-group/@packhouse-e2e%2fgreeter" | python3 -c 'import json,sys; print("\n".join(json.load(sys.stdin)["versions"]))' ;;
  esac | sort
}

snapshot_state() {
  local out="$1" f
  : >"$out"
  for f in "${formats[@]}"; do
    [[ " ${baseline_failures[*]} " == *" $f "* ]] && continue
    probe_versions "$f" | sed "s|^|$f |" >>"$out"
  done
  sha256sum "$work/probe.jar" | awk '{ print "probe", $1 }' >>"$out"
  sort -o "$out" "$out"
}

step "old release: migrate, bootstrap and serve on $db"
e2e_create_database "$db" "$name"
e2e_write_config "$work/packhouse.yaml" "$db" "$name" "$port" "$prefix"
e2e_prepare "$old_bin" "$work/packhouse.yaml" >>"$log" 2>&1 || { tail -n 50 "$log" >&2; e2e_fail "old migrate or bootstrap failed"; }
e2e_start "$old_bin" "$work/packhouse.yaml" "$log" "$url"
token="$(e2e_admin_token "$url" "$work")"
[ -n "$token" ] || e2e_fail "no token"
run_scenarios "$old_tree" "$old_bin" "old release"
baseline_failures=("${failed_formats[@]+"${failed_formats[@]}"}")
if [ "${#baseline_failures[@]}" -gt 0 ]; then
  echo "warning: the old release already fails its own scenarios for: ${baseline_failures[*]}; they are not held against the upgrade" >&2
fi

probe_url="$url/repository/maven-releases/com/company/upgrade/probe/1.0.$stamp/probe-1.0.$stamp.jar"
head -c 1048576 /dev/urandom >"$work/probe.jar"
curl -fsS -o /dev/null -H "Authorization: Bearer $token" -T "$work/probe.jar" "$probe_url"
snapshot_state "$work/before.txt"
echo "recorded $(wc -l <"$work/before.txt") published versions and files"

step "new release: migrate while the old release keeps serving"
"$new_bin" --config "$work/packhouse.yaml" migrate | tee -a "$log"
run_scenarios "$old_tree" "$old_bin" "old release on the new schema"
for f in "${failed_formats[@]+"${failed_formats[@]}"}"; do
  [[ " ${baseline_failures[*]} " == *" $f "* ]] || e2e_fail "the old release fails $f on the new schema; the migration is not compatible with the previous release"
done

step "switching the binary to the new release"
e2e_stop
e2e_start "$new_bin" "$work/packhouse.yaml" "$log" "$url"
curl -fsS -H "Authorization: Bearer $token" -o "$work/probe.jar" "$probe_url"
snapshot_state "$work/after.txt"
missing="$(comm -23 "$work/before.txt" "$work/after.txt")"
[ -z "$missing" ] || e2e_fail "published data missing after the upgrade: $missing"
run_scenarios "$root" "$new_bin" "new release"
[ "${#failed_formats[@]}" -eq 0 ] || e2e_fail "the new release fails after the upgrade: ${failed_formats[*]}"

echo "== upgrade from $old_ref ($old_commit) to $(git -C "$root" rev-parse --short HEAD) passed on $db"
