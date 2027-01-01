#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
# shellcheck source=SCRIPTDIR/../e2e/lib.sh
. "$root/test/e2e/lib.sh"

db="${DB:-postgres}"
e2e_setup_path "$root"
bin="${PKG_E2E_BIN:-$root/bin/packhouse}"
[ -x "$bin" ] || e2e_fail "$bin not found; run make build first"
bin="$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")"
command -v python3 >/dev/null || e2e_fail "python3 is needed"
command -v curl >/dev/null || e2e_fail "curl is needed"

nexus_image="${NEXUS_IMAGE:-sonatype/nexus3:3.99.3}"
nexus_url="${NEXUS_URL:-}"
nexus_user="${NEXUS_USER:-admin}"
nexus_password="${NEXUS_PASSWORD:-nexus-e2e-password}"
nexus_heap="${NEXUS_HEAP:-1200m}"
nexus_start_timeout="${NEXUS_START_TIMEOUT:-480}"
job_timeout="${NEXUS_JOB_TIMEOUT:-600}"
nexus_container=""

stamp="$(date +%s)$$"
run_id="$(od -An -N3 -tx1 /dev/urandom | tr -d ' \n')"
name="pkg_nexus_$stamp"
prefix="nx$stamp-"
port="$(e2e_free_port)"
url="http://localhost:$port"
work="$(mktemp -d)"
logs="${E2E_LOG_DIR:-$root/.cache/e2e}"
mkdir -p "$logs"
log="$logs/nexus-packhouse-$db.log"
trace="$logs/nexus-requests-$db.log"
report="$logs/nexus-report-$db"
: >"$log"
: >"$trace"
rm -rf "$report"
mkdir -p "$report"

mvn_repo="mig-$run_id-maven-hosted"
mvn_created="mig-$run_id-maven-created"
mvn_proxy="mig-$run_id-maven-proxy"
mvn_group="mig-$run_id-maven-group"
npm_repo="mig-$run_id-npm-hosted"
proxy_remote="https://repo1.maven.org/maven2/"
group_id="com.example.nxmig$run_id"
group_path="${group_id//.//}"
npm_plain="nxmig-alpha-$run_id"
npm_scoped="@nxmig$run_id/beta"
manifest="$work/manifest"
: >"$manifest"
token=""

step() { echo "== $*"; }
warn() { echo "warning: $*" >&2; }
helper() { python3 "$here/check.py" "$@"; }

cleanup() {
  local status=$?
  e2e_stop
  if [ -n "$nexus_container" ]; then
    docker logs "$nexus_container" >"$logs/nexus-container.log" 2>&1 || true
    if [ "${NEXUS_KEEP:-0}" = 1 ]; then
      echo "keeping the Nexus container $nexus_container at $nexus_url (user $nexus_user, password $nexus_password)"
    else
      docker rm -f "$nexus_container" >/dev/null 2>&1 || true
    fi
  fi
  [ "${E2E_KEEP:-0}" = 1 ] || e2e_drop_database "$db" "$name"
  if [ "$status" != 0 ]; then
    echo "== failed; last Packhouse log lines ($log):" >&2
    tail -n 40 "$log" >&2 || true
    echo "== requests: $trace, reports: $report" >&2
  fi
  rm -rf "$work"
}
trap cleanup EXIT

traced() {
  local label="$1" status="$2" body="$3"
  {
    printf '%s %s -> %s\n' "$(date -u +%H:%M:%S)" "$label" "$status"
    if [ -s "$body" ]; then
      head -c 4000 "$body"
      echo
    fi
  } >>"$trace"
}

nx() {
  local method="$1" path="$2" status
  shift 2
  status="$(curl -sS -o "$work/nx.out" -w '%{http_code}' -u "$nexus_user:$nexus_password" -X "$method" "$@" "$nexus_url$path" || true)"
  traced "nexus $method $path" "$status" "$work/nx.out"
  printf '%s' "$status"
}

nx_expect() {
  local want="$1" method="$2" path="$3" got
  shift 3
  got="$(nx "$method" "$path" "$@")"
  [[ " $want " == *" $got "* ]] || e2e_fail "nexus $method $path: expected $want, got $got: $(head -c 600 "$work/nx.out")"
}

api() {
  local method="$1" path="$2" body="${3:-}" status
  local args=(-H "Authorization: Bearer $token")
  [ -z "$body" ] || args+=(-H 'Content-Type: application/json' --data-binary "$body")
  status="$(curl -sS -o "$work/api.out" -w '%{http_code}' -X "$method" "${args[@]}" "$url/api/v1$path" || true)"
  traced "packhouse $method /api/v1$path" "$status" "$work/api.out"
  printf '%s' "$status"
}

api_expect() {
  local want="$1" method="$2" path="$3" body="${4:-}" got
  got="$(api "$method" "$path" "$body")"
  [ "$got" = "$want" ] || e2e_fail "$method /api/v1$path: expected $want, got $got: $(head -c 600 "$work/api.out")"
}

ph_get() {
  local repo="$1" path="$2" out="$3" status
  shift 3
  status="$(curl -sS -o "$out" -w '%{http_code}' -H "Authorization: Bearer $token" "$@" "$url/repository/$repo/$path" || true)"
  traced "packhouse GET /repository/$repo/$path" "$status" /dev/null
  printf '%s' "$status"
}

