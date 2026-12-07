#!/usr/bin/env bash
# Build release archives into dist/. Usage: packaging/build.sh [version]
set -euo pipefail
cd "$(dirname "$0")/.."
VER="${1:-1.4.0}"
rm -rf dist; mkdir -p dist
for t in linux/amd64 linux/arm64 windows/amd64; do
  os=${t%/*}; arch=${t#*/}; name="hexarch-$VER-$os-$arch"
  d="dist/$name"; mkdir -p "$d"
  ext=""; [ "$os" = windows ] && ext=".exe"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X github.com/hexmon/hexarch/internal/core.Version=$VER" -o "$d/hexarch$ext" ./cmd/hexarch
  cp README.md "$d/"; cp -r docs "$d/docs"; cp -r container "$d/container"; cp -r sdk "$d/sdk"; cp -r examples "$d/examples"; cp CHANGELOG.md "$d/"
  if [ "$os" = windows ]; then cp packaging/install.ps1 "$d/"; (cd dist && zip -qr "$name.zip" "$name")
  else cp packaging/install.sh "$d/"; chmod +x "$d/install.sh"; tar -C dist -czf "dist/$name.tar.gz" "$name"; fi
  rm -rf "$d"
done
(cd dist && sha256sum * > SHA256SUMS)
ls -la dist
