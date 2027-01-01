#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=SCRIPTDIR/lib.sh
. "$here/lib.sh"

usage() {
  cat <<EOF
usage: $0 [--create-buckets] [--no-default-repositories] [--no-start]

First installation from an extracted package. Safe to run again.

  --create-buckets            let bootstrap create missing buckets (only when the storage team allows it)
  --no-default-repositories   do not create the default repositories of every format
  --no-start                  stop after migrate and bootstrap, do not enable and start the service

The first administrator is created when PKG_BOOTSTRAP_ADMIN_PASSWORD is set,
or from a password typed at the prompt when running on a terminal.
EOF
}

create_buckets=0
default_repos=1
start=1
while [ $# -gt 0 ]; do
  case "$1" in
    --create-buckets) create_buckets=1 ;;
    --no-default-repositories) default_repos=0 ;;
    --no-start) start=0 ;;
    -h | --help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
  shift
done

require_root
require_commands systemctl runuser useradd groupadd getent install curl readlink sed awk
require_systemd

package="$(cd "$here/.." && pwd)"
[ -x "$package/bin/packhouse" ] || die "$package/bin/packhouse not found; run this script from an extracted package"
version="$(binary_version "$package/bin/packhouse")"
log "installing packhouse $version from $package"

if ! getent group "$PKG_USER" >/dev/null; then
  groupadd --system "$PKG_USER"
fi
if ! getent passwd "$PKG_USER" >/dev/null; then
  useradd --system --gid "$PKG_USER" --home-dir /var/lib/packhouse --no-create-home --shell /usr/sbin/nologin "$PKG_USER"
  log "created system user $PKG_USER"
fi

current="$(release_dir_of current)"
if [ -n "$current" ] && [ -x "$current/bin/packhouse" ] && [ "$(binary_version "$current/bin/packhouse")" != "$version" ]; then
  die "packhouse $(binary_version "$current/bin/packhouse") is already installed; use scripts/upgrade.sh to change versions"
fi

release="$(install_release "$package" "$version")"
point_link current "$release"
ln -sfn "$PKG_PREFIX/current/bin/packhouse" /usr/local/bin/packhouse

install -d -m 0750 -o root -g "$PKG_USER" "$PKG_ETC"
fresh=0
if [ ! -f "$PKG_CONFIG" ]; then
  install -m 0640 -o root -g "$PKG_USER" "$package/config/packhouse.yaml" "$PKG_CONFIG"
  fresh=1
fi
if [ ! -f "$PKG_ENV_FILE" ]; then
  install -m 0600 -o root -g root "$package/config/packhouse.env.example" "$PKG_ENV_FILE"
  fresh=1
fi
chmod 0600 "$PKG_ENV_FILE"
chmod 0640 "$PKG_CONFIG"
chgrp "$PKG_USER" "$PKG_CONFIG"

install_unit "$release"

if grep -q CHANGE_ME "$PKG_CONFIG" "$PKG_ENV_FILE"; then
  [ "$fresh" = 1 ] && log "placed sample configuration in $PKG_ETC"
  echo "Edit these values, then run $0 again:" >&2
  grep -Hn CHANGE_ME "$PKG_CONFIG" "$PKG_ENV_FILE" | sed "s/=.*CHANGE_ME.*/=.../" >&2
  exit 3
fi

log "migrating the database schema"
run_packhouse "$release/bin/packhouse" migrate

bootstrap_args=(bootstrap)
[ "$create_buckets" = 1 ] && bootstrap_args+=(--create-buckets)
[ "$default_repos" = 1 ] && bootstrap_args+=(--default-repositories)
if [ -z "${PKG_BOOTSTRAP_ADMIN_PASSWORD:-}" ] && [ -t 0 ]; then
  read -r -s -p "Password of the first administrator 'admin' (empty to skip): " PKG_BOOTSTRAP_ADMIN_PASSWORD
  echo
fi
export PKG_BOOTSTRAP_ADMIN_PASSWORD="${PKG_BOOTSTRAP_ADMIN_PASSWORD:-}"
log "bootstrapping buckets, administrator and default repositories"
run_packhouse "$release/bin/packhouse" "${bootstrap_args[@]}"
unset PKG_BOOTSTRAP_ADMIN_PASSWORD

if [ "$start" = 0 ]; then
  log "installed; start with: systemctl enable --now $PKG_SERVICE"
  exit 0
fi
systemctl enable "$PKG_SERVICE" >/dev/null 2>&1
if systemctl is-active --quiet "$PKG_SERVICE"; then
  log "$PKG_SERVICE is already running; run systemctl restart $PKG_SERVICE to apply configuration changes"
else
  systemctl start "$PKG_SERVICE"
fi
wait_ready
"$here/check.sh"
log "packhouse $version is installed and ready"