sums() {
  helper sha "$1"
}

record() {
  local repo="$1" path="$2" file="$3" kind="$4" s
  s="$(sums "$file")"
  printf '%s %s %s %s\n' "$repo" "$path" "$s" "$kind" >>"$manifest"
}

wait_nexus() {
  local limit="$1" started elapsed status last=0
  started="$(date +%s)"
  while :; do
    status="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$nexus_url/service/rest/v1/status/writable" || true)"
    [ "$status" = 200 ] && break
    elapsed=$(($(date +%s) - started))
    if [ -n "$nexus_container" ] && [ "$(docker inspect -f '{{.State.Running}}' "$nexus_container" 2>/dev/null)" != true ]; then
      docker logs --tail 200 "$nexus_container" >&2 || true
      e2e_fail "the Nexus container exited during startup"
    fi
    if [ "$elapsed" -ge "$limit" ]; then
      [ -z "$nexus_container" ] || docker logs --tail 200 "$nexus_container" >&2 || true
      e2e_fail "Nexus at $nexus_url was not writable after ${limit}s (last status $status)"
    fi
    if [ $((elapsed - last)) -ge 30 ]; then
      echo "   waiting for Nexus: ${elapsed}s, status/writable returns $status"
      last="$elapsed"
    fi
    sleep 5
  done
  echo "   Nexus is writable after $(($(date +%s) - started))s"
}

nexus_admin_works() {
  [ "$(nx GET /service/rest/v1/security/users?userId="$nexus_user")" = 200 ]
}

set_nexus_password() {
  local initial="" i status
  nexus_admin_works && return
  [ -n "$nexus_container" ] || e2e_fail "user $nexus_user with the password from NEXUS_PASSWORD cannot use $nexus_url"
  for i in $(seq 1 30); do
    initial="$(docker exec "$nexus_container" cat /nexus-data/admin.password 2>/dev/null || true)"
    [ -n "$initial" ] && break
    sleep 2
  done
  [ -n "$initial" ] || e2e_fail "the container has no /nexus-data/admin.password after $i attempts"
  status="$(curl -sS -o "$work/nx.out" -w '%{http_code}' -u "$nexus_user:$initial" -X PUT -H 'Content-Type: text/plain' \
    --data-binary "$nexus_password" "$nexus_url/service/rest/v1/security/users/$nexus_user/change-password" || true)"
  traced "nexus PUT change-password" "$status" "$work/nx.out"
  [ "$status" = 204 ] || e2e_fail "changing the Nexus admin password returned $status: $(head -c 600 "$work/nx.out")"
  nexus_admin_works || e2e_fail "the changed Nexus admin password does not work"
}

accept_eula() {
  local status
  status="$(nx GET /service/rest/v1/system/eula)"
  case "$status" in
    200) ;;
    404 | 405)
      echo "   no EULA endpoint (status $status); Nexus older than 3.77 or not Community Edition"
      return
      ;;
    *) e2e_fail "GET /service/rest/v1/system/eula returned $status: $(head -c 600 "$work/nx.out")" ;;
  esac
  if [ "$(helper field "$work/nx.out" 'd.get("accepted", False)')" = true ]; then
    echo "   EULA already accepted"
    return
  fi
  helper eula "$work/nx.out" >"$work/eula.json"
  nx_expect "200 204" POST /service/rest/v1/system/eula -H 'Content-Type: application/json' --data-binary "@$work/eula.json"
  nx_expect 200 GET /service/rest/v1/system/eula
  [ "$(helper field "$work/nx.out" 'd.get("accepted", False)')" = true ] || e2e_fail "the Nexus EULA is still not accepted"
  echo "   EULA accepted"
}

start_nexus() {
  if [ -n "$nexus_url" ]; then
    nexus_url="${nexus_url%/}"
    step "using the running Nexus at $nexus_url"
    wait_nexus 60
  else
    command -v docker >/dev/null || e2e_fail "docker is needed to start Nexus; set NEXUS_URL and NEXUS_PASSWORD to use a running one"
    local nexus_port
    nexus_port="$(e2e_free_port)"
    nexus_container="packhouse-nexus-$stamp"
    step "starting $nexus_image as $nexus_container on port $nexus_port"
    docker pull -q "$nexus_image" >/dev/null || e2e_fail "cannot pull $nexus_image"
    docker run -d --name "$nexus_container" -p "127.0.0.1:$nexus_port:8081" \
      -e INSTALL4J_ADD_VM_PARAMS="-Xms$nexus_heap -Xmx$nexus_heap -XX:MaxDirectMemorySize=1g -Djava.util.prefs.userRoot=/nexus-data/javaprefs" \
      "$nexus_image" >/dev/null || e2e_fail "docker run $nexus_image failed"
    nexus_url="http://127.0.0.1:$nexus_port"
    wait_nexus "$nexus_start_timeout"
  fi
  set_nexus_password
  accept_eula
  nx_expect 200 GET /service/rest/v1/status
  echo "   server: $(curl -sSI "$nexus_url/service/rest/v1/status" 2>/dev/null | tr -d '\r' | awk -F': ' 'tolower($1) == "server" { print $2 }')"
}

