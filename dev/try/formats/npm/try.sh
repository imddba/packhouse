#!/usr/bin/env bash
set -euo pipefail

: "${PKG_URL:?}" "${PKG_TOKEN:?}" "${COUNT:?}" "${VERSIONS:?}" "${PUBLIC:?}" "${TRY_OUT:?}" "${TRY_CACHE:?}"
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

exists() {
  local name="$1" v="$2" code
  code="$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $PKG_TOKEN" "$publish_registry${name/\//%2f}/$v")"
  case "$code" in
    200) return 0 ;;
    404 | 410) return 1 ;;
    *) echo "checking $name@$v: status $code" >&2; exit 1 ;;
  esac
}

echo "-- checking $((COUNT * VERSIONS)) package version(s) in $hosted"
uploaded=0
skipped=0
last=$((VERSIONS - 1))
for ((j = 0; j < VERSIONS; j++)); do
  v="1.0.$j"
  for ((i = 1; i <= COUNT; i++)); do
    p="$(pkg "$i")"
    name="$scope/$p"
    if exists "$name" "$v"; then
      skipped=$((skipped + 1))
      continue
    fi
    dir="$work/publish/$p-$v"
    mkdir -p "$dir"
    printf '{\n  "name": "%s",\n  "version": "%s",\n  "main": "index.js",\n  "license": "UNLICENSED"\n}\n' "$name" "$v" >"$dir/package.json"
    printf 'module.exports = () => "%s %s";\n' "$name" "$v" >"$dir/index.js"
    tag=()
    [ "$j" -lt "$last" ] && tag=(--tag try-older)
    echo "-- publishing $name@$v"
    (cd "$dir" && npm publish --registry "$publish_registry" "${tag[@]}" >/dev/null)
    uploaded=$((uploaded + 1))
  done
done
echo "-- published $uploaded, skipped $skipped existing package version(s)"

latest="1.0.$last"
app="$work/app"
mkdir -p "$app"
{
  printf '{\n  "name": "try-app",\n  "version": "1.0.0",\n  "private": true,\n  "dependencies": {\n'
  for ((i = 1; i <= COUNT; i++)); do
    sep=","
    [ "$i" -eq "$COUNT" ] && [ "$PUBLIC" != 1 ] && sep=""
    printf '    "%s/%s": "%s"%s\n' "$scope" "$(pkg "$i")" "$latest" "$sep"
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

echo "-- installing an application that depends on $COUNT package(s) at $latest through $group with an empty npm cache"
if [ "$PUBLIC" = 1 ]; then
  echo "-- it also needs is-number from the public registry: on first use Packhouse fetches it through npm-proxy, which is slow or times out when registry.npmjs.org is unreachable (use PUBLIC=0, or point npm-proxy at a reachable mirror such as https://registry.npmmirror.com)"
fi
export npm_config_cache="$work/install-cache"
(cd "$app" && npm install --registry "$registry" >/dev/null)
output="$(cd "$app" && node index.js)"
internal_lines="$(grep -c "^$scope/lib[0-9]* $latest\$" <<<"$output" || true)"
app_status=ok
if [ "$internal_lines" -ne "$COUNT" ]; then
  echo "application printed $internal_lines of $COUNT package greetings" >&2
  app_status=failed
fi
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
echo "-- application ran: $internal_lines internal package(s), $downloaded tarball(s) downloaded"

echo "$COUNT $uploaded $skipped $downloaded $app_status" >"$TRY_OUT"
[ "$app_status" = ok ]
