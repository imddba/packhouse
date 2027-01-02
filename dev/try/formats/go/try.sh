#!/usr/bin/env bash
set -euo pipefail

: "${PKG_URL:?}" "${PKG_TOKEN:?}" "${COUNT:?}" "${PUBLIC:?}" "${TRY_OUT:?}" "${TRY_CACHE:?}" "${TRY_PACKHOUSE:?}" "${TRY_LIB:?}"
# shellcheck source=dev/try/lib/readme.sh
. "$TRY_LIB/readme.sh"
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
export GOPROXY="$PKG_URL/repository/$group/" GONOSUMDB="$prefix" GOPRIVATE='' GONOPROXY='' GOINSECURE='' GOSUMDB=sum.golang.org

pkg() { printf 'lib%03d' "$1"; }

next_patch() { awk -F. '{ printf "v%d.%d.%d\n", substr($1, 2), $2, $3 + 1 }' <<<"$1"; }

latest_version() {
  local m="$1" code
  code="$(curl -sS --max-time 30 -o "$work/list" -w '%{http_code}' -H "Authorization: Bearer $PKG_TOKEN" "$PKG_URL/repository/$hosted/$m/@v/list")"
  case "$code" in
    200) grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' "$work/list" | sed 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1 | sed 's/^./v&/' ;;
    404 | 410) ;;
    *) echo "listing $m versions: status $code" >&2; exit 1 ;;
  esac
}

mit_license() {
  cat <<'EOF'
MIT License

Copyright (c) 2027 Packhouse make try

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
EOF
}

publish() {
  local i="$1" v="$2" p m dir
  p="$(pkg "$i")"
  m="$prefix/$p"
  dir="$work/publish/$p-$v"
  mkdir -p "$dir"
  {
    printf 'module %s\n\ngo 1.22\n' "$m"
    [ "$PUBLIC" = 1 ] && printf '\nrequire github.com/google/uuid v1.6.0\n'
  } >"$dir/go.mod"
  try_readme "$dir/README.md" "$m" "$v" sh "go get $m@$v"
  mit_license >"$dir/LICENSE"
  printf 'package %s\n\nfunc Hello() string {\n\treturn "%s %s"\n}\n' "$p" "$m" "$v" >"$dir/$p.go"
  printf '// Package %s is a sample module published by make try. This is version %s.\npackage %s\n' "$p" "$v" "$p" >"$dir/doc.go"
  echo "-- publishing $m@$v"
  PKG_TOKEN="$PKG_TOKEN" "$TRY_PACKHOUSE" go-publish --repository "$PKG_URL/repository/$hosted/" --dir "$dir" --version "$v" >/dev/null
  published=$((published + 1))
}

echo "-- checking $COUNT module(s) in $hosted"
current=()
published=0
skipped=0
for ((i = 1; i <= COUNT; i++)); do
  v="$(latest_version "$prefix/$(pkg "$i")")"
  if [ -n "$v" ]; then
    skipped=$((skipped + 1))
  else
    v=v1.0.0
    publish "$i" "$v"
  fi
  current[i]="$v"
done
echo "-- published $published new module(s) at v1.0.0, $skipped already existed"

app="$work/app"
mkdir -p "$app"
{
  printf 'module example.com/tryapp\n\ngo 1.22\n\nrequire (\n'
  for ((i = 1; i <= COUNT; i++)); do
    printf '\t%s/%s %s\n' "$prefix" "$(pkg "$i")" "${current[i]}"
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

app_status=ok
run_app() {
  local phase="$1" ok=0 i line output
  shift
  local expected=("$@")
  (cd "$app" && go build -o "$work/try-app" .)
  output="$("$work/try-app")"
  for ((i = 1; i <= COUNT; i++)); do
    line="$prefix/$(pkg "$i") ${expected[i - 1]}"
    if grep -qx "$line" <<<"$output"; then
      ok=$((ok + 1))
    else
      echo "application did not print \"$line\" after it was $phase" >&2
      app_status=failed
    fi
  done
  if [ "$PUBLIC" = 1 ] && ! grep -q '^public dependency resolved$' <<<"$output"; then
    echo "application did not use the public dependency" >&2
    app_status=failed
  fi
  echo "-- application ran after it was $phase: $ok of $COUNT module(s) at the expected version"
}

echo "-- building an application pinned to the current versions through $group with an empty module cache"
if [ "$PUBLIC" = 1 ]; then
  echo "-- it also needs github.com/google/uuid: on first use Packhouse fetches it and its checksum from the go-proxy upstream, which is slow or times out when the upstream is unreachable (use PUBLIC=0, or point go-proxy at a reachable mirror)"
fi
export GOMODCACHE="$work/modcache"
(cd "$app" && go mod tidy)
run_app installed "${current[@]}"

target=()
for ((i = 1; i <= COUNT; i++)); do
  target[i]="$(next_patch "${current[i]}")"
  publish "$i" "${target[i]}"
done

echo "-- upgrading the application with go get <module>@latest"
upgrades=()
for ((i = 1; i <= COUNT; i++)); do
  upgrades+=("$prefix/$(pkg "$i")@latest")
  echo "   $prefix/$(pkg "$i") ${current[i]} -> ${target[i]}"
done
(cd "$app" && go get "${upgrades[@]}")
run_app upgraded "${target[@]}"

downloaded="$(find "$GOMODCACHE/cache/download" -type f -name '*.zip' | wc -l | tr -d ' ')"
echo "$COUNT $published $skipped ${current[1]}->${target[1]} $downloaded $app_status" >"$TRY_OUT"
[ "$app_status" = ok ]
