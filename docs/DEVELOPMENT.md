# Developer guide

## Build and run

```bash
go build -o hexarch ./cmd/hexarch        # needs Go 1.26+, no CGO (pure-Go SQLite)
./hexarch lab                            # demo with simulated disks on http://127.0.0.1:8080
go test ./...                            # all tests, about 20 s
GOOS=windows go build ./cmd/hexarch      # Windows binary
packaging/build.sh                       # release tarballs and exe in dist/
```

## Code map

| Path | Role |
|---|---|
| `cmd/hexarch` | `main.go` commands, `menu.go` terminal menu, `lab.go` demo, `svc_windows.go` Windows service |
| `internal/core` | The engine. `app.go` start and loops; `db.go` schema, settings defaults; `disk.go` disk files and scan; `sets.go` redundancy sets; `store.go` write and read paths; `manifest.go` manifests and replay; `jobs.go` rebuild, scrub, convert; `health.go` missing disks and pull guard; `ha.go` takeover, release, snapshots; `enclosure.go` SMART, locate; `array.go` array adapter; `ops.go` delete, tags, trash; `index.go` search; `auth.go`, `audit.go`, `alerts.go`, `keys.go`, `classify.go`, `ingest.go` (hot folder) |
| `internal/crypto` | Chunked AES-256-GCM stream, seekable reader, key ring, Shamir shares |
| `internal/api` | HTTP server. `routes.go` is the single route table; `openapi.go` builds the spec from it; `files.go` upload, download, summary |
| `internal/ingest` | SFTP endpoints |
| `internal/tlsutil` | Private CA and TLS 1.3 config |
| `web/dist` | The UI: `index.html`, `app.css`, `app.js`. Vanilla JS, no build step, embedded in the binary |
| `packaging` | `install.sh`, `install.ps1`, `build.sh` |

## Conventions

- Adding an API route: add one `add(...)` line in `routes.go` (method, path, role, tag, summary, handler). The router, `/api/openapi.json`, `/api/docs` and `docs/API.md` follow. Regenerate the doc with `HEXARCH_GEN_DOCS=1 go test ./internal/api -run GenerateAPIDoc`.
- Every state change calls `a.Audit(...)`.
- Anything that changes files on disks writes a manifest line; the catalog must stay rebuildable from manifests (`ReplayManifests`, `applyLine`). Add a test to `TestRebuildCatalogFromManifests` when you add a manifest op.
- No new network dependency: the product must run air-gapped. No CDN in the UI.
- The disk format has `format_version` in `disk.json`. Never change the layout without bumping it and handling the old one.
- Hardware-dependent code (`smartctl`, `sg_ses`, array CLI) sits behind small functions with a simulator so tests do not need hardware.

## Tests

`internal/core/*_test.go` build an App over temp folders that act as disks. Helpers: `newTestApp(t, n)`, `putStr`, `readAll`. `internal/api/api_test.go` starts the real handler on an httptest server. `internal/ingest` starts a real SFTP server and client. See `docs/TESTING.md`.

## Database

SQLite (pure Go, `modernc.org/sqlite`), WAL mode, one file in `data_dir`. The specification recommended PostgreSQL; SQLite was chosen so the appliance has no extra service and because the catalog is rebuildable from the disks. If the catalog must be shared by two live servers, move `core.DB` to PostgreSQL: all SQL is in `internal/core` and uses plain statements.