create_nexus_repositories() {
  step "creating Nexus repositories $mvn_repo, $mvn_created, $mvn_proxy, $mvn_group and $npm_repo"
  local storage='"blobStoreName":"default","strictContentTypeValidation":true'
  nx_expect 201 POST /service/rest/v1/repositories/maven/hosted -H 'Content-Type: application/json' --data-binary \
    "{\"name\":\"$mvn_repo\",\"online\":true,\"storage\":{$storage,\"writePolicy\":\"allow_once\"},\"maven\":{\"versionPolicy\":\"RELEASE\",\"layoutPolicy\":\"STRICT\",\"contentDisposition\":\"INLINE\"}}"
  nx_expect 201 POST /service/rest/v1/repositories/maven/hosted -H 'Content-Type: application/json' --data-binary \
    "{\"name\":\"$mvn_created\",\"online\":true,\"storage\":{$storage,\"writePolicy\":\"allow\"},\"maven\":{\"versionPolicy\":\"MIXED\",\"layoutPolicy\":\"STRICT\",\"contentDisposition\":\"INLINE\"}}"
  nx_expect 201 POST /service/rest/v1/repositories/maven/proxy -H 'Content-Type: application/json' --data-binary \
    "{\"name\":\"$mvn_proxy\",\"online\":true,\"storage\":{$storage},\"proxy\":{\"remoteUrl\":\"$proxy_remote\",\"contentMaxAge\":-1,\"metadataMaxAge\":1440},\"negativeCache\":{\"enabled\":true,\"timeToLive\":1440},\"httpClient\":{\"blocked\":false,\"autoBlock\":true},\"maven\":{\"versionPolicy\":\"RELEASE\",\"layoutPolicy\":\"PERMISSIVE\",\"contentDisposition\":\"INLINE\"}}"
  nx_expect 201 POST /service/rest/v1/repositories/maven/group -H 'Content-Type: application/json' --data-binary \
    "{\"name\":\"$mvn_group\",\"online\":true,\"storage\":{$storage},\"group\":{\"memberNames\":[\"$mvn_repo\",\"$mvn_proxy\"]}}"
  nx_expect 201 POST /service/rest/v1/repositories/npm/hosted -H 'Content-Type: application/json' --data-binary \
    "{\"name\":\"$npm_repo\",\"online\":true,\"storage\":{$storage,\"writePolicy\":\"allow_once\"}}"
}

make_pom() {
  local artifact="$1" version="$2" out="$3"
  cat >"$out" <<POM
<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="http://maven.apache.org/POM/4.0.0 https://maven.apache.org/xsd/maven-4.0.0.xsd">
  <modelVersion>4.0.0</modelVersion>
  <groupId>$group_id</groupId>
  <artifactId>$artifact</artifactId>
  <version>$version</version>
  <packaging>jar</packaging>
  <description>Nexus migration test $run_id</description>
</project>
POM
}

maven_files() {
  local artifact="$1" version="$2"
  local dir="$work/maven/$artifact/$version"
  mkdir -p "$dir"
  helper jar "$dir/$artifact-$version.jar" "$group_id:$artifact:$version $run_id"
  make_pom "$artifact" "$version" "$dir/$artifact-$version.pom"
  printf '%s' "$dir"
}

put_maven() {
  local repo="$1" artifact="$2" version="$3" dir ext path
  dir="$(maven_files "$artifact" "$version")"
  for ext in jar pom; do
    path="$group_path/$artifact/$version/$artifact-$version.$ext"
    nx_expect "200 201 204" PUT "/repository/$repo/$path" -T "$dir/$artifact-$version.$ext"
    record "$repo" "$path" "$dir/$artifact-$version.$ext" file
  done
}

put_maven_metadata() {
  local repo="$1" artifact="$2" versions="$3" latest out path v
  latest="${versions##* }"
  out="$work/maven/$artifact/maven-metadata.xml"
  {
    printf '<?xml version="1.0" encoding="UTF-8"?>\n<metadata>\n  <groupId>%s</groupId>\n  <artifactId>%s</artifactId>\n' "$group_id" "$artifact"
    printf '  <versioning>\n    <latest>%s</latest>\n    <release>%s</release>\n    <versions>\n' "$latest" "$latest"
    for v in $versions; do printf '      <version>%s</version>\n' "$v"; done
    printf '    </versions>\n    <lastUpdated>%s</lastUpdated>\n  </versioning>\n</metadata>\n' "$(date -u +%Y%m%d%H%M%S)"
  } >"$out"
  path="$group_path/$artifact/maven-metadata.xml"
  nx_expect "200 201 204" PUT "/repository/$repo/$path" -T "$out"
  record "$repo" "$path" "$out" meta
}

npm_tarball_path() {
  local pkg="$1" version="$2"
  printf '%s/-/%s-%s.tgz' "$pkg" "${pkg##*/}" "$version"
}

npm_doc_path() {
  local pkg="$1"
  printf '%s' "${pkg/\//%2f}"
}

