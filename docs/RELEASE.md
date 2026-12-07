# Release process

1. Make sure `main` is green: `go vet ./... && go test ./...` on SQLite, then again with PostgreSQL (TESTING.md).
2. Bump the version. `grep -rn "1\.2\.0" --include=* . | grep -v go.sum` shows every place (code `version` variable in `cmd/hexarch/main.go`, `container/*`, `packaging/*`, `sdk/python`, `docs/`).
3. Update `docs/TRACEABILITY.md` and `docs/KNOWN-GAPS.md`. Add a CHANGELOG entry.
4. Build: `packaging/build.sh`. It writes `dist/`: the Linux and Windows packages listed in `packaging/build.sh` (tarballs, Windows zip), with checksums.
5. Container offline bundle (needs Docker and internet once): `container/make-offline-bundle.sh --with-docker`. It saves the HexArch, PostgreSQL, OpenSearch, Prometheus and Grafana images and the Docker packages.
6. Tag: `git tag -a vX.Y.Z -m "HexArch X.Y.Z"` and push main and the tag.
7. Create the release on the repository host and attach everything in `dist/`.
8. Run the acceptance test (ATP.md) on a clean machine from the published files before telling a customer.

Versioning: MAJOR changes the on-disk layout or needs manual migration; MINOR adds features; PATCH fixes. The catalog schema is created with `CREATE TABLE IF NOT EXISTS` and new columns are added by additive steps only. Never drop or rename a column in a MINOR or PATCH.

Rollback: install the previous binary. Because schema changes are additive the older binary still starts. Take a catalog snapshot first (`hexarch backup`).

## Verifying a release (v1.10.0 and later)
Each release ships `SHA256SUMS`, `SHA256SUMS.sig` and `hexarch-X.sbom.cdx.json`. The public key is `keys/release.pub` in the repository.

    sha256sum -c SHA256SUMS --ignore-missing
    go run ./cmd/hexsign verify -pub keys/release.pub SHA256SUMS

## Reproducible builds
Builds use `CGO_ENABLED=0`, `-trimpath`, a pinned toolchain (`toolchain` line in `go.mod`) and `go.sum`. Building the same commit with the same Go version gives the same binary on the same OS and arch. Not independently verified across machines yet (untested).

## Offline rebuild
`scripts/vendor-offline.sh` bundles the module cache (checked against `go.sum`). A committed `vendor/` directory is not used because it is about 147 MB.
