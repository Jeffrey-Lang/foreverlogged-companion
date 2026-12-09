#!/bin/zsh
# Builds the companion app for Windows and macOS into public/companion.
# Run from the project root: pnpm companion:build   (needs Go, Node and wails3: go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0)
set -euo pipefail
cd "$(dirname "$0")"
export PATH="$HOME/go/bin:$PATH"
OUT="$PWD/../public/companion"
mkdir -p "$OUT"
wails3 task windows:build ARCH=amd64
cp bin/ForeverLogged.exe "$OUT/ForeverLogged-Companion.exe"
wails3 task darwin:package:universal
rm -f "$OUT/ForeverLogged-Companion-mac.zip"
ditto -c -k --keepParent bin/ForeverLogged.app "$OUT/ForeverLogged-Companion-mac.zip"
ls -la "$OUT"
