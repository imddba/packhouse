#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
tier="${1:-pinned}"
dest="${CLIENTS_DIR:-${RUNNER_TEMP:-/tmp}/packhouse-clients}"
arch="$(uname -m)"
case "$arch" in
  x86_64) goarch=amd64 ;;
  aarch64 | arm64) goarch=arm64 ;;
  *) echo "unsupported architecture $arch" >&2; exit 1 ;;
esac

minimum_of() {
  awk -v want="$1" '
    $1 == "-" && $2 == "name:" { name = $3 }
    $1 == "minimum:" && name == want { gsub(/"/, "", $2); print $2; exit }
  ' "$here"/formats/*/format.yaml
}

latest_maven() {
  curl -fsSL https://repo.maven.apache.org/maven2/org/apache/maven/apache-maven/maven-metadata.xml |
    sed -n 's/.*<release>\([^<]*\)<\/release>.*/\1/p'
}

latest_go() {
  curl -fsSL 'https://go.dev/VERSION?m=text' | head -n 1 | sed 's/^go//'
}

install_maven() {
  local v="$1"
  [ -n "$v" ] || return 0
  curl -fsSL "https://repo.maven.apache.org/maven2/org/apache/maven/apache-maven/$v/apache-maven-$v-bin.tar.gz" | tar -xz -C "$dest"
  ln -sfn "$dest/apache-maven-$v/bin/mvn" "$dest/bin/mvn"
}

install_go() {
  local v="$1"
  [ -n "$v" ] || return 0
  rm -rf "$dest/go"
  curl -fsSL "https://go.dev/dl/go$v.linux-$goarch.tar.gz" | tar -xz -C "$dest"
  ln -sfn "$dest/go/bin/go" "$dest/bin/go"
}

install_npm_tool() {
  local pkg="$1" v="$2"
  [ -n "$v" ] || return 0
  npm install --global --no-fund --no-audit --prefix "$dest/npm" "$pkg@$v" >/dev/null
  ln -sfn "$dest/npm/bin/$pkg" "$dest/bin/$pkg"
}

mkdir -p "$dest/bin"
case "$tier" in
  pinned) ;;
  latest)
    install_maven "$(latest_maven)"
    install_go "$(latest_go)"
    install_npm_tool npm latest
    install_npm_tool pnpm latest
    ;;
  minimum)
    install_maven "$(minimum_of mvn)"
    install_go "$(minimum_of go)"
    install_npm_tool npm "$(minimum_of npm)"
    install_npm_tool pnpm "$(minimum_of pnpm)"
    ;;
  *) echo "usage: $0 pinned|latest|minimum" >&2; exit 2 ;;
esac

if [ -n "${GITHUB_PATH:-}" ] && [ "$tier" != pinned ]; then
  echo "$dest/bin" >>"$GITHUB_PATH"
fi
export PATH="$dest/bin:$PATH"
echo "clients ($tier):"
echo "  mvn  $(mvn -v 2>/dev/null | head -n 1 || echo missing)"
echo "  go   $(go version 2>/dev/null || echo missing)"
echo "  node $(node --version 2>/dev/null || echo missing)"
echo "  npm  $(npm --version 2>/dev/null || echo missing)"
echo "  pnpm $(pnpm --version 2>/dev/null || echo missing)"
