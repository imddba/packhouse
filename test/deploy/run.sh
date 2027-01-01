#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
# shellcheck source=SCRIPTDIR/../e2e/lib.sh
. "$root/test/e2e/lib.sh"

docker="${DOCKER:-docker}"
command -v "$docker" >/dev/null || e2e_fail "docker is required for the systemd deployment test"
arch="$(go env GOARCH 2>/dev/null || echo amd64)"
tarball="${PKG_DEPLOY_TARBALL:-$(find "$root/dist" -maxdepth 1 -name "packhouse-*-linux-$arch.tar.gz" -printf '%T@ %p\n' 2>/dev/null | sort -rn | head -n 1 | cut -d' ' -f2-)}"
[ -n "$tarball" ] && [ -f "$tarball" ] || e2e_fail "no package in dist/; run make release-snapshot first"
network="${PKG_DEPLOY_NETWORK:-packhouse_default}"
port="${PKG_DEPLOY_PORT:-18080}"
url="http://127.0.0.1:$port"
image="packhouse-deploy-test:debian13"
container="packhouse-deploy-$$"
stamp="$(date +%s)$$"
dbname="pkg_deploy_$stamp"
big_mb="${PKG_DEPLOY_BIG_MB:-256}"
work="$(mktemp -d)"

step() { echo "== $*"; }
running_version() { curl -fsS "$url/api/v1/system/info" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'; }
in_ct() { "$docker" exec "$container" "$@"; }

cleanup() {
  local status=$?
  if [ "$status" -ne 0 ] && "$docker" inspect "$container" >/dev/null 2>&1; then
    echo "== journal of packhouse after the failure" >&2
    in_ct journalctl -u packhouse -n 80 --no-pager >&2 || true
  fi
  [ "${PKG_DEPLOY_KEEP:-0}" = 1 ] || "$docker" rm -f "$container" >/dev/null 2>&1 || true
  e2e_drop_database mysql "$dbname"
  rm -rf "$work"
}
trap cleanup EXIT

step "preparing packages from $(basename "$tarball")"
old_dir="$work/old"
mkdir -p "$old_dir"
cp "$tarball" "$old_dir/"
old_name="$(basename "$tarball")"
(cd "$old_dir" && sha256sum "$old_name" >packhouse-old-checksums.txt)
old_version="$(tar -xzf "$tarball" -O --wildcards '*/bin/packhouse' >"$work/old-bin" && chmod +x "$work/old-bin" && "$work/old-bin" --version | awk '{ print $3 }')"
new_version="$old_version.upgrade"
new_dir="$work/new"
mkdir -p "$new_dir/src"
tar -xzf "$tarball" -C "$new_dir/src"
package_root="$(find "$new_dir/src" -mindepth 1 -maxdepth 1 -type d | head -n 1)"
(cd "$root" && CGO_ENABLED=0 GOARCH="$arch" go build -trimpath \
  -ldflags "-s -w -X example.com/packhouse/internal/buildinfo.Version=$new_version -X example.com/packhouse/internal/buildinfo.Commit=upgrade" \
  -o "$package_root/bin/packhouse" ./cmd/packhouse)
new_name="packhouse-$new_version-linux-$arch.tar.gz"
mv "$package_root" "$new_dir/src/packhouse-$new_version-linux-$arch"
tar -czf "$new_dir/$new_name" -C "$new_dir/src" "packhouse-$new_version-linux-$arch"
(cd "$new_dir" && sha256sum "$new_name" >"packhouse-$new_version-checksums.txt")
rm -rf "$new_dir/src"

step "building the systemd container image"
"$docker" build -q -t "$image" "$here" >/dev/null
"$docker" network inspect "$network" >/dev/null 2>&1 || e2e_fail "docker network $network not found; start the dependencies with docker compose up -d --wait"

step "starting systemd in a container"
"$docker" run -d --name "$container" --privileged --cgroupns=private \
  --tmpfs /run --tmpfs /run/lock --network "$network" -p "127.0.0.1:$port:8080" "$image" >/dev/null
for _ in $(seq 1 60); do
  state="$(in_ct systemctl is-system-running 2>/dev/null || true)"
  case "$state" in running | degraded) break ;; esac
  sleep 1
done
echo "systemd: $state ($(in_ct systemctl --version | head -n 1))"

e2e_create_database mysql "$dbname"
"$docker" cp "$old_dir" "$container:/root/old"
"$docker" cp "$new_dir" "$container:/root/new"
in_ct mkdir -p /root/pkg /etc/packhouse
in_ct tar -xzf "/root/old/$old_name" -C /root/pkg
pkg="$(in_ct sh -c 'ls -d /root/pkg/*/')"
pkg="${pkg%/}"

step "install.sh without configuration stops and lists what to change"
set +e
in_ct "$pkg/scripts/install.sh" --no-start >"$work/install-first.log" 2>&1
status=$?
set -e
[ "$status" = 3 ] || { cat "$work/install-first.log"; e2e_fail "install.sh without configuration exited with $status, want 3"; }
grep -q 'packhouse.env' "$work/install-first.log" || { cat "$work/install-first.log"; e2e_fail "install.sh did not list the env file"; }
in_ct test "$(in_ct stat -c %a /etc/packhouse/packhouse.env)" = 600

step "filling in the configuration"
in_ct sed -i \
  -e "s|https://CHANGE_ME.example.com|http://localhost:$port|" \
  -e "s|http://CHANGE_ME-seaweedfs-s3:8333|http://seaweedfs:8333|" \
  -e "s|bucket_prefix: \"pkg-\"|bucket_prefix: \"dep$stamp-\"|" \
  -e "s|CHANGE_ME/24|10.0.0.0/24|" \
  -e "s|CHANGE_ME-sso|sso|" \
  -e "s|drain_delay: 15s|drain_delay: 5s|" \
  -e "s|secure_cookies: true|secure_cookies: false|" \
  /etc/packhouse/packhouse.yaml