put_npm() {
  local pkg="$1" version="$2" dir tgz
  dir="$work/npm/${pkg//\//_}-$version"
  mkdir -p "$dir/package"
  cat >"$dir/package/package.json" <<JSON
{
  "name": "$pkg",
  "version": "$version",
  "description": "Nexus migration test $run_id",
  "main": "index.js",
  "license": "MIT"
}
JSON
  printf 'module.exports = "%s@%s";\n' "$pkg" "$version" >"$dir/package/index.js"
  printf '# %s\n\nVersion %s of the Nexus migration test package.\n' "$pkg" "$version" >"$dir/package/README.md"
  tgz="$dir/${pkg##*/}-$version.tgz"
  tar czf "$tgz" -C "$dir" package
  nx_expect "200 201 204" POST "/service/rest/v1/components?repository=$npm_repo" -F "npm.asset=@$tgz;type=application/x-compressed"
  record "$npm_repo" "$(npm_tarball_path "$pkg" "$version")" "$tgz" file
}

add_nexus_dist_tag() {
  local pkg="$1" tag="$2" version="$3" status
  status="$(nx PUT "/repository/$npm_repo/-/package/$(npm_doc_path "$pkg")/dist-tags/$tag" -H 'Content-Type: application/json' --data-binary "\"$version\"")"
  case "$status" in
    200 | 201 | 204) echo "   dist-tag $tag -> $version on $pkg" ;;
    *) warn "Nexus refused npm dist-tag add for $pkg ($status); the dist-tag check only compares what Nexus reports" ;;
  esac
}

snapshot_packuments() {
  local pkg file listed v
  for pkg in "$npm_plain" "$npm_scoped"; do
    file="$report/nexus-packument-${pkg//[@\/]/_}.json"
    nx_expect 200 GET "/repository/$npm_repo/$(npm_doc_path "$pkg")" -H 'Accept: application/json'
    cp "$work/nx.out" "$file"
    listed="$(helper packument "$file")"
    for v in 1.0.0 2.0.0; do
      grep -q "^version	$v	" <<<"$listed" || e2e_fail "Nexus does not list $pkg $v: $(head -c 400 "$file")"
    done
    echo "   Nexus $pkg: $(grep '^tag' <<<"$listed" | cut -f2,3 | tr '\t\n' '= ' || true)"
  done
}

nexus_asset_list() {
  local repo="$1"
  NX_URL="$nexus_url" NX_USER="$nexus_user" NX_PASS="$nexus_password" helper nexus-assets "$repo"
}

check_nexus_checksums() {
  local repo path sha1 sha256 kind listed
  step "checking that Nexus lists every uploaded file with our SHA-1 and SHA-256"
  for repo in "$mvn_repo" "$mvn_created" "$npm_repo"; do
    nexus_asset_list "$repo" >"$report/nexus-assets-$repo.tsv" || e2e_fail "listing the Nexus assets of $repo failed"
    echo "   $repo: $(wc -l <"$report/nexus-assets-$repo.tsv") assets"
  done
  while read -r repo path sha1 sha256 kind <&3; do
    [ "$kind" = file ] || continue
    listed="$(awk -F '\t' -v p="$path" '$1 == p { print $2, $3 }' "$report/nexus-assets-$repo.tsv")"
    [ -n "$listed" ] || e2e_fail "Nexus does not list $repo/$path; listed: $(cut -f1 "$report/nexus-assets-$repo.tsv" | paste -sd' ' -)"
    [ "$listed" = "$sha1 $sha256" ] || e2e_fail "Nexus reports checksums $listed for $repo/$path, uploaded $sha1 $sha256"
  done 3<"$manifest"
}

seed_nexus() {
  create_nexus_repositories
  step "uploading Maven artifacts to $mvn_repo and $mvn_created"
  local a v
  for a in alpha beta; do
    for v in 1.0.0 2.0.0; do put_maven "$mvn_repo" "$a" "$v"; done
    put_maven_metadata "$mvn_repo" "$a" "1.0.0 2.0.0"
  done
  for v in 1.0.0 1.1.0; do put_maven "$mvn_created" delta "$v"; done
  step "uploading npm packages $npm_plain and $npm_scoped to $npm_repo"
  for a in "$npm_plain" "$npm_scoped"; do
    for v in 1.0.0 2.0.0; do put_npm "$a" "$v"; done
  done
  add_nexus_dist_tag "$npm_scoped" legacy 1.0.0
  snapshot_packuments
  check_nexus_checksums
}

start_packhouse() {
  step "packhouse $("$bin" --version | awk '{ print $3, $4 }') on $db at $url (log: $log)"
  e2e_create_database "$db" "$name"
  e2e_write_config "$work/packhouse.yaml" "$db" "$name" "$port" "$prefix"
  printf 'migration:\n  interval: 1s\n' >>"$work/packhouse.yaml"
  e2e_prepare "$bin" "$work/packhouse.yaml" >>"$log" 2>&1 || e2e_fail "migrate or bootstrap failed; see $log"
  e2e_start "$bin" "$work/packhouse.yaml" "$log" "$url"
  token="$(e2e_admin_token "$url" "$work")"
  [ -n "$token" ] || e2e_fail "no admin token"
}

nexus_source_json() {
  printf '{"url":"%s","username":"%s","password":"%s"}' "$nexus_url" "$nexus_user" "$nexus_password"
}

