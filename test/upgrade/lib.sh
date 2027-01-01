#!/usr/bin/env bash
# shellcheck shell=bash

pick_old_ref() {
  local root="$1" tag base
  if [ -n "${UPGRADE_FROM:-}" ]; then
    printf '%s' "$UPGRADE_FROM"
    return
  fi
  tag="$(git -C "$root" describe --tags --abbrev=0 --match 'v[0-9]*' HEAD^ 2>/dev/null || true)"
  if [ -n "$tag" ]; then
    printf '%s' "$tag"
    return
  fi
  base="$(git -C "$root" merge-base HEAD origin/main 2>/dev/null || true)"
  if [ -n "$base" ] && [ "$base" != "$(git -C "$root" rev-parse HEAD)" ]; then
    printf '%s' "$base"
    return
  fi
  git -C "$root" rev-parse "HEAD~${UPGRADE_DEPTH:-10}" 2>/dev/null || git -C "$root" rev-list --max-parents=0 HEAD | tail -n 1
}

build_old_release() {
  local root="$1" commit="$2" tree="$3" out="$4"
  git -C "$root" worktree add --detach "$tree" "$commit" >/dev/null 2>&1
  (cd "$tree" && CGO_ENABLED=0 go build -trimpath -ldflags "-X example.com/packhouse/internal/buildinfo.Version=old-$commit" -o "$out" ./cmd/packhouse)
}
