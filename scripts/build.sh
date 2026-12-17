#!/usr/bin/env bash
# Builds release packages for Windows and Linux into dist/.
# Usage: scripts/build.sh [version]
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
rm -rf dist && mkdir -p dist
build() {
  local os=$1 arch=$2 ext=$3
  local name="restsim-${VERSION}-${os}-${arch}"
  local dir="dist/${name}"
  mkdir -p "$dir"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o "${dir}/restsim${ext}" .
  cp README.md "$dir/"
  cp -r examples "$dir/"
  if [ "$os" = windows ]; then
    (cd dist && zip -qr "${name}.zip" "${name}")
  else
    tar -C dist -czf "dist/${name}.tar.gz" "${name}"
  fi
  rm -rf "$dir"
}
build windows amd64 .exe
build linux amd64 ""
build linux arm64 ""
(cd dist && sha256sum * > SHA256SUMS.txt)
ls -lh dist
