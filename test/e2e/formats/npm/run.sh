#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
base="${PKG_E2E_URL:-http://localhost:8080}"
: "${PKG_E2E_TOKEN:?PKG_E2E_TOKEN must hold an administrator token with read, write and delete scopes}"
command -v npm >/dev/null || { echo "npm is not installed" >&2; exit 1; }
command -v pnpm >/dev/null || { echo "pnpm is not installed" >&2; exit 1; }

work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
cp -R "$here/fixtures/." "$work/"
stamp="$(date +%s)"
version="1.0.$stamp"
beta="1.1.$stamp-beta.1"
scope="@packhouse-e2e"
pkg="$scope/greeter"
escaped="$scope%2fgreeter"
group="$base/repository/npm-group/"
hosted="$base/repository/npm-hosted/"
proxy="$base/repository/npm-proxy/"
host="${group#*://}"
probe_scope="@npmcli"
probe="$probe_scope/ci-detect"
probe_escaped="$probe_scope%2fci-detect"

export npm_config_cache="$work/npm-cache"
export npm_config_userconfig="$work/npmrc"
export npm_config_update_notifier=false
export npm_config_fund=false
cat >"$work/npmrc" <<NPMRC
registry=$group
//$host:_authToken=$PKG_E2E_TOKEN
NPMRC

step() { echo "-- $*"; }

api() {
  curl -sS -o "$work/api.out" -w '%{http_code}' -H "Authorization: Bearer $PKG_E2E_TOKEN" -H 'Content-Type: application/json' "$@"
}

json() {
  python3 -c "import json,sys; d=json.load(open(sys.argv[1])); print($1)" "$work/api.out"
}

register_namespace() {
  local status
  status="$(api -X POST "$base/api/v1/namespaces" -d "{\"format\":\"npm\",\"prefix\":\"$1\",\"owner_group\":\"$admin_group\"}")"
  case "$status" in
    201 | 409) ;;
    *) echo "register namespace $1: status $status: $(cat "$work/api.out")" >&2; exit 1 ;;
  esac
}

delete_namespace() {
  api "$base/api/v1/namespaces?format=npm" >/dev/null
  local id
  id="$(python3 -c 'import json,sys; print(next(n["id"] for n in json.load(open(sys.argv[1]))["items"] if n["prefix"] == sys.argv[2]))' "$work/api.out" "$1")"
  test "$(api -X DELETE "$base/api/v1/namespaces/$id")" = 204
}

versions_of() {
  curl -fsS -H "Authorization: Bearer $PKG_E2E_TOKEN" "$1" | python3 -c 'import json,sys; print(" ".join(sorted(json.load(sys.stdin)["versions"])))'
}

has_version() {
  grep -qx "$2" <<<"$(versions_of "$1" | tr ' ' '\n')"
}

admin_group="$(api "$base/api/v1/session" >/dev/null; python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["groups"][0])' "$work/api.out" 2>/dev/null || true)"
admin_group="${admin_group:-pkg-admins}"

step "register internal namespace $scope"
register_namespace "$scope"

step "publish $pkg@$version through the group"
(cd "$work/lib" && npm pkg set version="$version" && npm publish)
(cd "$work/lib" && npm pkg set version="$beta" && npm publish --tag beta)
test "$(npm view "$pkg@$version" version)" = "$version"
has_version "$hosted$escaped" "$version"
has_version "$hosted$escaped" "$beta"

step "republishing $version is rejected with 409"
(cd "$work/lib" && npm pkg set version="$version")
if (cd "$work/lib" && npm publish --force >"$work/republish.log" 2>&1); then
  echo "republish unexpectedly succeeded" >&2
  exit 1
fi
grep -Eq 'E409|EPUBLISHCONFLICT' "$work/republish.log" || { cat "$work/republish.log" >&2; exit 1; }

