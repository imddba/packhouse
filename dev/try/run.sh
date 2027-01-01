#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
cache="$root/.cache/try"

url="${PKG_URL:-http://localhost:8080}"
url="${url%/}"
count="${COUNT:-1}"
public="${PUBLIC:-1}"
runner="${RUNNER:-}"
docker_bin="${DOCKER:-$(command -v docker || true)}"
admin_user="${PKG_ADMIN_USER:-admin}"
admin_password="${PKG_ADMIN_PASSWORD:-admin-dev-password}"

fail() {
  echo "make try: $*" >&2
  exit 1
}

positive() {
  [[ "$2" =~ ^[1-9][0-9]*$ ]] || fail "$1 must be a positive integer, got \"$2\""
}

positive COUNT "$count"
[ -z "${VERSIONS:-}" ] || fail "VERSIONS was removed: every run now installs the current version, publishes the next patch version and upgrades the application to it"
case "$public" in 0 | 1) ;; *) fail "PUBLIC must be 0 or 1, got \"$public\"" ;; esac

if [ -z "$runner" ]; then
  runner=host
  [ -n "$docker_bin" ] && runner=docker
fi
case "$runner" in
  docker) [ -n "$docker_bin" ] || fail "RUNNER=docker but docker was not found; install OrbStack or Docker Desktop, or use RUNNER=host" ;;
  host) ;;
  *) fail "RUNNER must be docker or host, got \"$runner\"" ;;
esac

available=()
for dir in "$here"/formats/*/; do
  available+=("$(basename "$dir")")
done
if [ -n "${FORMAT:-}" ]; then
  [ -d "$here/formats/$FORMAT" ] || fail "unknown FORMAT \"$FORMAT\"; available: ${available[*]}"
  formats=("$FORMAT")
else
  formats=("${available[@]}")
fi

mkdir -p "$cache"
chmod 700 "$cache"
curl -fsS -o /dev/null "$url/api/v1/system/info" 2>/dev/null || fail "Packhouse is not reachable at $url; start it with make dev or set PKG_URL"

api_status() {
  curl -sS -o "$cache/api.out" -w '%{http_code}' -H 'Content-Type: application/json' "$@"
}

json_string() {
  sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p" "$cache/api.out" | head -n 1
}

token_works() {
  [ -n "$1" ] && [ "$(api_status -H "Authorization: Bearer $1" "$url/api/v1/tokens")" = 200 ]
}

create_token() {
  local jar="$cache/cookies" status
  rm -f "$jar"
  status="$(api_status -H 'X-Pkg-Client: portal' -c "$jar" -X POST "$url/api/v1/session" \
    -d "{\"username\":\"$admin_user\",\"password\":\"$admin_password\"}")"
  case "$status" in
    200) ;;
    401) fail "login as $admin_user failed; set PKG_ADMIN_PASSWORD to the current password or PKG_TOKEN to a token with read and write scopes" ;;
    *) fail "login as $admin_user: status $status: $(cat "$cache/api.out")" ;;
  esac
  if grep -q '"must_change_password":true' "$cache/api.out"; then
    rm -f "$jar"
    fail "$admin_user must change the initial password first: log in at $url, then rerun with PKG_ADMIN_PASSWORD=<new password>"
  fi
  sed -n 's/.*"groups":\["\([^"]*\)".*/\1/p' "$cache/api.out" >"$cache/owner-group"
  status="$(api_status -H 'X-Pkg-Client: portal' -b "$jar" -X POST "$url/api/v1/tokens" \
    -d '{"name":"make-try","scopes":["read","write"],"expires_in_days":7}')"
  rm -f "$jar"
  [ "$status" = 201 ] || fail "create token: status $status: $(cat "$cache/api.out")"
  json_string secret
}

token="${PKG_TOKEN:-}"
if [ -n "$token" ]; then
  token_works "$token" || fail "PKG_TOKEN is not accepted by $url"
else
  token="$(cat "$cache/token" 2>/dev/null || true)"
  if ! token_works "$token"; then
    echo "== creating a 7-day token for $admin_user (cached in .cache/try/token)"
    token="$(create_token)"
    [ -n "$token" ] || fail "token creation returned no secret"
    (umask 077 && printf '%s' "$token" >"$cache/token")
  fi
fi

owner_group="${TRY_OWNER_GROUP:-}"
if [ -z "$owner_group" ] && [ -z "${PKG_TOKEN:-}" ]; then
  owner_group="$(cat "$cache/owner-group" 2>/dev/null || true)"
fi
owner_group="${owner_group:-pkg-admins}"

register_namespace() {
  local status
  status="$(api_status -H "Authorization: Bearer $token" -X POST "$url/api/v1/namespaces" \
    -d "{\"format\":\"$1\",\"prefix\":\"$2\",\"owner_group\":\"$owner_group\"}")"
  case "$status" in
    201 | 409) ;;
    *) fail "register $1 namespace $2: status $status: $(cat "$cache/api.out")" ;;
  esac
}

container_url="$url"
if [ "$runner" = docker ]; then
  container_url="$(sed -E 's#^(https?://)(localhost|127\.0\.0\.1)([:/]|$)#\1host.docker.internal\3#' <<<"$url")"
  goarch="$("$docker_bin" version --format '{{.Server.Arch}}' 2>/dev/null)" || fail "docker is installed but not running; start OrbStack or Docker Desktop"
  goos=linux
