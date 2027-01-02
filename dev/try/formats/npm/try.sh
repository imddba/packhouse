#!/usr/bin/env bash
set -euo pipefail

: "${PKG_URL:?}" "${PKG_TOKEN:?}" "${COUNT:?}" "${PUBLIC:?}" "${TRY_OUT:?}" "${TRY_CACHE:?}" "${TRY_LIB:?}"
# shellcheck source=dev/try/lib/readme.sh
. "$TRY_LIB/readme.sh"
command -v npm >/dev/null || { echo "npm is not installed" >&2; exit 1; }
command -v node >/dev/null || { echo "node is not installed" >&2; exit 1; }

hosted="${TRY_NPM_HOSTED:-npm-hosted}"
group="${TRY_NPM_GROUP:-npm-group}"
scope=@example-try

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

registry="$PKG_URL/repository/$group/"
publish_registry="$PKG_URL/repository/$hosted/"
{
  printf 'registry=%s\n' "$registry"
  for r in "$registry" "$publish_registry"; do
    printf '%s:_authToken=%s\n' "$(sed -E 's#^https?:##' <<<"$r")" "$PKG_TOKEN"
  done
  printf 'replace-registry-host=always\n'
  printf 'fund=false\naudit=false\nupdate-notifier=false\nloglevel=warn\n'
} >"$work/npmrc"
chmod 600 "$work/npmrc"
export npm_config_userconfig="$work/npmrc" npm_config_cache="$work/publish-cache" NO_UPDATE_NOTIFIER=1

pkg() { printf 'lib%03d' "$1"; }

next_patch() { awk -F. '{ printf "%d.%d.%d\n", $1, $2, $3 + 1 }' <<<"$1"; }

latest_version() {
  local name="$1" code
  code="$(curl -sS --max-time 30 -o "$work/packument.json" -w '%{http_code}' -H "Authorization: Bearer $PKG_TOKEN" "$publish_registry${name/\//%2f}")"
  case "$code" in
    200) node -e 'const d = require(process.argv[1]); console.log((d["dist-tags"] || {}).latest || "")' "$work/packument.json" ;;
    404 | 410) ;;
    *) echo "reading $name: status $code" >&2; exit 1 ;;
  esac
}

write_manifest() {
  local p="$1" name="$2" v="$3"
  cat <<EOF
{
  "name": "$name",
  "version": "$v",
  "description": "$(try_description "$name" "$v")",
  "keywords": ["packhouse", "make-try", "sample"],
  "author": "Packhouse make try",
  "license": "MIT",
  "homepage": "https://example.com/packhouse-try/$p",
  "repository": {
    "type": "git",
    "url": "git+https://github.com/example/packhouse-try.git",
    "directory": "packages/$p"
  },
EOF
  if [ "$PUBLIC" = 1 ]; then
    printf '  "peerDependencies": { "is-number": "^7.0.0" },\n'
    printf '  "peerDependenciesMeta": { "is-number": { "optional": true } },\n'
  fi
  printf '  "main": "index.js"\n}\n'
}

publish() {
  local i="$1" v="$2" p name dir
  p="$(pkg "$i")"
  name="$scope/$p"
  dir="$work/publish/$p-$v"
  mkdir -p "$dir"
  write_manifest "$p" "$name" "$v" >"$dir/package.json"
  try_readme "$dir/README.md" "$name" "$v" sh "npm install $name@$v"
  printf 'module.exports = () => "%s %s";\n' "$name" "$v" >"$dir/index.js"
  echo "-- publishing $name@$v"
  (cd "$dir" && npm publish --registry "$publish_registry" >/dev/null)
  published=$((published + 1))
}

echo "-- checking $COUNT package(s) in $hosted"
current=()
published=0
skipped=0
for ((i = 1; i <= COUNT; i++)); do
  v="$(latest_version "$scope/$(pkg "$i")")"
  if [ -n "$v" ]; then
    skipped=$((skipped + 1))
  else
    v=1.0.0
    publish "$i" "$v"
  fi
  current[i]="$v"
done
echo "-- published $published new package(s) at 1.0.0, $skipped already existed"

app="$work/app"
mkdir -p "$app"
{
  printf '{\n  "name": "try-app",\n  "version": "1.0.0",\n  "private": true,\n  "dependencies": {\n'
  for ((i = 1; i <= COUNT; i++)); do
    sep=","
    [ "$i" -eq "$COUNT" ] && [ "$PUBLIC" != 1 ] && sep=""
    printf '    "%s/%s": "%s"%s\n' "$scope" "$(pkg "$i")" "${current[i]}" "$sep"
  done
  [ "$PUBLIC" = 1 ] && printf '    "is-number": "7.0.0"\n'
  printf '  }\n}\n'
} >"$app/package.json"
{
  for ((i = 1; i <= COUNT; i++)); do
    printf 'console.log(require("%s/%s")());\n' "$scope" "$(pkg "$i")"
  done
  [ "$PUBLIC" = 1 ] && printf 'if (require("is-number")(5)) console.log("public dependency resolved");\n'
} >"$app/index.js"

app_status=ok
run_app() {
  local phase="$1" ok=0 i line output downloaded foreign
  shift
  local expected=("$@")
  output="$(cd "$app" && node index.js)"
  for ((i = 1; i <= COUNT; i++)); do
    line="$scope/$(pkg "$i") ${expected[i - 1]}"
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
  read -r downloaded foreign < <(cd "$app" && node -e '
const lock = require("./package-lock.json");
const resolved = Object.values(lock.packages).map((p) => p.resolved).filter(Boolean);
const group = new URL(process.argv[1]).pathname;
console.log(resolved.length, resolved.filter((r) => !new URL(r).pathname.startsWith(group)).length);
' "$registry")
  if [ "$foreign" -ne 0 ]; then
    echo "$foreign package(s) were resolved from outside the $group repository" >&2
    app_status=failed
  fi
  echo "-- application ran after it was $phase: $ok of $COUNT package(s) at the expected version"
}

echo "-- installing an application pinned to the current versions through $group with an empty npm cache"
if [ "$PUBLIC" = 1 ]; then
  echo "-- it also needs is-number from the public registry: on first use Packhouse fetches it through npm-proxy, which is slow or times out when registry.npmjs.org is unreachable (use PUBLIC=0, or point npm-proxy at a reachable mirror such as https://registry.npmmirror.com)"
fi
export npm_config_cache="$work/install-cache"
(cd "$app" && npm install --registry "$registry" >/dev/null)
run_app installed "${current[@]}"

target=()
for ((i = 1; i <= COUNT; i++)); do
  target[i]="$(next_patch "${current[i]}")"
  publish "$i" "${target[i]}"
done

echo "-- upgrading the application with npm install <package>@latest"
upgrades=()
for ((i = 1; i <= COUNT; i++)); do
  upgrades+=("$scope/$(pkg "$i")@latest")
  echo "   $scope/$(pkg "$i") ${current[i]} -> ${target[i]}"
done
(cd "$app" && npm install --registry "$registry" --prefer-online "${upgrades[@]}" >/dev/null)
run_app upgraded "${target[@]}"

downloaded="$(cd "$app" && node -e 'const l = require("./package-lock.json"); console.log(Object.values(l.packages).filter((p) => p.resolved).length)')"
echo "$COUNT $published $skipped ${current[1]}->${target[1]} $downloaded $app_status" >"$TRY_OUT"
[ "$app_status" = ok ]
