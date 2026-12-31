#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
data="${PKG_DEV_DATA:-$HOME/.local/share/packhouse-dev}"
pg_dsn="${PKG_DEV_PG_ADMIN_DSN:-postgres://packhouse:packhouse@127.0.0.1:5432/postgres?sslmode=disable}"
s3_port=8333
pidfile="$data/seaweedfs.pid"
pg_hostport="$(printf '%s' "$pg_dsn" | sed -E 's#^[a-z]+://([^@/]*@)?([^/?]*).*#\2#')"
pg_host="${pg_hostport%:*}"
pg_port="${pg_hostport##*:}"

port_open() {
  (exec 3<>"/dev/tcp/${2:-127.0.0.1}/$1") 2>/dev/null
}

wait_port() {
  for _ in $(seq 1 60); do
    port_open "$1" && return 0
    sleep 1
  done
  echo "timed out waiting for port $1" >&2
  return 1
}

pg_hint_start() {
  echo "start it, for example:" >&2
  echo "  Debian/Ubuntu: sudo systemctl start postgresql" >&2
  echo "  macOS (Homebrew): brew services start postgresql@18" >&2
  echo "or install Docker so that make dev uses compose.yaml" >&2
}

pg_provision_sql() {
  cat <<'SQL'
SELECT 'CREATE ROLE packhouse LOGIN PASSWORD ''packhouse'' CREATEDB'
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'packhouse')\gexec
SELECT 'CREATE DATABASE packhouse OWNER packhouse'
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'packhouse')\gexec
SQL
}

pg_try_provision() {
  local super
  super="$(psql -X -p "$pg_port" -d postgres -tAc 'select rolsuper from pg_roles where rolname = current_user' 2>/dev/null || true)"
  [ "$super" = "t" ] || return 1
  echo "ensuring PostgreSQL role and database packhouse exist, as superuser $(id -un)" >&2
  pg_provision_sql | psql -X -q -v ON_ERROR_STOP=1 -p "$pg_port" -d postgres
}

check_postgres() {
  command -v psql >/dev/null || {
    echo "psql is not on PATH; install the PostgreSQL client and server" >&2
    echo "  Debian/Ubuntu: sudo apt-get install postgresql" >&2
    echo "  macOS (Homebrew): brew install postgresql@18, then add \"\$(brew --prefix postgresql@18)/bin\" to PATH" >&2
    exit 1
  }
  local err
  if ! err="$(psql -X "$pg_dsn" -tAc 'select 1' 2>&1 >/dev/null)"; then
    if ! port_open "$pg_port" "$pg_host"; then
      echo "PostgreSQL is not listening on $pg_host:$pg_port" >&2
      pg_hint_start
      exit 1
    fi
    if ! pg_try_provision || ! err="$(psql -X "$pg_dsn" -tAc 'select 1' 2>&1 >/dev/null)"; then
      echo "PostgreSQL is not reachable at $pg_dsn" >&2
      echo "$err" >&2
      echo "create the role and database as a PostgreSQL superuser, for example:" >&2
      echo "  sudo -u postgres psql -c \"CREATE ROLE packhouse LOGIN PASSWORD 'packhouse' CREATEDB\" -c 'CREATE DATABASE packhouse OWNER packhouse'" >&2
      echo "if the role already exists with another password, reset it with ALTER ROLE packhouse PASSWORD 'packhouse'" >&2
      exit 1
    fi
  fi
  if [ "$(psql -X "$pg_dsn" -tAc "select 1 from pg_database where datname = 'packhouse'")" != "1" ]; then
    psql -X "$pg_dsn" -qc 'CREATE DATABASE packhouse'
  fi
}

mysql_port=3306

check_mysql() {
  if port_open "$mysql_port"; then
    return 0
  fi
  if [ "${DB:-}" = "mysql" ]; then
    echo "MySQL is not listening on 127.0.0.1:$mysql_port; install MySQL 8.4 and create the account:" >&2
  else
    echo "note: MySQL is not listening on 127.0.0.1:$mysql_port; make check and make test-integration also run against MySQL. To set it up:" >&2
  fi
  echo "  Debian/Ubuntu: sudo apt-get install mysql-server" >&2
  echo "  macOS (Homebrew): brew install mysql@8.4 && brew services start mysql@8.4" >&2
  echo "  then as an administrator: CREATE USER 'packhouse'@'localhost' IDENTIFIED BY 'packhouse'; CREATE USER 'packhouse'@'127.0.0.1' IDENTIFIED BY 'packhouse';" >&2
  echo "  GRANT ALL PRIVILEGES ON *.* TO 'packhouse'@'localhost'; GRANT ALL PRIVILEGES ON *.* TO 'packhouse'@'127.0.0.1';" >&2
  echo "  CREATE DATABASE packhouse CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin;" >&2
  [ "${DB:-}" != "mysql" ]
}

start_seaweedfs() {
  if port_open "$s3_port"; then
    return 0
  fi
  command -v weed >/dev/null || { echo "weed (SeaweedFS) is not on PATH" >&2; exit 1; }
  mkdir -p "$data/seaweedfs"
  WEED_MASTER_VOLUME_GROWTH_COPY_1=1 nohup weed server -ip=127.0.0.1 -ip.bind=127.0.0.1 -dir="$data/seaweedfs" \
    -master.port=9333 -volume.port=18080 -volume.max=500 -master.volumeSizeLimitMB=64 \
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
    check_mysql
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
    check_mysql
    start_seaweedfs
    ;;
  *)
    echo "usage: $0 up|down|reset" >&2
    exit 2
    ;;
esac
