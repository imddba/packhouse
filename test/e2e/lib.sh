#!/usr/bin/env bash
# shellcheck shell=bash

E2E_POSTGRES_ADMIN="${E2E_POSTGRES_ADMIN:-postgres://packhouse:packhouse@127.0.0.1:5432/postgres?sslmode=disable}"
E2E_MYSQL_HOST="${E2E_MYSQL_HOST:-127.0.0.1}"
E2E_MYSQL_PORT="${E2E_MYSQL_PORT:-3306}"
E2E_MYSQL_USER="${E2E_MYSQL_USER:-packhouse}"
E2E_MYSQL_PASSWORD="${E2E_MYSQL_PASSWORD:-packhouse}"
E2E_S3_ENDPOINT="${E2E_S3_ENDPOINT:-http://127.0.0.1:8333}"
E2E_S3_ACCESS_KEY="${E2E_S3_ACCESS_KEY:-packhouse}"
E2E_S3_SECRET_KEY="${E2E_S3_SECRET_KEY:-packhouse-dev-secret}"
E2E_ADMIN_PASSWORD="${E2E_ADMIN_PASSWORD:-e2e-initial-password}"

e2e_clients_dir() {
  printf '%s' "${CLIENTS_DIR:-${RUNNER_TEMP:-/tmp}/packhouse-clients}"
}

e2e_setup_path() {
  local root="$1" paths clients
  if command -v mise >/dev/null 2>&1; then
    paths="$(cd "$root" && mise bin-paths 2>/dev/null | paste -sd: -)"
    [ -z "$paths" ] || PATH="$paths:$PATH"
  fi
  clients="$(e2e_clients_dir)/bin"
  if [ -d "$clients" ] && [ -n "$(ls -A "$clients")" ]; then
    PATH="$clients:$PATH"
  fi
  export PATH
}

e2e_fail() {
  echo "e2e: $*" >&2
  exit 1
}

e2e_free_port() {
  python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()'
}

e2e_create_database() {
  local db="$1" name="$2"
  case "$db" in
    postgres)
      command -v psql >/dev/null || e2e_fail "psql is needed to create the test database"
      psql -q -v ON_ERROR_STOP=1 "$E2E_POSTGRES_ADMIN" -c "CREATE DATABASE $name" >/dev/null
      ;;
    mysql)
      command -v mysql >/dev/null || e2e_fail "the mysql client is needed to create the test database"
      MYSQL_PWD="$E2E_MYSQL_PASSWORD" mysql --protocol=tcp -h "$E2E_MYSQL_HOST" -P "$E2E_MYSQL_PORT" -u "$E2E_MYSQL_USER" \
        -e "CREATE DATABASE $name CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"
      ;;
    *) e2e_fail "DB must be postgres or mysql, got \"$db\"" ;;
  esac
}

e2e_drop_database() {
  local db="$1" name="$2"
  case "$db" in
    postgres) psql -q "$E2E_POSTGRES_ADMIN" -c "DROP DATABASE IF EXISTS $name WITH (FORCE)" >/dev/null 2>&1 || true ;;
    mysql) MYSQL_PWD="$E2E_MYSQL_PASSWORD" mysql --protocol=tcp -h "$E2E_MYSQL_HOST" -P "$E2E_MYSQL_PORT" -u "$E2E_MYSQL_USER" -e "DROP DATABASE IF EXISTS $name" >/dev/null 2>&1 || true ;;
  esac
}

e2e_dsn() {
  local db="$1" name="$2"
  case "$db" in
    postgres)
      local base="${E2E_POSTGRES_ADMIN%%\?*}"
      printf '%s/%s?%s' "${base%/*}" "$name" "${E2E_POSTGRES_ADMIN#*\?}"
      ;;
    mysql) printf '%s:%s@tcp(%s:%s)/%s' "$E2E_MYSQL_USER" "$E2E_MYSQL_PASSWORD" "$E2E_MYSQL_HOST" "$E2E_MYSQL_PORT" "$name" ;;
  esac
}

