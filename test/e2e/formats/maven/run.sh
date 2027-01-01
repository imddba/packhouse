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
cp -R "$here/fixtures/." "$work/"
m2="$work/m2"
release="1.0.$(date +%s)"
snapshot="2.0.$(date +%s)-SNAPSHOT"
mvn_run() {
  mvn -B -q -s "$work/settings.xml" -Dmaven.repo.local="$m2" \
    -Dpackhouse.url="$base/repository/maven-public/" \
    -Dpackhouse.snapshots.url="$base/repository/maven-snapshots/" "$@"
}

step() { echo "-- $*"; }

api() {
  curl -sS -o "$work/api.out" -w '%{http_code}' -H "Authorization: Bearer $PKG_TOKEN" -H 'Content-Type: application/json' "$@"
}

register_namespace() {
  local status
  status="$(api -X POST "$base/api/v1/namespaces" -d "{\"format\":\"maven\",\"prefix\":\"$1\",\"owner_group\":\"$2\"}")"
  case "$status" in
    201 | 409) ;;
    *) echo "register namespace $1: status $status: $(cat "$work/api.out")" >&2; exit 1 ;;
  esac
}

namespace_id() {
  api "$base/api/v1/namespaces?format=maven" >/dev/null
  python3 -c 'import json,sys; print(next(n["id"] for n in json.load(open(sys.argv[1]))["items"] if n["prefix"] == sys.argv[2]))' "$work/api.out" "$1"
}

admin_group="$(api "$base/api/v1/session" >/dev/null; python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["groups"][0])' "$work/api.out" 2>/dev/null || true)"
admin_group="${admin_group:-pkg-admins}"

step "register internal namespace com.company"
register_namespace com.company "$admin_group"

step "deploy release $release through group"
(cd "$work/lib" && mvn_run -Drevision="$release" deploy)

step "redeploy of $release is rejected"
if (cd "$work/lib" && mvn_run -Drevision="$release" deploy >"$work/redeploy.log" 2>&1); then
  echo "redeploy unexpectedly succeeded" >&2
  exit 1
fi
grep -q '409' "$work/redeploy.log" || { cat "$work/redeploy.log" >&2; exit 1; }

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
grep -q "\"latest_version\"" <<<"$(curl -fsS -H "Authorization: Bearer $PKG_TOKEN" "$base/api/v1/components?q=demo-lib")"
grep -q "<version>$release</version>" <<<"$(curl -fsS -H "Authorization: Bearer $PKG_TOKEN" "$base/repository/maven-public/com/company/demo/demo-lib/maven-metadata.xml")"

step "publishing a new name that exists upstream is rejected"
printf 'packhouse e2e' >"$work/fake.jar"
if mvn -B -s "$work/settings.xml" -Dmaven.repo.local="$m2" deploy:deploy-file \
  -Dfile="$work/fake.jar" -DgroupId=org.apache.commons -DartifactId=commons-lang3 -Dversion=0.0.1-packhouse \
  -Dpackaging=jar -DgeneratePom=true -DrepositoryId=packhouse -Durl="$base/repository/maven-releases/" \
  >"$work/upstream-name.log" 2>&1; then
  echo "deploying commons-lang3 unexpectedly succeeded" >&2
  exit 1
fi
grep -q '409' "$work/upstream-name.log" || { cat "$work/upstream-name.log" >&2; exit 1; }
status="$(api -X PUT --data-binary @"$work/fake.jar" "$base/repository/maven-releases/org/apache/commons/commons-lang3/0.0.1-packhouse/commons-lang3-0.0.1-packhouse.jar")"
test "$status" = 409
grep -q 'register an internal namespace' "$work/api.out"

step "internal namespaces are not fetched from upstream"
probe="$base/repository/maven-central/ch/qos/reload4j/reload4j/maven-metadata.xml"
register_namespace ch.qos.reload4j "$admin_group"
status="$(api "$probe")"
test "$status" = 404
id="$(namespace_id ch.qos.reload4j)"
status="$(api -X DELETE "$base/api/v1/namespaces/$id")"
test "$status" = 204
status="$(api "$probe")"
test "$status" = 200

echo "maven e2e passed"
