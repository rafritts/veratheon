#!/usr/bin/env bash
set -euo pipefail

# Intentional release helper: verifies clean/pushed main, VERSION match, and all
# checks, then creates and pushes an annotated SemVer tag (vX.Y.Z) which triggers
# .github/workflows/release.yml to build all 4 platforms, sign SLSA build provenance,
# and publish the GitHub Release.

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

RAW="${1:-}"
if [ -z "$RAW" ]; then
  echo "Usage: $0 vX.Y.Z  (or: make release VERSION=v0.1.0)" >&2
  exit 2
fi

TAG="v${RAW#v}"
VER="${TAG#v}"

if ! printf '%s' "$TAG" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+([-.][A-Za-z0-9.]+)?$'; then
  echo "error: invalid SemVer tag '$TAG' (expected vX.Y.Z)" >&2
  exit 1
fi

FILE_VER="$(tr -d '[:space:]' < VERSION 2>/dev/null || true)"
if [ "$FILE_VER" != "$VER" ]; then
  echo "error: VERSION file is '$FILE_VER', expected '$VER'." >&2
  echo "Update VERSION (and cloud/web/package.json), commit to main, push, then re-run." >&2
  exit 1
fi

PKG_VER="$(node -p "require('./cloud/web/package.json').version" 2>/dev/null || true)"
if [ "$PKG_VER" != "$VER" ]; then
  echo "error: cloud/web/package.json version is '$PKG_VER', expected '$VER'." >&2
  echo "Update cloud/web/package.json, commit to main, push, then re-run." >&2
  exit 1
fi

BRANCH="$(git rev-parse --abbrev-ref HEAD)"
if [ "$BRANCH" != "main" ]; then
  echo "error: releases must be tagged from 'main' (currently on '$BRANCH')." >&2
  exit 1
fi

if [ -n "$(git status --porcelain)" ]; then
  echo "error: working tree is not clean. Commit or stash changes before releasing." >&2
  git status -s >&2
  exit 1
fi

git fetch --quiet origin main --tags

LOCAL_SHA="$(git rev-parse HEAD)"
REMOTE_SHA="$(git rev-parse origin/main)"
if [ "$LOCAL_SHA" != "$REMOTE_SHA" ]; then
  echo "error: HEAD ($LOCAL_SHA) is not synced with origin/main ($REMOTE_SHA)." >&2
  echo "Push or pull main first so the release tag matches origin/main." >&2
  exit 1
fi

if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null 2>&1; then
  echo "error: tag '$TAG' already exists." >&2
  exit 1
fi

echo "Running make check, sync-cloud drift check, and cloud/web checks..."
make check
make check-sync
make check-cloud

echo "Creating annotated tag $TAG at $(git rev-parse --short HEAD)..."
git tag -a "$TAG" -m "Veratheon $TAG"
git push origin "$TAG"

echo ""
echo "Pushed tag $TAG — GitHub Actions is building and attesting the release:"
echo "  https://github.com/rafritts/veratheon/actions/workflows/release.yml"
