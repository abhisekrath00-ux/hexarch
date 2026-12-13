#!/usr/bin/env bash
# Build release archives into dist/. Usage: packaging/build.sh [version]
set -euo pipefail
cd "$(dirname "$0")/.."
VER="${1:-1.22.5}"
rm -rf dist; mkdir -p dist
for t in linux/amd64 linux/arm64 windows/amd64; do
  os=${t%/*}; arch=${t#*/}; name="hexarch-$VER-$os-$arch"
  d="dist/$name"; mkdir -p "$d"
  ext=""; [ "$os" = windows ] && ext=".exe"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X github.com/hexmon/hexarch/internal/core.Version=$VER" -o "$d/hexarch$ext" ./cmd/hexarch
  cp README.md "$d/"; cp -r docs "$d/docs"; cp -r container "$d/container"; cp -r sdk "$d/sdk"; cp -r examples "$d/examples"; cp CHANGELOG.md "$d/"
  cp -r packaging/multivm "$d/multivm"; cp -r tests/ha "$d/ha-tests"; chmod +x "$d"/multivm/*.sh 2>/dev/null || true
  if [ "$os" = windows ]; then cp packaging/install.ps1 "$d/"; cp -r packaging/windows "$d/windows-laptop-kit"; mkdir -p "$d/keys"; cp keys/release.pub "$d/keys/"; CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$d/hexsign.exe" ./cmd/hexsign; (cd dist && zip -qr "$name.zip" "$name")
  else CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "$d/hexsign" ./cmd/hexsign; cp packaging/install.sh packaging/deploy.sh "$d/"; mkdir -p "$d/keys"; cp keys/release.pub "$d/keys/"; chmod +x "$d/install.sh" "$d/deploy.sh"; tar -C dist -czf "dist/$name.tar.gz" "$name"; fi
  rm -rf "$d"
done
scripts/sbom.sh "dist/hexarch-$VER.sbom.cdx.json"
KEY="${HEXARCH_RELEASE_KEY:-$HOME/.hexarch-release/release.key}"
(cd dist && sha256sum * > SHA256SUMS)
if [ -f "$KEY" ]; then
  go run ./cmd/hexsign sign -key "$KEY" dist/SHA256SUMS
  go run ./cmd/hexsign verify -pub keys/release.pub dist/SHA256SUMS
else echo "WARNING: no release key at $KEY, SHA256SUMS is not signed"; fi
ls -la dist