in_ct sh -c "printf '%s\n' 'PKG_DATABASE_DSN=$E2E_MYSQL_USER:$E2E_MYSQL_PASSWORD@tcp(mysql:3306)/$dbname' 'PKG_S3_ACCESS_KEY=$E2E_S3_ACCESS_KEY' 'PKG_S3_SECRET_KEY=$E2E_S3_SECRET_KEY' >/etc/packhouse/packhouse.env"

step "install.sh"
in_ct env PKG_BOOTSTRAP_ADMIN_PASSWORD="$E2E_ADMIN_PASSWORD" "$pkg/scripts/install.sh" --create-buckets
step "install.sh again is a no-op"
in_ct "$pkg/scripts/install.sh" >/dev/null
in_ct test "$(in_ct readlink -f /opt/packhouse/current)" = "/opt/packhouse/releases/$old_version"
in_ct systemctl is-enabled --quiet packhouse
in_ct /opt/packhouse/current/scripts/check.sh
[ "$(running_version)" = "$old_version" ] || e2e_fail "the installed service does not report $old_version"

step "uploading a ${big_mb} MiB file"
token="$(e2e_admin_token "$url" "$work")"
auth=(-H "Authorization: Bearer $token")
curl -fsS -o /dev/null "${auth[@]}" -H 'Content-Type: application/json' -X POST "$url/api/v1/namespaces" \
  -d '{"format":"maven","prefix":"com.deploytest","owner_group":"pkg-admins"}'
head -c "$((big_mb * 1024 * 1024))" /dev/urandom >"$work/big.jar"
big_sum="$(sha256sum "$work/big.jar" | awk '{ print $1 }')"
big_url="$url/repository/maven-releases/com/deploytest/big/1.0/big-1.0.jar"
curl -fsS -o /dev/null "${auth[@]}" -T "$work/big.jar" "$big_url"
rm -f "$work/big.jar"

download_during_restart() {
  local label="$1" rate="$2"
  step "$label: a slow download survives systemctl restart"
  curl -fsS "${auth[@]}" --limit-rate "$rate" -o "$work/download.jar" "$big_url" &
  local curl_pid=$!
  sleep 2
  : >"$work/readyz.log"
  "$docker" exec "$container" systemctl restart packhouse &
  local restart_pid=$!
  local seen_draining=0
  for _ in $(seq 1 100); do
    code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 "$url/readyz" || true)"
    echo "$code" >>"$work/readyz.log"
    [ "$code" = 503 ] && seen_draining=1
    kill -0 "$restart_pid" 2>/dev/null || break
    sleep 0.2
  done
  wait "$restart_pid" || e2e_fail "systemctl restart failed"
  wait "$curl_pid" || e2e_fail "the in-flight download failed during the restart"
  [ "$(sha256sum "$work/download.jar" | awk '{ print $1 }')" = "$big_sum" ] || e2e_fail "the download was corrupted"
  rm -f "$work/download.jar"
  [ "$seen_draining" = 1 ] || { sort "$work/readyz.log" | uniq -c; e2e_fail "/readyz never reported 503 while draining"; }
  for _ in $(seq 1 60); do
    curl -fsS -o /dev/null "$url/readyz" 2>/dev/null && return 0
    sleep 1
  done
  e2e_fail "packhouse did not become ready after the restart"
}

download_during_restart "graceful shutdown" "$((big_mb * 1024 * 1024 / 12))"

step "upgrade.sh rejects a package with a wrong checksum"
in_ct sh -c "cp /root/new/$new_name /root/tampered.tar.gz && printf '%064d  tampered.tar.gz\n' 0 >/root/tampered-checksums.txt"
if in_ct /opt/packhouse/current/scripts/upgrade.sh --checksums /root/tampered-checksums.txt /root/tampered.tar.gz >"$work/tampered.log" 2>&1; then
  cat "$work/tampered.log"
  e2e_fail "upgrade.sh accepted a package with a wrong checksum"
fi

step "upgrade.sh $old_version -> $new_version"
in_ct /opt/packhouse/current/scripts/upgrade.sh "/root/new/$new_name"
[ "$(running_version)" = "$new_version" ] || e2e_fail "the upgraded service does not report $new_version"
in_ct test "$(in_ct readlink -f /opt/packhouse/previous)" = "/opt/packhouse/releases/$old_version"
curl -fsS -o /dev/null "${auth[@]}" "$big_url"
step "upgrade.sh to the running version is a no-op"
grep -q 'already running' < <(in_ct /opt/packhouse/current/scripts/upgrade.sh "/root/new/$new_name")

step "rollback.sh $new_version -> $old_version"
in_ct /opt/packhouse/current/scripts/rollback.sh --yes
[ "$(running_version)" = "$old_version" ] || e2e_fail "the rolled back service does not report $old_version"
in_ct test "$(in_ct readlink -f /opt/packhouse/previous)" = "/opt/packhouse/releases/$new_version"
in_ct /opt/packhouse/current/scripts/check.sh
curl -fsS -o /dev/null "${auth[@]}" "$big_url"

step "check.sh fails when the service is stopped"
in_ct systemctl stop packhouse
if in_ct /opt/packhouse/current/scripts/check.sh >/dev/null 2>&1; then
  e2e_fail "check.sh passed with the service stopped"
fi

echo "== systemd deployment test passed"
