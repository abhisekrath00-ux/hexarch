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

Two backends behind one `core.DB` type:

- **PostgreSQL 14+** (default for installs, and the only choice for several users at once). Driver `pgx` through `database/sql`, pooled (32 connections). Full-text search is a `tsvector` column with a GIN index, ranked with `ts_rank`; fuzzy names use the trigram table.
- **SQLite** (pure Go `modernc.org/sqlite`, WAL, one file in `data_dir`). Kept for small single-user installs and the lab. FTS5 for search.

All SQL in `internal/core` is written once in SQLite style. `internal/core/dialect.go` translates each statement for PostgreSQL (placeholders, `INSERT OR IGNORE/REPLACE`, `COLLATE NOCASE`, `LIKE`, `instr`, `group_concat`, `date(x,'unixepoch')`, the reserved word `user`, `LastInsertId` via `RETURNING`). The schema is derived from the SQLite one (`pgSchema`). Select with `database_url` in the config or `HEXARCH_DATABASE_URL`; without either the server refuses to start unless `"database": "sqlite"` is set (opt-in for tiny installs; the lab and the test suite use SQLite unless `HEXARCH_DATABASE_URL` is set). `hexarch migrate-db` copies a SQLite catalog into PostgreSQL.

Rules when you add SQL: use `?` placeholders, avoid SQLite-only functions (add a rewrite in `toPG` if you must), run the tests on both backends (below).

**Cache.** `DB.Cached(key, ttl, tables, fn)` keeps dashboard aggregates, set statistics and search counts/facets for a few seconds. Each write through `DB.Exec` or a committed `Tx` bumps a per-table counter, so a cached value is dropped as soon as a table it depends on changes. The TTL only bounds staleness for writes made by another process.

**Snapshots.** Catalog snapshots on the disks are always SQLite files, whichever backend is live, so a snapshot restores onto either one.

## Testing on both backends

```bash
go test ./...                                   # SQLite
HEXARCH_TEST_PG='postgres://user:pw@host/postgres' go test ./...   # PostgreSQL: each test gets a fresh database
HEXARCH_LOAD=5000 HEXARCH_TEST_PG=... go test ./internal/core -run TestLoad -v   # load numbers
```

Without a server, `pip install pgserver` gives an unprivileged PostgreSQL for tests.
