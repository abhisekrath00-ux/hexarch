# Code map

Go module `github.com/hexmon/hexarch`. One binary, no CGO. About 16k lines of Go plus the web UI in `web/dist` (plain JavaScript, no build step).

## cmd/hexarch
| File | Purpose |
|---|---|
| main.go | Sub-commands: `serve`, `menu`, `status`, `user`, `backup`, `takeover`, `release`, `rebuild-catalog`, `verify-audit`, `config-check`, `diagnose`, `healthcheck`, `version` |
| netcfg.go | `hexarch netcfg`: write a static IP (used by the Docker setup script) |
| menu.go | Interactive admin menu |
| lab.go | `hexarch lab`: demo server with simulated disks |
| svc_windows.go / svc_other.go | Windows service wrapper |

## internal/core (the engine)
| File | Owns |
|---|---|
| app.go | Config, `App`, start/stop, background loops |
| db.go, dialect.go | Schema, settings defaults, SQLite and PostgreSQL differences (placeholders, reserved words) |
| store.go | Write path (`Put`), read path (`OpenFile`), copy placement, versions, duplicates |
| sets.go, disk.go | Disks, sets, protection profiles, initialise, retire, spare |
| jobs.go | Background jobs: rebuild, scrub, migrate, verify; resume after restart |
| health.go, alerts.go | Disk health checks, alert raising, notification (mail, syslog, SNMP, webhook, command) |
| manifest.go | Per-disk manifests and catalog rebuild |
| ha.go | Active/standby, epoch, takeover, release, fencing hook, catalog snapshots |
| keys.go, ../crypto | Encryption keyring, data key, BitLocker key escrow |
| auth.go, rbac.go | Users, sessions, API keys, lockout, roles and permissions |
| audit.go | Hash-chained audit log |
| ops.go | Search (built-in engine), browse, bulk edits |
| opensearch.go | Optional OpenSearch integration and fallback |
| index.go, classify.go | Indexing, thumbnails, document types |
| fsinfo.go | File system detection, NTFS policy, Windows name and path rules |
| netcfg.go | Static network configuration and rollback |
| timesync.go | Host or NTP time mode, built-in NTP server |
| observe.go | Log store, host monitor, Prometheus text, over-temperature shutdown |
| backup.go | Data backup to an external drive |
| reports.go | Audit CSV and compliance report |
| webhooks.go | Signed outbound events |
| diag.go | Config validation, readiness, diagnostics bundle |
| array.go, enclosure.go | Exos / SES enclosure helpers and bay map |

## internal/api
`routes.go` has every route (one `add(...)` call each: method, path, role, tag, summary, handler). The OpenAPI document and `docs/API.md` come from this table. `server.go` has the middleware: authentication, CSRF header for cookie sessions, API key scope, permission check (`permFor`). `files.go` has upload, resumable upload and download.

## internal/ingest
`sftp.go` and `ftps.go`: the network ingest endpoints. They write through the same `Put` as the API.

## web/dist
`index.html`, `app.css`, `app.js`. Hash-routed single page. Pages are functions `pageXxx()` registered in one table near the end of `app.js`.

## container and packaging
`container/` Docker files, `hexarch-setup.sh` (single-command installer), monitoring stack, offline bundle script. `packaging/` Linux/Windows installers and `build.sh`.

## sdk and examples
`sdk/python/hexarch` (standard library only). `examples/` runnable scripts.