step "dist-tag add, ls and rm"
npm dist-tag add "$pkg@$version" stable
npm dist-tag ls "$pkg" >"$work/tags.txt"
grep -qx "stable: $version" "$work/tags.txt"
grep -qx "beta: $beta" "$work/tags.txt"
grep -qx "latest: $version" "$work/tags.txt"
npm dist-tag rm "$pkg" stable
if grep -q '^stable:' <<<"$(npm dist-tag ls "$pkg")"; then
  echo "stable tag still present" >&2
  exit 1
fi
if npm dist-tag rm "$pkg" latest >"$work/rm-latest.log" 2>&1; then
  echo "removing latest unexpectedly succeeded" >&2
  exit 1
fi

step "deprecate $pkg@$beta"
npm deprecate "$pkg@$beta" "use $version"
test "$(npm view "$pkg@$beta" deprecated)" = "use $version"
npm deprecate "$pkg@$beta" ""
test -z "$(npm view "$pkg@$beta" deprecated)"
npm deprecate "$pkg@$beta" "use $version"

step "abbreviated package documents"
status="$(curl -sS -o "$work/abbrev.json" -D "$work/abbrev.headers" -w '%{http_code}' -H "Authorization: Bearer $PKG_E2E_TOKEN" \
  -H 'Accept: application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*' "$group$escaped")"
test "$status" = 200
grep -qi '^content-type: application/vnd.npm.install-v1+json' "$work/abbrev.headers"
python3 - "$work/abbrev.json" "$version" "$beta" "$group" <<'PY'
import json, sys
doc = json.load(open(sys.argv[1]))
version, beta, group = sys.argv[2], sys.argv[3], sys.argv[4]
assert "readme" not in doc and "time" not in doc, doc.keys()
assert doc["dist-tags"]["latest"] == version, doc["dist-tags"]
v = doc["versions"][version]
assert v["dist"]["tarball"] == group + "@packhouse-e2e/greeter/-/greeter-" + version + ".tgz", v["dist"]
assert v["dist"]["integrity"].startswith("sha512-"), v["dist"]
assert doc["versions"][beta]["deprecated"] == "use " + version
PY

step "resolve internal and public packages through the group with npm and an empty cache"
rm -rf "$npm_config_cache"
(cd "$work/app" && npm install --no-audit "$pkg@$version" is-number@7.0.0)
test "$(cd "$work/app" && node index.js)" = "hello from packhouse, npm"
grep -q "\"resolved\": \"${group}is-number/-/is-number-7.0.0.tgz\"" "$work/app/package-lock.json"

step "npm audit is forwarded upstream"
(cd "$work/app" && npm audit --omit=dev >"$work/audit.log" 2>&1) || { cat "$work/audit.log" >&2; exit 1; }
grep -q 'found 0 vulnerabilities' "$work/audit.log"

step "resolve internal and public packages through the group with pnpm"
mkdir -p "$work/pnpm-app" && cp "$work/app/index.js" "$work/pnpm-app/"
cp "$work/app/package.json" "$work/pnpm-app/package.json"
(cd "$work/pnpm-app" && pnpm add --config.registry="$group" --store-dir "$work/pnpm-store" "$pkg@$version" is-number@7.0.0 >/dev/null)
test "$(cd "$work/pnpm-app" && node index.js)" = "hello from packhouse, npm"
grep -q "$group" "$work/pnpm-app/pnpm-lock.yaml" || grep -q "is-number@7.0.0" "$work/pnpm-app/pnpm-lock.yaml"

step "resolve internal and public packages through the group with yarn fetched through the group"
mkdir -p "$work/yarn-app" && cp "$work/app/index.js" "$work/yarn-app/"
python3 - "$work/yarn-app/package.json" "$pkg" "$version" <<'PY'
import json, sys
json.dump({"name": "yarn-app", "version": "1.0.0", "private": True, "dependencies": {sys.argv[2]: sys.argv[3], "is-number": "7.0.0"}}, open(sys.argv[1], "w"))
PY
cp "$work/npmrc" "$work/yarn-app/.npmrc"
(cd "$work/yarn-app" && npm exec --yes --package=yarn@1.22.22 -- yarn install --non-interactive --cache-folder "$work/yarn-cache" >/dev/null)
test "$(cd "$work/yarn-app" && node index.js)" = "hello from packhouse, npm"
grep -q "resolved \"${group}@packhouse-e2e/greeter/-/greeter-$version.tgz" "$work/yarn-app/yarn.lock"

