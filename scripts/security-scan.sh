#!/bin/sh
# Free offline security checks. Needs govulncheck and staticcheck in ~/go/bin
# (go install golang.org/x/vuln/cmd/govulncheck@latest honnef.co/go/tools/cmd/staticcheck@latest)
set -e
cd "$(dirname "$0")/.."
export PATH="$PATH:$HOME/go/bin"
go mod verify
go vet ./...
staticcheck ./... || echo "staticcheck: findings above"
go build -o /tmp/hexarch-scan ./cmd/hexarch
govulncheck -mode=binary /tmp/hexarch-scan