e2e_write_config() {
  local file="$1" db="$2" name="$3" port="$4" prefix="$5"
  cat >"$file" <<YAML
http:
  listen: "127.0.0.1:$port"
  base_url: "http://localhost:$port"
  drain_delay: 0s
database:
  driver: $db
  dsn: "$(e2e_dsn "$db" "$name")"
s3:
  endpoint: "$E2E_S3_ENDPOINT"
  access_key: "$E2E_S3_ACCESS_KEY"
  secret_key: "$E2E_S3_SECRET_KEY"
  bucket_prefix: "$prefix"
  auto_create_buckets: true
auth:
  secure_cookies: false
log:
  level: info
  format: json
YAML
}

e2e_prepare() {
  local bin="$1" config="$2"
  "$bin" --config "$config" migrate
  PKG_BOOTSTRAP_ADMIN_PASSWORD="$E2E_ADMIN_PASSWORD" "$bin" --config "$config" bootstrap --create-buckets --default-repositories
}

e2e_start() {
  local bin="$1" config="$2" log="$3" url="$4"
  "$bin" --config "$config" serve >>"$log" 2>&1 &
  E2E_SERVER_PID=$!
  local i
  for i in $(seq 1 120); do
    if curl -fsS -o /dev/null "$url/readyz" 2>/dev/null; then
      return 0
    fi
    kill -0 "$E2E_SERVER_PID" 2>/dev/null || { tail -n 50 "$log" >&2; e2e_fail "packhouse exited during startup"; }
    sleep 0.5
  done
  tail -n 50 "$log" >&2
  e2e_fail "packhouse did not become ready at $url (attempt $i)"
}

e2e_stop() {
  if [ -n "${E2E_SERVER_PID:-}" ] && kill -0 "$E2E_SERVER_PID" 2>/dev/null; then
    kill -TERM "$E2E_SERVER_PID"
    wait "$E2E_SERVER_PID" 2>/dev/null || true
  fi
  E2E_SERVER_PID=""
}

e2e_admin_token() {
  local url="$1" work="$2" password="${3:-$E2E_ADMIN_PASSWORD}" jar="$2/cookies" status
  status="$(curl -sS -o "$work/login.json" -w '%{http_code}' -c "$jar" -H 'X-Pkg-Client: portal' -H 'Content-Type: application/json' \
    -X POST "$url/api/v1/session" -d "{\"username\":\"admin\",\"password\":\"$password\"}")"
  [ "$status" = 200 ] || e2e_fail "admin login: status $status: $(cat "$work/login.json")"
  if grep -q '"must_change_password":true' "$work/login.json"; then
    status="$(curl -sS -o "$work/password.json" -w '%{http_code}' -b "$jar" -c "$jar" -H 'X-Pkg-Client: portal' -H 'Content-Type: application/json' \
      -X PUT "$url/api/v1/session/password" -d "{\"current_password\":\"$password\",\"new_password\":\"$password-changed\"}")"
    [ "$status" = 204 ] || e2e_fail "change admin password: status $status: $(cat "$work/password.json")"
  fi
  status="$(curl -sS -o "$work/token.json" -w '%{http_code}' -b "$jar" -H 'X-Pkg-Client: portal' -H 'Content-Type: application/json' \
    -X POST "$url/api/v1/tokens" -d '{"name":"e2e","scopes":["read","write","delete"],"expires_in_days":1}')"
  [ "$status" = 201 ] || e2e_fail "create token: status $status: $(cat "$work/token.json")"
  sed -n 's/.*"secret":"\([^"]*\)".*/\1/p' "$work/token.json"
}

e2e_formats() {
  local root="$1" list="${2:-}"
  if [ -n "$list" ]; then
    tr -s ', ' '\n' <<<"$list" | sed '/^$/d'
    return
  fi
  find "$root/test/e2e/formats" -mindepth 1 -maxdepth 1 -type d -printf '%f\n' | sort
}
