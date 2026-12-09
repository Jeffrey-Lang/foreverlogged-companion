#!/bin/zsh
# Builds the companion for Windows and macOS into bin/, for trying it out locally.
# Releases are built by GitHub Actions (.github/workflows/release.yml) when a version tag is pushed.
# Needs Go, Node, NSIS (makensis) and wails3: go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
set -euo pipefail
cd "$(dirname "$0")"
export PATH="$HOME/go/bin:$PATH"
wails3 task windows:package ARCH=amd64 INSTALL_SCOPE=user
wails3 task darwin:package:universal
ls -la bin
