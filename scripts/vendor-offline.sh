#!/bin/sh
# Pin and bundle all dependencies for an air-gapped rebuild (module cache tarball + go.sum check).
set -e
cd "$(dirname "$0")/.."
go mod verify
go mod download
D=$(go env GOMODCACHE)
tar -C "$D" -czf "${1:-hexarch-modcache.tgz}" cache/download
echo "bundle written. Rebuild offline with: GOFLAGS=-mod=mod GOPROXY=off GOMODCACHE=<extracted> go build ./cmd/hexarch"
