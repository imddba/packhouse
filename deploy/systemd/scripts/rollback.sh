#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=SCRIPTDIR/lib.sh
. "$here/lib.sh"

usage() {
  cat <<EOF
usage: $0 [--no-restart] [--yes]

Switch back to the release kept by the last upgrade.sh and restart the service.
The database schema is not rolled back. This is safe when the current release is
at most one minor version newer than the previous one, because every release keeps
its schema compatible with the release before it. Do not roll back across more
than one minor version, or past a release whose notes say it cannot be rolled back.

  --no-restart   switch the binary but leave the running service alone
  --yes          do not ask for confirmation
EOF
}

restart=1
confirm=1
while [ $# -gt 0 ]; do
  case "$1" in
    --no-restart) restart=0 ;;
    --yes | -y) confirm=0 ;;
    -h | --help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
  shift
done

require_root
require_commands systemctl curl readlink
require_systemd

current="$(release_dir_of current)"
previous="$(release_dir_of previous)"
[ -n "$previous" ] && [ -x "$previous/bin/packhouse" ] || die "no previous release under $PKG_PREFIX/previous; nothing to roll back to"
[ -n "$current" ] && [ -x "$current/bin/packhouse" ] || die "no current release under $PKG_PREFIX/current"
[ "$current" != "$previous" ] || die "current and previous are the same release"
from="$(binary_version "$current/bin/packhouse")"
to="$(binary_version "$previous/bin/packhouse")"

from_minor="$(printf '%s' "$from" | cut -d. -f1,2)"
to_minor="$(printf '%s' "$to" | cut -d. -f1,2)"
if [ "${from%%.*}" != "${to%%.*}" ]; then
  warn "$from and $to differ in the major version; check the release notes before rolling back"
elif [ "$from_minor" != "$to_minor" ]; then
  gap=$(( ${from_minor#*.} - ${to_minor#*.} ))
  [ "$gap" -le 1 ] || warn "$from is $gap minor versions newer than $to; only one minor version is guaranteed to be schema compatible"
fi

if [ "$confirm" = 1 ] && [ -t 0 ]; then
  read -r -p "Roll back packhouse $from -> $to? [y/N] " answer
  case "$answer" in y | Y | yes) ;; *) die "cancelled" ;; esac
fi

log "rolling back packhouse $from -> $to"
point_link current "$previous"
point_link previous "$current"
install_unit "$previous"

if [ "$restart" = 0 ]; then
  log "not restarting; run systemctl restart $PKG_SERVICE to finish the rollback"
  exit 0
fi
systemctl restart "$PKG_SERVICE"
wait_ready
"$previous/scripts/check.sh"
log "packhouse $to is running; $from stays in $PKG_PREFIX/previous"
