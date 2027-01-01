#!/usr/bin/env bash
# shellcheck shell=bash

PKG_PREFIX="${PKG_PREFIX:-/opt/packhouse}"
PKG_ETC="${PKG_ETC:-/etc/packhouse}"
PKG_CONFIG="$PKG_ETC/packhouse.yaml"
PKG_ENV_FILE="$PKG_ETC/packhouse.env"
PKG_USER="${PKG_USER:-packhouse}"
PKG_SERVICE="${PKG_SERVICE:-packhouse}"
PKG_UNIT_DIR="${PKG_UNIT_DIR:-/etc/systemd/system}"
PKG_KEEP_RELEASES="${PKG_KEEP_RELEASES:-3}"
PKG_READY_TIMEOUT="${PKG_READY_TIMEOUT:-120}"

log() { printf '== %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

require_root() {
  [ "$(id -u)" -eq 0 ] || die "run as root (sudo $0 ...)"
}

require_commands() {
  local missing=() c
  for c in "$@"; do
    command -v "$c" >/dev/null 2>&1 || missing+=("$c")
  done
  [ "${#missing[@]}" -eq 0 ] || die "missing commands: ${missing[*]}"
}

require_systemd() {
  local v
  v="$(systemctl --version | awk 'NR == 1 { print $2 }')"
  case "$v" in
    '' | *[!0-9]*) die "cannot read the systemd version from systemctl --version" ;;
  esac
  [ "$v" -ge 240 ] || die "systemd $v is too old, 240 or newer is required"
}

binary_version() {
  "$1" --version | awk '{ print $3 }'
}

release_dir_of() {
  readlink -f "$PKG_PREFIX/$1" 2>/dev/null || true
}

load_env_file() {
  local line key value
  [ -r "$PKG_ENV_FILE" ] || return 0
  while IFS= read -r line || [ -n "$line" ]; do
    line="${line#"${line%%[![:space:]]*}"}"
    case "$line" in '' | '#'* | ';'*) continue ;; esac
    key="${line%%=*}"
    value="${line#*=}"
    [ "$key" != "$line" ] || continue
    key="${key%"${key##*[![:space:]]}"}"
    case "$value" in
      \"*\") value="${value#\"}" value="${value%\"}" ;;
      \'*\') value="${value#\'}" value="${value%\'}" ;;
    esac
    export "$key=$value"
  done <"$PKG_ENV_FILE"
}

run_packhouse() {
  local bin="$1"
  shift
  (
    load_env_file
    cd /
    runuser -u "$PKG_USER" -- "$bin" --config "$PKG_CONFIG" "$@"
  )
}

config_listen_port() {
  local listen
  listen="$(sed -n '/^http:/,/^[^[:space:]]/ s/^[[:space:]]*listen:[[:space:]]*"\{0,1\}\([^"]*\)"\{0,1\}[[:space:]]*$/\1/p' "$PKG_CONFIG" 2>/dev/null | head -n 1)"
  listen="${PKG_HTTP_LISTEN:-$listen}"
  listen="${listen##*:}"
  printf '%s' "${listen:-8080}"
}

local_url() {
  printf '%s' "${PKG_CHECK_URL:-http://127.0.0.1:$(config_listen_port)}"
}

wait_ready() {
  local url deadline
  url="$(local_url)/readyz"
  deadline=$(($(date +%s) + PKG_READY_TIMEOUT))
  while [ "$(date +%s)" -lt "$deadline" ]; do
    if curl -fsS -o /dev/null --max-time 5 "$url" 2>/dev/null; then
      return 0
    fi
    if ! systemctl is-active --quiet "$PKG_SERVICE" && [ "$(systemctl show -p ActiveState --value "$PKG_SERVICE")" = failed ]; then
      journalctl -u "$PKG_SERVICE" -n 50 --no-pager >&2 || true
      die "$PKG_SERVICE failed to start"
    fi
    sleep 2
  done
  journalctl -u "$PKG_SERVICE" -n 50 --no-pager >&2 || true
  die "$url did not become ready within ${PKG_READY_TIMEOUT}s"
}

install_unit() {
  local src="$1/systemd/packhouse.service" dst="$PKG_UNIT_DIR/$PKG_SERVICE.service"
  if [ -f "$dst" ] && cmp -s "$src" "$dst"; then
    return 0
  fi
  install -m 0644 "$src" "$dst"
  systemctl daemon-reload
  log "installed $dst"
}

install_release() {
  local src="$1" version="$2" dst="$PKG_PREFIX/releases/$2"
  if [ -x "$dst/bin/packhouse" ] && [ "$(binary_version "$dst/bin/packhouse")" = "$version" ]; then
    printf '%s' "$dst"
    return 0
  fi
  mkdir -p "$PKG_PREFIX/releases"
  rm -rf "$dst.tmp"
  cp -a "$src" "$dst.tmp"
  chown -R root:root "$dst.tmp"
  chmod -R go-w "$dst.tmp"
  rm -rf "$dst"
  mv "$dst.tmp" "$dst"
  printf '%s' "$dst"
}

point_link() {
  ln -sfn "$2" "$PKG_PREFIX/$1.tmp"
  mv -T "$PKG_PREFIX/$1.tmp" "$PKG_PREFIX/$1"
}

prune_releases() {
  local current previous dir kept=0
  current="$(release_dir_of current)"
  previous="$(release_dir_of previous)"
  while IFS= read -r dir; do
    [ -n "$dir" ] || continue
    if [ "$dir" = "$current" ] || [ "$dir" = "$previous" ]; then
      continue
    fi
    kept=$((kept + 1))
    if [ "$kept" -gt $((PKG_KEEP_RELEASES - 2)) ]; then
      rm -rf "$dir"
      log "removed old release $dir"
    fi
  done < <(find "$PKG_PREFIX/releases" -mindepth 1 -maxdepth 1 -type d ! -name '*.tmp' ! -name '.*' -printf '%T@ %p\n' 2>/dev/null | sort -rn | cut -d' ' -f2-)
}
