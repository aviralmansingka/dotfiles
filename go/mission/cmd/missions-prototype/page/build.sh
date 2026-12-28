#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
out=${1:?usage: build.sh OUTDIR}
mkdir -p "$out"
GOOS=js GOARCH=wasm go build -trimpath -ldflags='-s -w' -o "$out/app.wasm" ..
{ printf 'const MISSIONS_WASM = "'; gzip -9c "$out/app.wasm" | base64 -w0; printf '";\n'; } >"$out/missions-wasm.js"
rm "$out/app.wasm"
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" index.html page.js "$out/"
