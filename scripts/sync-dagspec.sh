#!/usr/bin/env bash
# Copies the shared word lists (spec/statuses.json) from enforcer-dag into testdata/dagspec, where kinds_test.go checks
# graphwatch's review kind table against them. The module is private, so the viewer keeps a copy instead of fetching it.
#
#   scripts/sync-dagspec.sh ../enforcer-dag               the checkout's HEAD (it must have no uncommitted spec change)
#   scripts/sync-dagspec.sh ../enforcer-dag origin/main   a commit, read with git show; the checkout is not touched
#
# The copy is never edited here: DIGEST is the sha256 of the copied file, and TestDagspecCopyIsUnchanged fails when it
# no longer matches. Change the spec in enforcer-dag and run this again.
set -euo pipefail
src=${1:?usage: scripts/sync-dagspec.sh <path to an enforcer-dag checkout> [commit]}
ref=${2:-}
here=$(cd "$(dirname "$0")/.." && pwd)
dst="$here/testdata/dagspec"
mkdir -p "$dst"
if [ -z "$ref" ]; then
  if [ -n "$(git -C "$src" status --porcelain -- spec)" ]; then
    echo "sync-dagspec: $src has uncommitted changes under spec/; commit them first, or name a commit" >&2
    exit 1
  fi
  ref=HEAD
fi
commit=$(git -C "$src" rev-parse "$ref^{commit}")
git -C "$src" show "$commit:spec/statuses.json" > "$dst/statuses.json"
echo "$commit" > "$dst/SOURCE"
sha256sum "$dst/statuses.json" | cut -d' ' -f1 > "$dst/DIGEST"
echo "copied spec/statuses.json at $commit, digest $(cat "$dst/DIGEST")"
