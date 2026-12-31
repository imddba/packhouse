#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
base="${PKG_E2E_URL:-http://localhost:8080}"
: "${PKG_E2E_TOKEN:?PKG_E2E_TOKEN must hold a token with write access to maven-releases and maven-snapshots}"
command -v mvn >/dev/null || { echo "mvn is not installed" >&2; exit 1; }

export PKG_TOKEN="$PKG_E2E_TOKEN"
export PKG_MAVEN_URL="$base/repository/maven-public/"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp -r "$here/fixtures/." "$work/"
m2="$work/m2"
release="1.0.$(date +%s)"
snapshot="2.0.$(date +%s)-SNAPSHOT"
mvn_run() {
  mvn -B -q -s "$work/settings.xml" -Dmaven.repo.local="$m2" \
    -Dpackhouse.url="$base/repository/maven-public/" \
    -Dpackhouse.snapshots.url="$base/repository/maven-snapshots/" "$@"
}

step() { echo "-- $*"; }

step "deploy release $release through group"
(cd "$work/lib" && mvn_run -Drevision="$release" deploy)

step "redeploy of $release is rejected"
if (cd "$work/lib" && mvn_run -Drevision="$release" deploy >"$work/redeploy.log" 2>&1); then
  echo "redeploy unexpectedly succeeded" >&2
  exit 1
fi
grep -q '409' "$work/redeploy.log"

step "deploy snapshot $snapshot twice"
(cd "$work/lib" && mvn_run -Drevision="$snapshot" deploy)
(cd "$work/lib" && mvn_run -Drevision="$snapshot" deploy)
meta="$(curl -fsS -H "Authorization: Bearer $PKG_TOKEN" "$base/repository/maven-public/com/company/demo/demo-lib/$snapshot/maven-metadata.xml")"
grep -q '<buildNumber>2</buildNumber>' <<<"$meta"

step "resolve internal and public dependencies through group with an empty local repository"
rm -rf "$m2"
(cd "$work/app" && mvn_run -Ddemo.lib.version="$release" package)
test -f "$m2/com/company/demo/demo-lib/$release/demo-lib-$release.jar"
test -d "$m2/org/apache/commons/commons-lang3/3.17.0"

step "search finds the deployed component"
curl -fsS -H "Authorization: Bearer $PKG_TOKEN" "$base/api/v1/components?q=demo-lib" | grep -q "\"latest_version\""
curl -fsS -H "Authorization: Bearer $PKG_TOKEN" "$base/repository/maven-public/com/company/demo/demo-lib/maven-metadata.xml" | grep -q "<version>$release</version>"

echo "maven e2e passed"