set_state() {
  local repo="$1" state="$2" line
  api_expect 200 PUT "/repositories/$repo/migration" "{\"state\":\"$state\",\"nexus\":$(nexus_source_json)}"
  line="$(helper repository "$work/api.out")"
  [ "$(cut -f3 <<<"$line")" = "$state" ] || e2e_fail "$repo reports state $(cut -f3 <<<"$line") after switching to $state"
  [ "$(cut -f10 <<<"$line")" = true ] || e2e_fail "$repo does not report a stored Nexus password: $line"
  echo "   $repo is now $state"
}

expect_file() {
  local repo="$1" path="$2" sha1="$3" sha256="$4" out="$work/download" i status got=""
  for i in $(seq 1 15); do
    status="$(ph_get "$repo" "$path" "$out")"
    if [ "$status" = 200 ]; then
      got="$(sums "$out")"
      [ "$got" = "$sha1 $sha256" ] && return 0
    fi
    sleep 1
  done
  e2e_fail "GET /repository/$repo/$path: status $status, checksums ${got:-none}, want $sha1 $sha256 (attempt $i)"
}

expect_missing() {
  local repo="$1" path="$2" i status
  for i in $(seq 1 15); do
    status="$(ph_get "$repo" "$path" "$work/download")"
    [ "$status" = 404 ] && return 0
    sleep 1
  done
  e2e_fail "GET /repository/$repo/$path: expected 404, got $status (attempt $i)"
}

expect_sidecar() {
  local repo="$1" path="$2" algo="$3" want="$4" status got
  status="$(ph_get "$repo" "$path.$algo" "$work/sidecar")"
  [ "$status" = 200 ] || e2e_fail "GET /repository/$repo/$path.$algo: status $status"
  got="$(awk '{ print tolower($1); exit }' "$work/sidecar")"
  [ "$got" = "$want" ] || e2e_fail "/repository/$repo/$path.$algo is $got, want $want"
}

verify_manifest_files() {
  local only="$1" sidecars="$2" repo path sha1 sha256 kind n=0
  while read -r repo path sha1 sha256 kind <&3; do
    [ "$kind" = file ] || continue
    [[ " $only " == *" $repo "* ]] || continue
    expect_file "$repo" "$path" "$sha1" "$sha256"
    if [ "$sidecars" = 1 ] && [ "$repo" != "$npm_repo" ]; then
      expect_sidecar "$repo" "$path" sha1 "$sha1"
      expect_sidecar "$repo" "$path" sha256 "$sha256"
    fi
    n=$((n + 1))
  done 3<"$manifest"
  [ "$n" -gt 0 ] || e2e_fail "no recorded files for $only"
  if [ "$sidecars" = 1 ]; then
    echo "   $n files in $only match their SHA-1 and SHA-256 (Maven files also through .sha1 and .sha256)"
  else
    echo "   $n files in $only match their SHA-1 and SHA-256"
  fi
}

expect_metadata_versions() {
  local repo="$1" artifact="$2" want="$3" status got
  status="$(ph_get "$repo" "$group_path/$artifact/maven-metadata.xml" "$work/metadata.xml")"
  [ "$status" = 200 ] || e2e_fail "GET maven-metadata.xml of $artifact in $repo: status $status"
  got="$(helper metadata-versions "$work/metadata.xml" | paste -sd' ' -)"
  [ "$got" = "$want" ] || e2e_fail "maven-metadata.xml of $artifact in $repo lists \"$got\", want \"$want\": $(cat "$work/metadata.xml")"
}

