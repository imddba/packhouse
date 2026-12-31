#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
data="${PKG_DEV_DATA:-$HOME/.local/share/packhouse-dev}"
pg_dsn="${PKG_DEV_PG_ADMIN_DSN:-postgres://packhouse:packhouse@127.0.0.1:5432/postgres?sslmode=disable}"
s3_port=8333
pidfile="$data/seaweedfs.pid"

port_open() {
  (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null
}

wait_port() {
  for _ in $(seq 1 60); do
    port_open "$1" && return 0
    sleep 1
  done
  echo "timed out waiting for port $1" >&2
  return 1
}

check_postgres() {
  if ! psql "$pg_dsn" -tAc 'select 1' >/dev/null 2>&1; then
    echo "PostgreSQL is not reachable at $pg_dsn" >&2
    echo "install it natively and create the role: CREATE ROLE packhouse LOGIN PASSWORD 'packhouse' CREATEDB; CREATE DATABASE packhouse OWNER packhouse;" >&2
    exit 1
  fi
  if [ "$(psql "$pg_dsn" -tAc "select 1 from pg_database where datname = 'packhouse'")" != "1" ]; then
    psql "$pg_dsn" -qc 'CREATE DATABASE packhouse'
  fi
}

start_seaweedfs() {
  if port_open "$s3_port"; then
    return 0
  fi
  command -v weed >/dev/null || { echo "weed (SeaweedFS) is not on PATH" >&2; exit 1; }
  mkdir -p "$data/seaweedfs"
  nohup weed server -ip=127.0.0.1 -ip.bind=127.0.0.1 -dir="$data/seaweedfs" \
    -master.port=9333 -volume.port=18080 -volume.max=50 -master.volumeSizeLimitMB=64 \
    -filer -filer.port=8888 -s3 -s3.port="$s3_port" -s3.config="$root/dev/seaweedfs-s3.json" \
    >"$data/seaweedfs.log" 2>&1 &
  echo $! >"$pidfile"
  wait_port "$s3_port"
}

stop_seaweedfs() {
  if [ -f "$pidfile" ]; then
    kill "$(cat "$pidfile")" 2>/dev/null || true
    rm -f "$pidfile"
  fi
}

case "${1:-}" in
  up)
    check_postgres
    start_seaweedfs
    ;;
  down)
    stop_seaweedfs
    ;;
  reset)
    stop_seaweedfs
    rm -rf "$data/seaweedfs"
    psql "$pg_dsn" -qc 'DROP DATABASE IF EXISTS packhouse WITH (FORCE)'
    check_postgres
    start_seaweedfs
    ;;
  *)
    echo "usage: $0 up|down|reset" >&2
    exit 2
    ;;
esac
