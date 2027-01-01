#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

spec="api/openapi.yaml"
base="${BASE:-}"
if [ -z "$base" ]; then
  base="$(git merge-base HEAD origin/main 2>/dev/null || true)"
fi
if [ -z "$base" ] || [ "$base" = "$(git rev-parse HEAD)" ]; then
  base="$(git rev-parse -q --verify HEAD^ 2>/dev/null || true)"
fi
[ -n "$base" ] || { echo "api-compat: no base commit to compare with"; exit 0; }
if ! git cat-file -e "$base:$spec" 2>/dev/null; then
  echo "api-compat: $spec does not exist at $(git rev-parse --short "$base"), nothing to compare"
  exit 0
fi
command -v oasdiff >/dev/null || { echo "api-compat: oasdiff is not installed; run make setup" >&2; exit 1; }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
git show "$base:$spec" >"$work/base.yaml"
short="$(git rev-parse --short "$base")"

if oasdiff breaking "$work/base.yaml" "$spec" --fail-on "${FAIL_ON:-ERR}" >"$work/report.txt" 2>&1; then
  echo "api-compat: no incompatible change of /api/v1 since $short"
  [ -s "$work/report.txt" ] && cat "$work/report.txt"
  exit 0
fi

declared=""
while IFS= read -r sha; do
  if grep -Eq '^[a-z]+(\([^)]*\))?!:' <<<"$(git log -1 --format='%s' "$sha")" || grep -q '^BREAKING[ -]CHANGE:' <<<"$(git log -1 --format='%b' "$sha")"; then
    declared="$(git log -1 --format='%h %s' "$sha")"
    break
  fi
done < <(git rev-list "$base..HEAD")
if [ -z "$declared" ] && [ -n "${PR_TITLE:-}" ] && grep -Eq '^[a-z]+(\([^)]*\))?!:' <<<"$PR_TITLE"; then
  declared="pull request title: $PR_TITLE"
fi

cat "$work/report.txt"
if [ -n "$declared" ]; then
  echo "api-compat: incompatible changes since $short are declared as breaking by $declared"
  exit 0
fi
echo "api-compat: incompatible changes of /api/v1 since $short, but no commit is marked as breaking (type! or BREAKING CHANGE:)" >&2
exit 1