expect_packument() {
  local pkg="$1" label="$2" file want got mismatched v
  file="$report/packhouse-packument-$label-${pkg//[@\/]/_}.json"
  [ "$(ph_get "$npm_repo" "$(npm_doc_path "$pkg")" "$file" -H 'Accept: application/json')" = 200 ] || e2e_fail "GET the package document of $pkg: $(head -c 400 "$file")"
  want="$(helper packument "$report/nexus-packument-${pkg//[@\/]/_}.json" | grep '^tag' || true)"
  got="$(helper packument "$file" | grep '^tag' || true)"
  [ "$got" = "$want" ] || e2e_fail "dist-tags of $pkg ($label): got [$got], Nexus has [$want]"
  for v in 1.0.0 2.0.0; do
    want="$(awk -v r="$npm_repo" -v p="$(npm_tarball_path "$pkg" "$v")" '$1 == r && $2 == p { print $3 }' "$manifest")"
    got="$(helper packument "$file" | awk -F '\t' -v v="$v" '$1 == "version" && $2 == v { print $3 }')"
    [ "$got" = "$want" ] || e2e_fail "$pkg@$v ($label): dist.shasum is \"$got\", the tarball SHA-1 is $want"
  done
  if [ "$label" != passthrough ]; then
    mismatched="$(helper publish-times "$report/nexus-packument-${pkg//[@\/]/_}.json" "$file")"
    [ -z "$mismatched" ] || warn "publish times of $pkg differ from Nexus: $mismatched"
  fi
  echo "   $pkg: versions 1.0.0 2.0.0 with matching shasums, dist-tags as in Nexus"
}

create_packhouse_repositories() {
  step "creating Packhouse repositories $mvn_repo and $npm_repo and switching them to passthrough"
  api_expect 201 POST /repositories "{\"name\":\"$mvn_repo\",\"format\":\"maven\",\"type\":\"hosted\",\"visibility\":\"public\"}"
  api_expect 201 POST /repositories "{\"name\":\"$npm_repo\",\"format\":\"npm\",\"type\":\"hosted\",\"visibility\":\"public\"}"
  set_state "$mvn_repo" passthrough
  set_state "$npm_repo" passthrough
}

check_passthrough() {
  step "passthrough: reads come from Nexus"
  verify_manifest_files "$mvn_repo $npm_repo" 0
  local a status
  for a in alpha beta; do
    nx_expect 200 GET "/repository/$mvn_repo/$group_path/$a/maven-metadata.xml"
    status="$(ph_get "$mvn_repo" "$group_path/$a/maven-metadata.xml" "$work/metadata.xml")"
    [ "$status" = 200 ] || e2e_fail "GET maven-metadata.xml of $a through passthrough: status $status"
    cmp -s "$work/nx.out" "$work/metadata.xml" || e2e_fail "maven-metadata.xml of $a through passthrough differs from Nexus"
  done
  expect_packument "$npm_plain" passthrough
  expect_packument "$npm_scoped" passthrough

  step "passthrough: writes go to Nexus with the client's Nexus credentials"
  local dir path
  dir="$(maven_files gamma 1.0.0)"
  path="$group_path/gamma/1.0.0/gamma-1.0.0.jar"
  status="$(curl -sS -o "$work/put.out" -w '%{http_code}' -T "$dir/gamma-1.0.0.jar" "$url/repository/$mvn_repo/$path" || true)"
  traced "packhouse anonymous PUT /repository/$mvn_repo/$path" "$status" "$work/put.out"
  [ "$status" = 401 ] || e2e_fail "an anonymous write through passthrough returned $status, want 401 from Nexus"
  status="$(curl -sS -o "$work/put.out" -w '%{http_code}' -H "Authorization: Bearer $token" -T "$dir/gamma-1.0.0.jar" "$url/repository/$mvn_repo/$path" || true)"
  traced "packhouse token PUT /repository/$mvn_repo/$path" "$status" "$work/put.out"
  [ "$status" = 401 ] || e2e_fail "a write with a Packhouse token through passthrough returned $status, want 401 (the token must not reach Nexus)"
  local ext
  for ext in jar pom; do
    path="$group_path/gamma/1.0.0/gamma-1.0.0.$ext"
    status="$(curl -sS -o "$work/put.out" -w '%{http_code}' -u "$nexus_user:$nexus_password" -T "$dir/gamma-1.0.0.$ext" "$url/repository/$mvn_repo/$path" || true)"
    traced "packhouse nexus-auth PUT /repository/$mvn_repo/$path" "$status" "$work/put.out"
    case "$status" in 200 | 201 | 204) ;; *) e2e_fail "a write with Nexus credentials through passthrough returned $status: $(head -c 400 "$work/put.out")" ;; esac
    nx_expect 200 GET "/repository/$mvn_repo/$path"
    cmp -s "$work/nx.out" "$dir/gamma-1.0.0.$ext" || e2e_fail "the file written through passthrough differs in Nexus"
    record "$mvn_repo" "$path" "$dir/gamma-1.0.0.$ext" file
  done
  echo "   gamma 1.0.0 written to Nexus through Packhouse"
}

check_connect() {
  step "connection test lists the Nexus repositories"
  api_expect 200 POST /migrations/connect "{\"url\":\"$nexus_url\",\"username\":\"$nexus_user\",\"password\":\"$nexus_password\"}"
  helper connect "$work/api.out" >"$report/connect.tsv"
  local expect
  expect="$(printf '%s\n' \
    "$mvn_created	maven2	hosted	true	maven	false	-	-" \
    "$mvn_group	maven2	group	true	maven	false	-	$mvn_repo,$mvn_proxy" \
    "$mvn_repo	maven2	hosted	true	maven	true	-	-" \
    "$mvn_proxy	maven2	proxy	true	maven	false	${proxy_remote%/}	-" \
    "$npm_repo	npm	hosted	true	npm	true	-	-")"
  local got
  got="$(grep "^mig-$run_id-" "$report/connect.tsv" | sort)"
  [ "$got" = "$expect" ] || e2e_fail "connect reported:
$got
want:
$expect"
  echo "   $(wc -l <"$report/connect.tsv") repositories, ours reported as expected"
}

mappings_json() {
  local r out="" sep=""
  for r in "$@"; do
    out="$out$sep{\"source\":\"$r\",\"create\":true}"
    sep=","
  done
  printf '[%s]' "$out"
}

create_job() {
  local label="$1" mode="$2" id
  shift 2
  api_expect 201 POST /migrations "{\"name\":\"nexus test $label $run_id\",\"mode\":\"$mode\",\"conflict\":\"skip\",\"connection\":{\"url\":\"$nexus_url\",\"username\":\"$nexus_user\",\"password\":\"$nexus_password\"},\"repositories\":$(mappings_json "$@")}"
  id="$(helper field "$work/api.out" 'd["id"]')"
  [ -n "$id" ] || e2e_fail "no job id in $(cat "$work/api.out")"
  cp "$work/api.out" "$report/job-$id-created.json"
  printf '%s' "$id"
}

