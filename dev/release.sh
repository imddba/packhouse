#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

mode="${1:-release}"
version="${RELEASE_VERSION:-}"
force="${FORCE:-0}"

fail() {
  echo "make release: $*" >&2
  exit 1
}

step() { echo "== $*"; }

require() {
  command -v "$1" >/dev/null 2>&1 || fail "$1 is not installed; run make setup"
}

snapshot() {
  require goreleaser
  step "building a snapshot package into dist/"
  goreleaser release --snapshot --clean --skip=publish,announce
  ls -l dist/*.tar.gz dist/packhouse-{linux,darwin}-* dist/*checksums.txt
}

workflow_passed() {
  local workflow="$1" sha="$2"
  [ "$(gh run list --workflow "$workflow" --commit "$sha" --status success --limit 1 --json databaseId --jq length 2>/dev/null)" = 1 ]
}

check_preconditions() {
  local branch head upstream
  [ -z "$(git status --porcelain)" ] || fail "the working tree is not clean"
  branch="$(git rev-parse --abbrev-ref HEAD)"
  [ "$branch" = main ] || fail "releases are cut from main, not $branch"
  git fetch --quiet origin main --tags
  head="$(git rev-parse HEAD)"
  upstream="$(git rev-parse origin/main)"
  [ "$head" = "$upstream" ] || fail "main is not the same commit as origin/main; pull or push first"
  if [ "$force" = 1 ]; then
    echo "warning: FORCE=1 skips the CI checks of $head" >&2
    return
  fi
  require gh
  workflow_passed ci.yml "$head" || fail "T1 (ci.yml) has not passed on $head"
  workflow_passed release.yml "$head" || fail "T3 (release.yml, run it with: gh workflow run release.yml --ref main) has not passed on $head"
}

release() {
  require git-cliff
  require goreleaser
  check_preconditions
  if [ -z "$version" ]; then
    version="$(git-cliff --bumped-version 2>/dev/null)"
  fi
  case "$version" in
    v[0-9]*.[0-9]*.[0-9]*) ;;
    [0-9]*.[0-9]*.[0-9]*) version="v$version" ;;
    *) fail "cannot use \"$version\" as the version; pass VERSION=vX.Y.Z" ;;
  esac
  ! git rev-parse -q --verify "refs/tags/$version" >/dev/null || fail "tag $version already exists"
  step "releasing $version"
  git-cliff --tag "$version" -o CHANGELOG.md
  git add CHANGELOG.md
  git commit -q -m "chore(release): $version"
  git tag -a "$version" -m "Packhouse $version"
  step "building the packages into dist/"
  goreleaser release --clean --skip=publish,announce
  ls -l dist/*.tar.gz dist/packhouse-{linux,darwin}-* dist/*checksums.txt
  cat <<EOF

Tagged $version and built dist/. Publish it with:

  git push origin main $version

The tag starts the release workflow, which runs T3 again and attaches the packages to the GitHub release.
EOF
}

case "$mode" in
  snapshot) snapshot ;;
  release) release ;;
  *) fail "unknown mode $mode" ;;
esac
