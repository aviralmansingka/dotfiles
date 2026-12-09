#!/usr/bin/env bash

set -euo pipefail

ref=${1:?usage: variant.sh <git-ref> <dest-dir>}
dest=${2:?usage: variant.sh <git-ref> <dest-dir>}
repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git -C "$repo" archive "$ref" agents/.agents/skills/professor | tar -x -C "$tmp"
rm -rf "$dest"
mkdir -p "$(dirname "$dest")"
mv "$tmp/agents/.agents/skills/professor" "$dest"
echo "$dest"
