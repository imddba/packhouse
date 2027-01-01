#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../../../.." && pwd)"
base="${PKG_E2E_URL:-http://localhost:8080}"
: "${PKG_E2E_TOKEN:?PKG_E2E_TOKEN must hold a token with write access to go-hosted}"
command -v go >/dev/null || { echo "go is not installed" >&2; exit 1; }

work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
cp -R "$here/fixtures/." "$work/"
version="v1.0.$(date +%s)"
module="git.example.com/e2e/Greeter"
escaped="git.example.com/e2e/!greeter"
hosted="$base/repository/go-hosted/"
group="$base/repository/go-group/"

packhouse="${PKG_E2E_PACKHOUSE:-}"
if [ -z "$packhouse" ]; then
  packhouse="$work/packhouse"
  (cd "$root" && go build -o "$packhouse" ./cmd/packhouse)
fi

step() { echo "-- $*"; }

api() {
  curl -sS -o "$work/api.out" -w '%{http_code}' -H "Authorization: Bearer $PKG_E2E_TOKEN" -H 'Content-Type: application/json' "$@"
}

admin_group="$(api "$base/api/v1/session" >/dev/null; python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["groups"][0])' "$work/api.out" 2>/dev/null || true)"
admin_group="${admin_group:-pkg-admins}"

step "register internal namespace git.example.com/"
status="$(api -X POST "$base/api/v1/namespaces" -d "{\"format\":\"go\",\"prefix\":\"git.example.com/\",\"owner_group\":\"$admin_group\"}")"
case "$status" in
  201 | 409) ;;
  *) echo "register namespace: status $status: $(cat "$work/api.out")" >&2; exit 1 ;;
esac

step "checksum database refuses internal modules"
status="$(api "$group/sumdb/sum.golang.org/lookup/$escaped@v1.0.0")"
test "$status" = 403
grep -q GONOSUMDB "$work/api.out"

step "publish $module@$version to go-hosted with go-publish"
PKG_TOKEN="$PKG_E2E_TOKEN" "$packhouse" go-publish --repository "$hosted" --dir "$work/lib" --version "$version"

step "republishing $version is rejected"
if PKG_TOKEN="$PKG_E2E_TOKEN" "$packhouse" go-publish --repository "$hosted" --dir "$work/lib" --version "$version" >"$work/republish.log" 2>&1; then
  echo "republish unexpectedly succeeded" >&2
  exit 1
fi
grep -q '409' "$work/republish.log" || { cat "$work/republish.log" >&2; exit 1; }

step "group lists the published version"
grep -qx "$version" <<<"$(curl -fsS "$group$escaped/@v/list")"
grep -q "\"Version\":\"$version\"" <<<"$(curl -fsS "$group$escaped/@v/$version.info")"

step "resolve internal and public modules through the group with an empty module cache"
export GOENV=off GOTOOLCHAIN=local GOFLAGS=-mod=mod
export GOPROXY="$group" GONOSUMDB=git.example.com GOPRIVATE='' GONOPROXY='' GOINSECURE='' GOSUMDB=sum.golang.org
export GOMODCACHE="$work/modcache" GOCACHE="$work/gocache"
(cd "$work/app" && go get "$module@$version" github.com/google/uuid@v1.6.0)
out="$(cd "$work/app" && go run .)"
grep -q "hello from packhouse" <<<"$out"
test -d "$GOMODCACHE/cache/download/git.example.com/e2e/!greeter/@v"
test -d "$GOMODCACHE/github.com/google/uuid@v1.6.0"

step "checksum database is reachable through the group"
grep -q "github.com/google/uuid v1.6.0 h1:" "$work/app/go.sum"
test -d "$GOMODCACHE/cache/download/sumdb/sum.golang.org"
curl -fsS -o /dev/null "${group}sumdb/sum.golang.org/supported"

step "search finds the published module"
grep -q "\"latest_version\":\"$version\"" <<<"$(curl -fsS -H "Authorization: Bearer $PKG_E2E_TOKEN" "$base/api/v1/components?q=e2e/greeter")"

echo "go e2e passed"
