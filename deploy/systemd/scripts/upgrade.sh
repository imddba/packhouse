#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=SCRIPTDIR/lib.sh
. "$here/lib.sh"

usage() {
  cat <<EOF
usage: $0 [--skip-migrate] [--checksums FILE] [--skip-verify] [--no-restart] PACKAGE.tar.gz

Upgrade this host to the package: verify its checksum, migrate the database once,
switch the binary (the current one is kept for rollback.sh) and restart the service.

  --skip-migrate     do not migrate; use on every host after the first one of a multi-host deployment
  --checksums FILE   SHA-256 checksum file; defaults to the *checksums.txt next to the package
  --skip-verify      do not verify the checksum (not recommended)
  --no-restart       switch the binary but leave the running service alone
EOF
}

migrate=1
verify=1
restart=1
checksums=""
package_file=""
while [ $# -gt 0 ]; do
  case "$1" in
    --skip-migrate) migrate=0 ;;
    --skip-verify) verify=0 ;;
    --no-restart) restart=0 ;;
    --checksums)
      [ $# -ge 2 ] || { usage >&2; exit 2; }
      checksums="$2"
      shift
      ;;
    -h | --help) usage; exit 0 ;;
    -*) usage >&2; exit 2 ;;
    *) package_file="$1" ;;
  esac
  shift
done
[ -n "$package_file" ] || { usage >&2; exit 2; }
[ -f "$package_file" ] || die "$package_file does not exist"

require_root
require_commands systemctl runuser tar sha256sum curl readlink install
require_systemd

current="$(release_dir_of current)"
[ -n "$current" ] && [ -x "$current/bin/packhouse" ] || die "no installed release under $PKG_PREFIX/current; use scripts/install.sh first"

package_dir="$(cd "$(dirname "$package_file")" && pwd)"
package_name="$(basename "$package_file")"
if [ "$verify" = 1 ]; then
  if [ -z "$checksums" ]; then
    for f in "$package_dir"/*checksums.txt; do
      if [ -f "$f" ] && grep -q "[[:space:]]\*\{0,1\}$package_name\$" "$f"; then
        checksums="$f"
        break
      fi
    done
  fi
  [ -n "$checksums" ] || die "no checksum file lists $package_name; pass --checksums FILE (or --skip-verify)"
  log "verifying $package_name with $checksums"
  (cd "$package_dir" && grep "[[:space:]]\*\{0,1\}$package_name\$" "$checksums" | sha256sum -c --strict -) || die "checksum of $package_name does not match"
fi

mkdir -p "$PKG_PREFIX/releases"
work="$(mktemp -d "$PKG_PREFIX/releases/.upgrade.XXXXXX")"
trap 'rm -rf "$work"' EXIT
tar -xzf "$package_file" -C "$work"
new_bin="$(find "$work" -maxdepth 3 -path '*/bin/packhouse' -type f | head -n 1)"
[ -n "$new_bin" ] || die "$package_name does not contain bin/packhouse"
new_package="$(dirname "$(dirname "$new_bin")")"
new_version="$(binary_version "$new_bin")" || die "the new binary does not run on this host"
old_version="$(binary_version "$current/bin/packhouse")"

if [ "$new_version" = "$old_version" ]; then
  log "already running packhouse $new_version"
  exit 0
fi
log "upgrading packhouse $old_version -> $new_version"

release="$(install_release "$new_package" "$new_version")"

if [ "$migrate" = 1 ]; then
  log "migrating the database schema with $new_version; the running $old_version keeps serving"
  run_packhouse "$release/bin/packhouse" migrate
else
  log "skipping migrate; checking that another host already migrated the schema"
  run_packhouse "$release/bin/packhouse" migrate --check || die "the schema is older than $new_version needs; run upgrade.sh without --skip-migrate on one host first"
fi

point_link previous "$current"
point_link current "$release"
install_unit "$release"
log "switched $PKG_PREFIX/current to $new_version, $PKG_PREFIX/previous is $old_version"

if [ "$restart" = 0 ]; then
  log "not restarting; run systemctl restart $PKG_SERVICE to finish the upgrade"
  exit 0
fi

on_exit() {
  local status=$?
  rm -rf "$work"
  if [ "$status" -ne 0 ]; then
    echo "the upgrade did not finish; go back with: $PKG_PREFIX/current/scripts/rollback.sh" >&2
  fi
}
trap on_exit EXIT
log "restarting $PKG_SERVICE: readiness fails first so the load balancer drains this host"
systemctl restart "$PKG_SERVICE"
wait_ready
"$release/scripts/check.sh"
prune_releases
log "packhouse $new_version is running"