step "search finds the published package"
npm search --json "$pkg" >"$work/search.json"
python3 -c 'import json,sys; assert any(o["name"] == sys.argv[2] for o in json.load(open(sys.argv[1]))), open(sys.argv[1]).read()' "$work/search.json" "$pkg"

step "unpublishing a version moves it to the recycle bin"
status="$(api "$base/api/v1/components?q=greeter&repository=npm-hosted")"
test "$status" = 200
component="$(json 'next(i["id"] for i in d["items"] if i["name"] == "@packhouse-e2e/greeter")')"
test "$(api "$base/api/v1/components/$component/versions/$beta")" = 200
asset="$(json 'd["assets"][0]["id"]')"
npm unpublish "$pkg@$beta"
has_version "$group$escaped" "$version"
if has_version "$group$escaped" "$beta"; then
  echo "$beta is still listed after unpublishing" >&2
  exit 1
fi
npm dist-tag ls "$pkg" >"$work/tags.txt"
if grep -q '^beta:' "$work/tags.txt"; then
  echo "beta tag still points at the unpublished version" >&2
  exit 1
fi

step "an unpublished version number cannot be published again"
if (cd "$work/lib" && npm pkg set version="$beta" && npm publish --tag beta >"$work/reuse.log" 2>&1); then
  echo "publishing the unpublished $beta again unexpectedly succeeded" >&2
  exit 1
fi
grep -Eq 'E409|EPUBLISHCONFLICT|E400' "$work/reuse.log" || { cat "$work/reuse.log" >&2; exit 1; }

step "an unpublished version can be restored from the recycle bin"
test "$(api -X POST "$base/api/v1/repositories/npm-hosted/assets/$asset/restore")" = 204
has_version "$group$escaped" "$beta"

step "publishing a new name that exists upstream is rejected"
mkdir -p "$work/impostor" && cat >"$work/impostor/package.json" <<JSON
{"name":"left-pad","version":"0.0.1-packhouse.$stamp","description":"impostor"}
JSON
if (cd "$work/impostor" && npm publish --tag packhouse >"$work/upstream-name.log" 2>&1); then
  echo "publishing left-pad unexpectedly succeeded" >&2
  exit 1
fi
grep -Eq 'E409|EPUBLISHCONFLICT|E400|E404' "$work/upstream-name.log" || { cat "$work/upstream-name.log" >&2; exit 1; }
if grep -q 'E409' "$work/upstream-name.log"; then
  grep -q 'register an internal namespace' "$work/upstream-name.log"
fi

step "internal namespaces are not fetched from upstream"
register_namespace "$probe_scope"
test "$(api "$proxy$probe_escaped")" = 404

step "the same-name shield hides upstream versions of a hosted package"
mkdir -p "$work/shadow" && cat >"$work/shadow/package.json" <<JSON
{"name":"$probe","version":"0.0.1-packhouse.$stamp","description":"hosted package shadowing a public name"}
JSON
(cd "$work/shadow" && npm publish --tag packhouse)
delete_namespace "$probe_scope"
test "$(api "$proxy$probe_escaped")" = 200
test "$(versions_of "$group$probe_escaped")" = "0.0.1-packhouse.$stamp"
test "$(api "$group$probe/-/ci-detect-1.0.0.tgz")" = 404
npm unpublish "$probe" --force
test "$(api "$group$probe/-/ci-detect-1.0.0.tgz")" = 200
has_version "$group$probe_escaped" 1.0.0

echo "npm e2e passed"