wait_job() {
  local id="$1" started elapsed status last=-15
  local file="$report/job-$id.json"
  started="$(date +%s)"
  while :; do
    api_expect 200 GET "/migrations/$id"
    cp "$work/api.out" "$file"
    status="$(helper field "$file" 'd["status"]')"
    elapsed=$(($(date +%s) - started))
    case "$status" in succeeded | failed | cancelled) break ;; esac
    [ "$elapsed" -lt "$job_timeout" ] || e2e_fail "job $id did not finish in ${job_timeout}s: $(helper job-line "$file")"
    if [ $((elapsed - last)) -ge 15 ]; then
      echo "   job $id after ${elapsed}s: $(helper job-line "$file")"
      last="$elapsed"
    fi
    sleep 2
  done
  echo "   job $id finished after ${elapsed}s: $(helper job-line "$file")"
  helper job-repos "$file" | sed 's/^/     /'
  PH_URL="$url" PH_TOKEN="$token" helper items "$id" "" >"$report/job-$id-items.jsonl" || e2e_fail "listing the items of job $id failed"
  [ "$status" = succeeded ] || e2e_fail "job $id ended $status: $(helper field "$file" 'd.get("error", "")')"
}

job_repo() {
  local id="$1" source="$2"
  helper job-repos "$report/job-$id.json" | awk -F '\t' -v s="$source" '$1 == s'
}

check_assess() {
  step "assessment job"
  local id line r
  id="$(create_job assess assess "$mvn_repo" "$npm_repo" "$mvn_created")"
  wait_job "$id"
  for r in "$mvn_repo" "$npm_repo" "$mvn_created"; do
    line="$(job_repo "$id" "$r")"
    [ -n "$line" ] || e2e_fail "assessment job $id has no entry for $r"
    [ "$(cut -f8 <<<"$line")" = 0 ] || e2e_fail "assessment of $r reports failures: $line"
    [ "$(cut -f6 <<<"$line")" -gt 0 ] || e2e_fail "assessment of $r found nothing to import: $line"
  done
  [ "$(api GET "/repositories/$mvn_created")" = 404 ] || e2e_fail "the assessment created $mvn_created"
}

expected_imports() {
  local repo="$1"
  awk -v r="$repo" '$1 == r && $5 == "file"' "$manifest" | wc -l | tr -d ' '
}

check_counters() {
  local id="$1" repo="$2" before="$3" after="$4" line listed imported skipped failed derived window want
  line="$(job_repo "$id" "$repo")"
  [ -n "$line" ] || e2e_fail "job $id has no entry for $repo"
  IFS=$'\t' read -r _ _ _ _ listed imported skipped failed derived window _ _ <<<"$line"
  [ "$failed" = 0 ] || e2e_fail "job $id: $repo has $failed failed files"
  [ $((imported + skipped + failed + derived + window)) = "$listed" ] || e2e_fail "job $id: counters of $repo do not add up: $line"
  [ "$listed" -ge "$before" ] && [ "$listed" -le "$after" ] || e2e_fail "job $id listed $listed files in $repo, Nexus lists $before before and $after after the job"
  want="$(expected_imports "$repo")"
  [ "$imported" = "$want" ] || e2e_fail "job $id imported $imported files into $repo, want $want (the uploaded jars, POMs and tarballs)"
  echo "   $repo: listed $listed = imported $imported + skipped $skipped + derived $derived"
}

only_document_order_failures() {
  local failed="$1"
  [ -s "$failed" ] || return 1
  ! grep -v 'is imported yet' "$failed" >/dev/null
}

run_import() {
  step "import job"
  local repos=("$mvn_repo" "$npm_repo" "$mvn_created" "$mvn_proxy" "$mvn_group") r
  declare -A before after
  for r in "$mvn_repo" "$npm_repo" "$mvn_created"; do
    before[$r]="$(nexus_asset_list "$r" | wc -l | tr -d ' ')"
  done
  import_job="$(create_job import import "${repos[@]}")"
  wait_job "$import_job"
  for r in "$mvn_repo" "$npm_repo" "$mvn_created"; do
    after[$r]="$(nexus_asset_list "$r" | wc -l | tr -d ' ')"
  done
  helper failed "$report/job-$import_job-items.jsonl" >"$work/failed.tsv"
  if [ -s "$work/failed.tsv" ]; then
    echo "   failed files in job $import_job:"
    sed 's/^/     /' "$work/failed.tsv"
    only_document_order_failures "$work/failed.tsv" || e2e_fail "job $import_job has failed files"
    warn "Nexus listed $(wc -l <"$work/failed.tsv") npm package documents before their tarballs; running the import again as ADR 0014 prescribes"
  fi
  local bad
  bad="$(helper imported-checksums "$report/job-$import_job-items.jsonl" || true)"
  [ -z "$bad" ] || e2e_fail "imported files without a matching Nexus checksum:
$bad"
  for r in "$mvn_repo" "$mvn_created"; do
    check_counters "$import_job" "$r" "${before[$r]}" "${after[$r]}"
  done
  if [ -s "$work/failed.tsv" ]; then
    local line
    line="$(job_repo "$import_job" "$npm_repo")"
    [ "$(cut -f6 <<<"$line")" = "$(expected_imports "$npm_repo")" ] || e2e_fail "job $import_job imported the wrong number of tarballs: $line"
    rerun_job="$(create_job rerun import "$npm_repo")"
    wait_job "$rerun_job"
    helper failed "$report/job-$rerun_job-items.jsonl" >"$work/failed.tsv"
    [ ! -s "$work/failed.tsv" ] || e2e_fail "the second import still has failed files: $(cat "$work/failed.tsv")"
  else
    check_counters "$import_job" "$npm_repo" "${before[$npm_repo]}" "${after[$npm_repo]}"
  fi
  local proxy_line group_line
  proxy_line="$(job_repo "$import_job" "$mvn_proxy")"
  group_line="$(job_repo "$import_job" "$mvn_group")"
  [ "$(cut -f3 <<<"$proxy_line")" = configure ] || e2e_fail "job $import_job did not configure $mvn_proxy: $proxy_line"
  [ "$(cut -f3 <<<"$group_line")" = configure ] || e2e_fail "job $import_job did not configure $mvn_group: $group_line"
}

