#!/usr/bin/env bash
set -euo pipefail

: "${PKG_URL:?}" "${PKG_TOKEN:?}" "${COUNT:?}" "${VERSIONS:?}" "${PUBLIC:?}" "${TRY_OUT:?}" "${TRY_CACHE:?}" "${TRY_PACKHOUSE:?}"
command -v go >/dev/null || { echo "go is not installed" >&2; exit 1; }
[ -x "$TRY_PACKHOUSE" ] || { echo "packhouse binary not found at $TRY_PACKHOUSE" >&2; exit 1; }

hosted="${TRY_GO_HOSTED:-go-hosted}"
group="${TRY_GO_GROUP:-go-group}"
prefix=example.com/try

work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT

host="$(sed -E 's#^https?://([^/:]+).*#\1#' <<<"$PKG_URL")"
printf 'machine %s login token password %s\n' "$host" "$PKG_TOKEN" >"$work/netrc"
chmod 600 "$work/netrc"
export NETRC="$work/netrc" GOENV=off GOTOOLCHAIN=local GOFLAGS=-mod=mod GOTELEMETRY=off CGO_ENABLED=0
export GOCACHE="$TRY_CACHE/gocache" GOPATH="$work/gopath"
export GOPROXY="$PKG_URL/repository/$group/" GONOSUMDB="$prefix" GOPRIVATE= GONOPROXY= GOINSECURE= GOSUMDB=sum.golang.org

pkg() { printf 'lib%03d' "$1"; }

exists() {
  local m="$1" v="$2" code
  code="$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $PKG_TOKEN" "$PKG_URL/repository/$hosted/$m/@v/$v.mod")"
  case "$code" in
    200) return 0 ;;
    404 | 410) return 1 ;;
    *) echo "checking $m@$v: status $code" >&2; exit 1 ;;
  esac
}

echo "-- checking $((COUNT * VERSIONS)) module version(s) in $hosted"
uploaded=0
skipped=0
for ((j = 0; j < VERSIONS; j++)); do
  v="v1.0.$j"
  for ((i = 1; i <= COUNT; i++)); do
    p="$(pkg "$i")"
    m="$prefix/$p"
    if exists "$m" "$v"; then
      skipped=$((skipped + 1))
      continue
    fi
    dir="$work/publish/$p-$v"
    mkdir -p "$dir"
    printf 'module %s\n\ngo 1.22\n' "$m" >"$dir/go.mod"
    printf 'package %s\n\nfunc Hello() string {\n\treturn "%s %s"\n}\n' "$p" "$m" "$v" >"$dir/$p.go"
    echo "-- publishing $m@$v"
    PKG_TOKEN="$PKG_TOKEN" "$TRY_PACKHOUSE" go-publish --repository "$PKG_URL/repository/$hosted/" --dir "$dir" --version "$v" >/dev/null
    uploaded=$((uploaded + 1))
  done
done
echo "-- published $uploaded, skipped $skipped existing module version(s)"

latest="v1.0.$((VERSIONS - 1))"
app="$work/app"
mkdir -p "$app"
{
  printf 'module example.com/tryapp\n\ngo 1.22\n\nrequire (\n'
  for ((i = 1; i <= COUNT; i++)); do
    printf '\t%s/%s %s\n' "$prefix" "$(pkg "$i")" "$latest"
  done
  [ "$PUBLIC" = 1 ] && printf '\tgithub.com/google/uuid v1.6.0\n'
  printf ')\n'
} >"$app/go.mod"
{
  printf 'package main\n\nimport (\n\t"fmt"\n\n'
  for ((i = 1; i <= COUNT; i++)); do
    printf '\t"%s/%s"\n' "$prefix" "$(pkg "$i")"
  done
  [ "$PUBLIC" = 1 ] && printf '\t"github.com/google/uuid"\n'
  printf ')\n\nfunc main() {\n'
  for ((i = 1; i <= COUNT; i++)); do
    printf '\tfmt.Println(%s.Hello())\n' "$(pkg "$i")"
  done
  [ "$PUBLIC" = 1 ] && printf '\tif uuid.New() != uuid.Nil {\n\t\tfmt.Println("public dependency resolved")\n\t}\n'
  printf '}\n'
} >"$app/main.go"

echo "-- building an application that depends on $COUNT module(s) at $latest through $group with an empty module cache"
if [ "$PUBLIC" = 1 ]; then
  echo "-- it also needs github.com/google/uuid: on first use Packhouse fetches it and its checksum from the go-proxy upstream, which is slow or times out when the upstream is unreachable (use PUBLIC=0, or point go-proxy at a reachable mirror)"
fi
export GOMODCACHE="$work/modcache"
(cd "$app" && go mod tidy && go build -o "$work/try-app" .)
output="$("$work/try-app")"
internal_lines="$(grep -c "^$prefix/lib[0-9]* $latest\$" <<<"$output" || true)"
app_status=ok
if [ "$internal_lines" -ne "$COUNT" ]; then
  echo "application printed $internal_lines of $COUNT module greetings" >&2
  app_status=failed
fi
if [ "$PUBLIC" = 1 ] && ! grep -q '^public dependency resolved$' <<<"$output"; then
  echo "application did not use the public dependency" >&2
  app_status=failed
fi
downloaded="$(find "$GOMODCACHE/cache/download" -type f -name '*.zip' | wc -l | tr -d ' ')"
echo "-- application ran: $internal_lines internal module(s), $downloaded module zip(s) downloaded"

echo "$COUNT $uploaded $skipped $downloaded $app_status" >"$TRY_OUT"
[ "$app_status" = ok ]
