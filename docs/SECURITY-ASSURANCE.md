# Security assurance

What is checked, how, and what is NOT covered. Everything here uses free, open-source tools and runs offline.

| Control | How | Where | Status |
|---|---|---|---|
| Known vulnerabilities in the shipped binary | `govulncheck -mode=binary` | `scripts/security-scan.sh` | Run for every release. v1.10.0: 0 findings on go1.26.11. The earlier toolchain (go1.26.6) had 12 standard library findings, fixed by the toolchain bump. |
| Static analysis | `go vet`, `staticcheck` | `scripts/security-scan.sh` | Run, remaining findings listed in CHANGELOG |
| Dependency integrity | `go mod verify`, committed `go.sum` | `scripts/security-scan.sh` | Pass |
| SBOM | CycloneDX 1.5 JSON from `go.mod` | `scripts/sbom.sh`, shipped as `hexarch-X.sbom.cdx.json` | Generated per release |
| Signed releases | ed25519 signature over `SHA256SUMS` | `cmd/hexsign`, public key `keys/release.pub` | Signed per release. Private key is held outside the repo. |
| Authorization | Test walks every registered route: anonymous gets 401, auditor gets 403 on admin and write routes | `internal/api/security_test.go` | Automated, 133 routes |
| CSRF | Cookie-authenticated mutations need the `X-HexArch` header | same | Automated |
| Brute force | Account lockout after repeated failures | same | Automated |
| Injection | SQL injection strings on search, traversal names on upload | same | Automated |
| Parser robustness | Go native fuzzing: encrypted header, encrypted reader, SafeName, CIDR parser | `*_test.go` `Fuzz*` | Fuzz run found and fixed one panic (corrupt chunk size in an encrypted file header) |
| Encryption | AES-256-GCM, XChaCha20, hybrid X25519 + ML-KEM-768 | `docs/SECURITY.md` | Unit tested |

## Not covered
- No third-party penetration test.
- No formal certification (ISO 27001 mapping in `docs/ISO27001.md` is a control mapping, not an audit).
- Fuzzing is time-boxed (seconds to minutes per target in CI), not continuous.
- Real-hardware, real-network and real-Windows behaviour is untested.

## Run it
    scripts/security-scan.sh          # vulnerability + static + module checks
    go test -run Security ./internal/api
    go test -fuzz FuzzReader -fuzztime 60s ./internal/crypto