else
  goos="$(go env GOOS)"
  goarch="$(go env GOARCH)"
fi
bin_dir="$cache/bin/$goos-$goarch"
mkdir -p "$bin_dir"

tools=()
users=()
for f in "${formats[@]}"; do
  NEEDS_PACKHOUSE=0
  PACKHOUSE_TOOL=""
  # shellcheck source=/dev/null
  . "$here/formats/$f/format.env"
  if [ "$NEEDS_PACKHOUSE" = 1 ]; then
    tools+=("${PACKHOUSE_TOOL:-packhouse}")
    users+=("$f")
  fi
done
if [ "${#users[@]}" -gt 0 ]; then
  where="this machine"
  [ "$runner" = docker ] && where="the ${users[*]} container"
  echo "== building the ${tools[*]} client for $where ($goos/$goarch); the server is not rebuilt, later runs reuse the Go build cache"
  (cd "$root" && CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -o "$bin_dir/packhouse" ./cmd/packhouse)
fi

base_image() {
  local f="$1" base="$2" var override registry
  var="TRY_$(tr '[:lower:]-' '[:upper:]_' <<<"$f")_IMAGE"
  override="${!var:-}"
  if [ -n "$override" ]; then
    echo "$override"
    return
  fi
  registry="${TRY_REGISTRY:-}"
  registry="${registry%/}"
  if [ -z "$registry" ]; then
    echo "$base"
  elif [[ "$base" == */* ]]; then
    echo "$registry/$base"
  else
    echo "$registry/library/$base"
  fi
}

image_failed() {
  local var
  var="TRY_$(tr '[:lower:]-' '[:upper:]_' <<<"$1")_IMAGE"
  fail "building image packhouse-try-$1 from $2 failed. If Docker Hub is unreachable, pull through a registry mirror with TRY_REGISTRY=<mirror host> (for example your company registry), set $var=<full image reference>, configure a registry mirror in OrbStack or Docker Desktop, or use RUNNER=host with local clients"
}

results=()
status=0
for f in "${formats[@]}"; do
  dir="$here/formats/$f"
  NAMESPACE=""
  # shellcheck source=/dev/null
  . "$dir/format.env"
  BASE_IMAGE="$(sed -n 's/^ARG BASE_IMAGE=//p' "$dir/Dockerfile" | head -n 1)"
  [ -n "$NAMESPACE" ] && register_namespace "$f" "$NAMESPACE"
  out="$cache/out/$f"
  work_cache="$cache/work/$f"
  rm -rf "$out"
  mkdir -p "$out" "$work_cache"
  echo "== $f: COUNT=$count PUBLIC=$public RUNNER=$runner URL=$container_url"
  started=$SECONDS
  ok=1
  if [ "$runner" = docker ]; then
    image="packhouse-try-$f"
    base="$(base_image "$f" "$BASE_IMAGE")"
    built_from="$("$docker_bin" image inspect --format '{{index .Config.Labels "packhouse.try.base"}}' "$image" 2>/dev/null || true)"
    if [ "$built_from" = "$base" ]; then
      "$docker_bin" build -q --build-arg BASE_IMAGE="$base" -t "$image" "$dir" >/dev/null || image_failed "$f" "$base"
    else
      echo "-- building image $image from $base; the first run downloads the base image"
      "$docker_bin" build --progress=plain --build-arg BASE_IMAGE="$base" -t "$image" "$dir" || image_failed "$f" "$base"
    fi
    echo "-- starting container $image"
    "$docker_bin" run --rm --entrypoint "" --add-host=host.docker.internal:host-gateway \
      --user "$(id -u):$(id -g)" -e HOME=/tmp \
      -e PKG_URL="$container_url" -e PKG_TOKEN="$token" \
      -e COUNT="$count" -e PUBLIC="$public" \
      -e TRY_OUT=/out/result -e TRY_CACHE=/cache -e TRY_PACKHOUSE=/opt/packhouse/packhouse \
      -v "$dir:/try:ro" -v "$bin_dir:/opt/packhouse:ro" -v "$out:/out" -v "$work_cache:/cache" \
      "$image" /try/try.sh || ok=0
  else
    PKG_URL="$container_url" PKG_TOKEN="$token" COUNT="$count" PUBLIC="$public" \
      TRY_OUT="$out/result" TRY_CACHE="$work_cache" TRY_PACKHOUSE="$bin_dir/packhouse" \
      "$dir/try.sh" || ok=0
  fi
  elapsed=$((SECONDS - started))
  if [ "$ok" = 1 ] && [ -f "$out/result" ]; then
    results+=("$f $(cat "$out/result") ${elapsed}s")
  else
    results+=("$f - - - - - failed ${elapsed}s")
    status=1
  fi
done

echo
for row in "format packages published existing upgrade downloaded app time" "${results[@]}"; do
  read -r -a cells <<<"$row"
  printf '%-8s %-9s %-10s %-9s %-16s %-11s %-7s %s\n' "${cells[@]}"
done
exit "$status"
