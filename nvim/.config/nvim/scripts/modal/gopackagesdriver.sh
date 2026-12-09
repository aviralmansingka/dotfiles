#!/usr/bin/env bash

set -euo pipefail

start="${BUILD_WORKSPACE_DIRECTORY:-$(pwd)}"
dir="$(cd "$start" 2>/dev/null && pwd)"
if [[ -z "$dir" ]]; then
  dir="$(pwd)"
fi

for _ in {1..64}; do
  if [[ -f "$dir/MODULE.bazel" ]] || [[ -f "$dir/WORKSPACE" ]] || [[ -f "$dir/WORKSPACE.bazel" ]]; then
    base="$(basename "$dir")"
    if [[ "$base" != "modal" ]]; then
      echo "gopackagesdriver(dotfiles): Bazel root at ${dir} is not named modal (basename=${base})" >&2
      exit 1
    fi
    cd "$dir"
    bazel_bin="$(command -v bazelisk || command -v bazel)"
    if [[ -z "$bazel_bin" ]]; then
      echo "gopackagesdriver(dotfiles): neither bazelisk nor bazel on PATH" >&2
      exit 1
    fi
    export GOPACKAGESDRIVER_BAZEL="${GOPACKAGESDRIVER_BAZEL:-$bazel_bin}"
    exec "$bazel_bin" run -- @rules_go//go/tools/gopackagesdriver ${1+"$@"}
  fi
  parent="$(dirname "$dir")"
  if [[ "$parent" == "$dir" ]]; then
    break
  fi
  dir="$parent"
done

echo "gopackagesdriver(dotfiles): no MODULE.bazel/WORKSPACE found above ${start}" >&2
exit 1
