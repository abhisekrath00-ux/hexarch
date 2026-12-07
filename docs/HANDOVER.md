# HexArch handover guide

Start here if you are taking over the project. Read in this order.

| Step | Document | What you learn |
|---|---|---|
| 1 | [ARCHITECTURE.md](ARCHITECTURE.md) | How the pieces fit: catalog, disks, sets, copies, HA, search |
| 2 | [CODEMAP.md](CODEMAP.md) | Which file owns what |
| 3 | [DEVELOPMENT.md](DEVELOPMENT.md) | Build, run a lab with fake disks, add an API route or a setting |
| 4 | [TESTING.md](TESTING.md) | Test layout, both database backends, what each test proves |
| 5 | [RELEASE.md](RELEASE.md) | Version bump, packaging, offline bundle, publishing |
| 6 | [OPERATIONS.md](OPERATIONS.md), [TROUBLESHOOTING.md](TROUBLESHOOTING.md) | Install, daily care, fault finding |
| 7 | [DR.md](DR.md) | Disaster recovery, JBOD move, standby takeover, restore from backup |
| 8 | [DECISIONS.md](DECISIONS.md) | Why things are the way they are |
| 9 | [KNOWN-GAPS.md](KNOWN-GAPS.md) | What is not done or not verified on real hardware. Read this before promising anything to a customer |
| 10 | [RFP-COMPLIANCE.md](RFP-COMPLIANCE.md) | RFP clause by clause against the code, with status. TRACEABILITY.md is the older short table |

Other references: [API.md](API.md) and the live OpenAPI at `/api/v1/openapi.json`, [INTEGRATIONS.md](INTEGRATIONS.md) (API keys, webhooks, SDK, backup, reports), [SEARCH.md](SEARCH.md), [CONTAINERS.md](CONTAINERS.md), [WINDOWS-NTFS.md](WINDOWS-NTFS.md), [SECURITY.md](SECURITY.md), [ADMIN-MANUAL.md](ADMIN-MANUAL.md), [USER-MANUAL.md](USER-MANUAL.md), [ATP.md](ATP.md), [ISO27001.md](ISO27001.md).

## First hour checklist for a new maintainer

1. `go build ./... && go test ./...` (about 30 s, uses SQLite). Start PostgreSQL and run again with `HEXARCH_TEST_PG` (see TESTING.md).
2. `go run ./cmd/hexarch lab` and open http://127.0.0.1:8080 (admin / Lab-Passw0rd!2026). It uses simulated disks.
3. Read `internal/core/store.go` (write path) and `internal/core/sets.go` (placement). These two carry the data-safety rules.
4. Run `hexarch config-check` and `hexarch diagnose` on a test install to see what support gets.
5. Read KNOWN-GAPS.md.

## Rules that must not be broken

- The archive disks hold the data. The catalog is rebuildable from the manifests written on every disk (`rebuild-catalog`). Any change to the write path must keep writing the manifest line.
- Never mount the same JBOD on two servers at once. The epoch and fence logic in `ha.go` exists for this.
- Files on disk are plain folders and plain files (or ciphertext when encryption is on). No proprietary container. Keep it that way: it is the Windows-readable promise.
- Every state-changing route writes an audit record. Do not add a route without one.
- Every new setting needs a default in `db.go` and a line in OPERATIONS.md.


## Added in 1.3.0
- [FORMATS.md](FORMATS.md): file type support, previews, viewer.
- [DELETION.md](DELETION.md): three-step deletion, recycle bin purge gate, audit actions.
- Code: `internal/core/proxy.go` (ffmpeg previews), `formats.go` (classes, sniffing, matrix), `delreq.go` (deletion workflow), `cmd/hexarch/bench.go` (throughput check). Tests: `proxy_test.go`, `formats_test.go`, `internal/api/delete_test.go`.

## Added in 1.6.0
- [RFP-COMPLIANCE.md](RFP-COMPLIANCE.md), [INSTALL.md](INSTALL.md), [NETWORK.md](NETWORK.md), 7-day [TRAINING.md](TRAINING.md), [LARGE-FILES.md](LARGE-FILES.md).
- Code: `internal/core/importer.go` and `cmd/hexarch/importcmd.go` (bulk import), VLAN in `netcfg.go`.