expect_repository() {
  local repo="$1" fields="$2" want="$3" got
  api_expect 200 GET "/repositories/$repo"
  cp "$work/api.out" "$report/repository-$repo.json"
  got="$(helper repository "$work/api.out" | cut -f"$fields")"
  [ "$got" = "$want" ] || e2e_fail "repository $repo has fields $fields = [$got], want [$want]: $(head -c 800 "$work/api.out")"
}

check_mapping() {
  step "repositories created from the Nexus configuration"
  expect_repository "$mvn_created" 1-5,9 "hosted	maven	local	allow_redeploy	mixed	$mvn_created"
  expect_repository "$mvn_proxy" 1-3,6 "proxy	maven	local	${proxy_remote%/}"
  expect_repository "$mvn_group" 1-3,7 "group	maven	local	$mvn_repo,$mvn_proxy"
  expect_repository "$mvn_repo" 1-3,8 "hosted	maven	passthrough	$nexus_url"
  verify_manifest_files "$mvn_created" 1
  expect_metadata_versions "$mvn_created" delta "1.0.0 1.1.0"
  echo "   $mvn_created, $mvn_proxy and $mvn_group match Nexus"
}

upload_nexus_only() {
  step "publishing alpha 3.0.0 to Nexus only"
  local dir ext path
  dir="$(maven_files alpha 3.0.0)"
  for ext in jar pom; do
    path="$group_path/alpha/3.0.0/alpha-3.0.0.$ext"
    nx_expect "200 201 204" PUT "/repository/$mvn_repo/$path" -T "$dir/alpha-3.0.0.$ext"
  done
  nexus_only_path="$group_path/alpha/3.0.0/alpha-3.0.0.jar"
  read -r nexus_only_sha1 nexus_only_sha256 <<<"$(sums "$dir/alpha-3.0.0.jar")"
}

check_dual_read() {
  step "dual read: local first, Nexus on a miss"
  set_state "$mvn_repo" dual_read
  set_state "$npm_repo" dual_read
  verify_manifest_files "$mvn_repo $npm_repo" 0
  expect_file "$mvn_repo" "$nexus_only_path" "$nexus_only_sha1" "$nexus_only_sha256"
  echo "   alpha 3.0.0 is served from Nexus"
}

check_local() {
  step "local: only migrated content"
  set_state "$mvn_repo" local
  set_state "$npm_repo" local
  expect_missing "$mvn_repo" "$nexus_only_path"
  verify_manifest_files "$mvn_repo $npm_repo" 1
  expect_metadata_versions "$mvn_repo" alpha "1.0.0 2.0.0"
  expect_metadata_versions "$mvn_repo" beta "1.0.0 2.0.0"
  expect_metadata_versions "$mvn_repo" gamma "1.0.0"
  expect_packument "$npm_plain" local
  expect_packument "$npm_scoped" local
  local sha1 sha256 path="$group_path/alpha/1.0.0/alpha-1.0.0.jar"
  read -r sha1 sha256 <<<"$(awk -v r="$mvn_repo" -v p="$path" '$1 == r && $2 == p { print $3, $4 }' "$manifest")"
  expect_file "$mvn_group" "$path" "$sha1" "$sha256"
  echo "   alpha 3.0.0 is not served; the group $mvn_group serves the migrated alpha 1.0.0"
}

check_rollback() {
  step "rollback: back to passthrough"
  set_state "$mvn_repo" passthrough
  expect_file "$mvn_repo" "$nexus_only_path" "$nexus_only_sha1" "$nexus_only_sha256"
  verify_manifest_files "$mvn_repo" 0
  echo "   alpha 3.0.0 is served from Nexus again"
}

import_job=""
rerun_job=""
nexus_only_path=""
nexus_only_sha1=""
nexus_only_sha256=""

start_nexus
seed_nexus
start_packhouse
create_packhouse_repositories
check_passthrough
check_connect
check_assess
run_import
check_mapping
upload_nexus_only
check_dual_read
check_local
check_rollback
cp "$manifest" "$report/manifest.txt"
echo "== Nexus migration passed on $db against $nexus_image (run $run_id, jobs $import_job${rerun_job:+ and $rerun_job})"
