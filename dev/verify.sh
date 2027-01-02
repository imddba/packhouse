#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

db="${DB:-mysql}"
dependents="${DEPENDENTS:-1}"
integration="${INTEGRATION:-1}"
web_tests="${WEB_TESTS:-all}"
case "$db" in postgres | mysql) ;; *) echo "make verify: DB must be postgres or mysql, got \"$db\"" >&2; exit 1 ;; esac
case "$integration" in 0 | 1) ;; *) echo "make verify: INTEGRATION must be 0 or 1, got \"$integration\"" >&2; exit 1 ;; esac
case "$web_tests" in all | changed) ;; *) echo "make verify: WEB_TESTS must be all or changed, got \"$web_tests\"" >&2; exit 1 ;; esac

base="${BASE:-}"
if [ -z "$base" ]; then
  base="$(git merge-base HEAD origin/main 2>/dev/null || git rev-parse HEAD)"
fi

changed=()
while IFS= read -r f; do changed+=("$f"); done < <({ git diff --name-only "$base" --; git ls-files --others --exclude-standard; } | sort -u)
existing=()
for f in ${changed[@]+"${changed[@]}"}; do
  [ -e "$f" ] && existing+=("$f")
done

if [ "${#changed[@]}" -eq 0 ]; then
  echo "make verify: nothing changed since $(git rev-parse --short "$base")"
  exit 0
fi

module="$(go list -m)"
all_go=0
web=0
openapi=0
monitoring=0
shell=0
workflows=0
seeds=()

package_of() {
  local dir
  dir="$(dirname "$1")"
  while [ "$dir" != "." ] && [ "$dir" != "/" ]; do
    if compgen -G "$dir/*.go" >/dev/null; then
      echo "$module/$dir"
      return
    fi
    dir="$(dirname "$dir")"
  done
}

for f in "${changed[@]}"; do
  [[ "$f" == *.sh ]] && shell=1
  case "$f" in
    go.mod | go.sum | mise.toml | .golangci.yml | .golangci.yaml | Makefile) all_go=1 ;;
    api/openapi.yaml) openapi=1 ;;
    web/*) web=1 ;;
    deploy/monitoring/*) monitoring=1 ;;
    .github/workflows/* | .github/actions/*) workflows=1 ;;
    *.md | docs/* | dev/* | deploy/* | test/e2e/*) ;;
    *)
      p="$(package_of "$f")"
      [ -n "$p" ] && seeds+=("$p")
      ;;
  esac
done
[[ " ${changed[*]} " == *" internal/api/gen/"* ]] && openapi=1

packages=()
graph="$(go list -tags integration -e -f '{{.ImportPath}}{{range .Imports}} {{.}}{{end}}{{range .TestImports}} {{.}}{{end}}{{range .XTestImports}} {{.}}{{end}}' ./...)"
if [ "$all_go" = 1 ]; then
  while IFS= read -r p; do packages+=("$p"); done < <(awk '{print $1}' <<<"$graph")
elif [ "${#seeds[@]}" -gt 0 ] && [ "$dependents" = 0 ]; then
  while IFS= read -r p; do packages+=("$p"); done < <(printf '%s\n' "${seeds[@]}" | sort -u | grep -Fx -f <(awk '{print $1}' <<<"$graph"))
elif [ "${#seeds[@]}" -gt 0 ]; then
  while IFS= read -r p; do packages+=("$p"); done < <(printf '%s\n' "${seeds[@]}" | sort -u | awk -v graph="$graph" '
    BEGIN {
      n = split(graph, lines, "\n")
      for (i = 1; i <= n; i++) {
        m = split(lines[i], f, " ")
        known[f[1]] = 1
        for (j = 2; j <= m; j++) users[f[j]] = users[f[j]] " " f[1]
      }
    }
    { queue[++tail] = $1; seen[$1] = 1 }
    END {
      for (head = 1; head <= tail; head++) {
        k = split(users[queue[head]], u, " ")
        for (j = 1; j <= k; j++) if (!(u[j] in seen)) { seen[u[j]] = 1; queue[++tail] = u[j] }
      }
      for (p in seen) if (p in known) print p
    }' | sort)
fi

started=$SECONDS
step() { echo; echo "== $*"; }

echo "make verify: ${#changed[@]} changed file(s) since $(git rev-parse --short "$base"), ${#packages[@]} affected Go package(s)$([ "$dependents" = 0 ] && echo " (changed packages only, DEPENDENTS=0)"), $([ "$integration" = 1 ] && echo "integration tests on $db" || echo "no integration tests (INTEGRATION=0)")"

if [ "$openapi" = 1 ]; then
  step "generated code is up to date"
  make -s gen-check
fi

comment_files=()
for f in ${existing[@]+"${existing[@]}"}; do
  case "$f" in
    internal/api/gen/* | web/src/api/schema.d.ts) ;;
    *.go | *.ts | *.tsx | *.mts | *.cts | *.css | *.sql) comment_files+=("$f") ;;
  esac
done
if [ "${#comment_files[@]}" -gt 0 ]; then
  step "no comments in ${#comment_files[@]} changed file(s)"
  go run ./tools/commentlint "${comment_files[@]}"
fi

if [ "${#packages[@]}" -gt 0 ]; then
  dirs=()
  for p in "${packages[@]}"; do
    dirs+=("./${p#"$module"/}")
  done
  step "golangci-lint on affected packages"
  golangci-lint run --build-tags integration "${dirs[@]}"
  unit=()
  while IFS= read -r p; do unit+=("$p"); done < <(go list ./... | grep -Fx -f <(printf '%s\n' "${packages[@]}"))
  if [ "${#unit[@]}" -gt 0 ]; then
    step "unit tests"
    go test -race -shuffle=on "${unit[@]}"
  fi
  if [ "$integration" = 1 ]; then
    step "integration tests ($db)"
    PKG_TEST_DB="$db" go test -tags integration -count=1 "${packages[@]}"
  fi
fi

if [ "$shell" = 1 ]; then
  step "shellcheck"
  make -s lint-shell
fi

if [ "$workflows" = 1 ]; then
  step "actionlint"
  make -s lint-workflows
fi

if [ "$monitoring" = 1 ]; then
  step "promtool checks on deploy/monitoring"
  make -s lint-monitoring
fi

if [ "$web" = 1 ]; then
  step "portal lint and tests"
  pnpm --dir web lint
  if [ "$web_tests" = changed ]; then
    pnpm --dir web exec vitest run --changed "$base" --passWithNoTests
  else
    pnpm --dir web test
  fi
fi

echo
echo "make verify: passed in $((SECONDS - started))s; run make check (or let CI run it) before merging"
