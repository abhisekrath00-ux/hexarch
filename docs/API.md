# HexArch REST API

Generated from the route table in `internal/api/routes.go` (`HEXARCH_GEN_DOCS=1 go test ./internal/api -run GenerateAPIDoc`). The live, always-current version is served at `/api/docs` and `/api/openapi.json`.

## Basics

- Base path: `/api/v1`. JSON in, JSON out. Errors: `{"error": "message", "status": 409}`.
- Sign in: `POST /api/v1/auth/login` sets the `hx_session` cookie (browser). Browser calls that change data must also send header `X-HexArch: 1` (CSRF guard).
- Scripts: create a token (`POST /api/v1/me/tokens`, or the Users page) and send `Authorization: Bearer hxa_...`. Tokens act as their user.
- Roles: `admin` (everything), `standard` (read and write projects they are granted), `auditor` (read only, plus audit log). Project access is per user: `none`, `read`, `write`.
- Status codes: 400 bad input, 401 not signed in, 403 not allowed, 404 not found, 409 conflict (standby, frozen, no space, wrong state).
- Uploads: `POST /files?project=P&name=file.ext` with the raw bytes as body. For big or flaky links use the resumable flow: `POST /uploads`, then `PUT /uploads/{id}` chunks with `X-Offset`, then `POST /uploads/{id}/complete`. There is no size cap; state survives a server restart; 507 means not enough space. See LARGE-FILES.md.
- Downloads support HTTP `Range`. Reads fail over to another copy automatically.

## Example

```bash
# sign in and keep the token
TOKEN=$(curl -sk -X POST https://HOST:8443/api/v1/auth/login -d '{"name":"admin","password":"..."}' | jq -r .token)
# upload
curl -sk -H "Authorization: Bearer $TOKEN" --data-binary @scan.tif 'https://HOST:8443/api/v1/files?project=Survey&name=scan.tif&tags=a,b'
# search
curl -sk -H "Authorization: Bearer $TOKEN" 'https://HOST:8443/api/v1/search?q=scan&limit=10'
```

## Alerts

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/alerts` | any | Alerts. state=open|acked|closed|all. Query: `state`, `limit`. |
| POST | `/api/v1/alerts/{id}/ack` | write | Acknowledge an alert with an optional note. Body: `{note}`. |

## Audit

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/audit` | auditor | Query the tamper-evident audit log. Query: `user`, `action`, `limit`, `offset`. |
| GET | `/api/v1/audit/verify` | auditor | Verify the hash chain. Reports the first broken record, if any. |

## Auth

| Method | Path | Role | Description |
|---|---|---|---|
| POST | `/api/v1/auth/login` | public | Sign in. Sets the hx_session cookie and also returns the token for scripts. Body: `{name, password}`. |
| POST | `/api/v1/auth/logout` | any | Sign out. |
| GET | `/api/v1/me` | any | The signed-in user, their grants and the server version. |
| POST | `/api/v1/me/password` | any | Change own password. Body: `{old, new}`. |
| GET | `/api/v1/me/tokens` | any | List own API tokens (the secret is shown only once at creation). |
| POST | `/api/v1/me/tokens` | any | Create an API token. The token is returned once. Body: `{name}`. |
| DELETE | `/api/v1/me/tokens/{id}` | any | Delete an API token. |

## Dashboard

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/summary` | any | Everything the dashboard needs in one call: disks, sets, capacity, alerts, jobs, HA. |
| GET | `/api/v1/capacity` | any | Capacity per set and in total. |

## Disks

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/disks` | any | All disks with state, bay, SMART and temperature. Query: `retired`. |
| GET | `/api/v1/disks/scan` | admin | Scan configured paths for blank and HexArch disks. |
| POST | `/api/v1/disks/init` | admin | Register a blank disk. Refuses a directory with foreign data unless the typed confirmation is supplied. Body: `{path, role: free|spare, confirm, serial, model}`. |
| GET | `/api/v1/disks/{id}` | any | One disk. |
| POST | `/api/v1/disks/{id}/locate` | write | Light the locate LED of the disk's bay for N seconds (activity-blink fallback when no SES). Query: `seconds`. |
| POST | `/api/v1/disks/{id}/spare` | admin | Mark or unmark a free disk as a hot spare. Body: `{spare}`. |
| POST | `/api/v1/disks/{id}/bay` | admin | Assign a disk to an enclosure bay. Body: `{enclosure, bay}`. |
| GET | `/api/v1/disks/{id}/label.png` | any | QR label image for the disk. |
| POST | `/api/v1/smart/poll` | admin | Poll SMART now. |

## Encryption

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/keys` | admin | Key ring status (locked/unlocked, mode). |
| POST | `/api/v1/keys/init` | admin | Create the key ring. mode=passphrase or shamir (k of n shares, shown once). Body: `{mode, passphrase, k, n}`. |
| POST | `/api/v1/keys/unlock` | admin | Unlock with the passphrase or shares. Body: `{secret: [passphrase] or [share, share, ...]}`. |
| POST | `/api/v1/keys/lock` | admin | Lock the key ring (encrypted files become unreadable until unlock). |
| GET | `/api/v1/bitlocker` | admin | Which disks have a stored BitLocker recovery key. |
| PUT | `/api/v1/bitlocker/{id}` | admin | Store a BitLocker recovery key for a disk (encrypted at rest). Body: `{recovery, note}`. |
| POST | `/api/v1/bitlocker/{id}/reveal` | admin | Reveal a stored recovery key (audited). |

## Files

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/browse` | any | List one level of the logical tree. Query: `path`. |
| POST | `/api/v1/folders` | write | Create a folder. Body: `{path}`. |
| POST | `/api/v1/files` | write | Upload one file. Send the raw bytes as the body (or multipart/form-data with a 'file' part). Metadata in query parameters. Streams to disk, not memory. Query: `project`, `name`, `folder`, `device`, `point`, `event`, `description`, `tags`, `acq_time`, `sha256`, `size`. |
| GET | `/api/v1/files/{id}` | any | File metadata, copies and tags. |
| GET | `/api/v1/files/{id}/download` | any | Download (supports Range). Fails over to another copy automatically; decrypts transparently when keys are unlocked. Query: `inline`. |
| GET | `/api/v1/files/{id}/thumbnail` | any | Thumbnail image for images. |
| DELETE | `/api/v1/files/{id}` | write | Move to trash (recoverable until retention ends). |
| POST | `/api/v1/files/{id}/restore` | write | Restore from trash. |
| PUT | `/api/v1/files/{id}/tags` | write | Replace the tags of a file. Body: `{tags: [string]}`. |
| PUT | `/api/v1/files/{id}/meta` | write | Edit description, device, point, event number. Body: `{description, device, point, event}`. |
| GET | `/api/v1/files/{id}/versions` | any | All versions of a file. |
| POST | `/api/v1/files/{id}/restore-version` | write | Make an older version current again (a new version is written; nothing is overwritten). |
| GET | `/api/v1/search` | any | Search files with full text, fuzzy names and facet filters. Query: `q`, `name`, `project`, `doctype`, `ext`, `tag`, `not_tag`, `device`, `point`, `event`, `user`, `set`, `disk`, `from`, `to`, `min_size`, `max_size`, `dup`, `versions`, `trash`, `fuzzy`, `sort`, `limit`, `offset`. |
| GET | `/api/v1/duplicates` | any | Groups of files with identical content. |
| POST | `/api/v1/trash/purge` | admin | Permanently remove trashed files past retention (force=1: everything in trash). Query: `force`. |
| POST | `/api/v1/download-zip` | any | Download several files as a ZIP stream. Body: `{ids: [file_id]}`. |
| POST | `/api/v1/uploads` | write | Start a resumable upload. Returns upload_id. Then PUT chunks and POST complete. Body: `{project, name, size, tags, ...}`. |
| GET | `/api/v1/uploads/{id}` | write | Bytes received so far (use to resume). |
| PUT | `/api/v1/uploads/{id}` | write | Append a chunk. Header X-Offset must equal the bytes already received. |
| DELETE | `/api/v1/uploads/{id}` | write | Abort a resumable upload and delete the staged bytes. |
| POST | `/api/v1/uploads/{id}/complete` | write | Finish: verifies size, then stores the file on all copies. |

## High availability

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/ha` | any | Node mode, epoch, frozen state, foreign disks. |
| POST | `/api/v1/ha/backup` | admin | Write a catalog snapshot to every disk now. |
| POST | `/api/v1/ha/takeover` | admin | Adopt disks plugged in from another server. Needs {confirm:'SERVER-OFF'} unless a fence command is configured or the disks were released. Body: `{confirm}`. |
| POST | `/api/v1/ha/release` | admin | Planned switchover: stop writing and mark the disks released so the other server can take them cleanly. |
| POST | `/api/v1/ha/rebuild-catalog` | admin | Rebuild the catalog from the manifests on the disks (disaster recovery). |

## Ingest

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/ingest` | admin | Configured ingest endpoints and credentials (usernames only). |
| POST | `/api/v1/ingest/credentials` | admin | Create or replace an SFTP ingest credential bound to a project. Body: `{endpoint, username, password, project}`. |
| DELETE | `/api/v1/ingest/credentials` | admin | Delete an ingest credential. Query: `endpoint`, `username`. |

## Jobs

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/jobs` | any | Background jobs (rebuild, scrub, copy, convert). Query: `limit`. |
| POST | `/api/v1/jobs/{id}/cancel` | admin | Cancel a job. |
| POST | `/api/v1/urgent` | admin | Toggle urgent mode: rebuilds run at full speed instead of the throttled rate. Body: `{on}`. |

## Policy

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/policies` | any | Redundancy and encryption policies. |
| POST | `/api/v1/policies` | admin | Create or update a policy (match by project, doctype, ext, endpoint, tag). |
| DELETE | `/api/v1/policies/{id}` | admin | Delete a policy. |
| GET | `/api/v1/templates` | any | Folder templates. |
| GET | `/api/v1/doctypes` | any | Extension to document-type map. |
| PUT | `/api/v1/doctypes` | admin | Override the extension to document-type map. |

## Sets

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/sets` | any | Redundancy sets (mirror groups). |
| GET | `/api/v1/sets/propose` | admin | Propose disk groupings for a profile (P1, P2). Query: `profile`. |
| POST | `/api/v1/sets` | admin | Create a set from free disks. Body: `{profile: P1|P2, disks: [disk_id], label}`. |
| GET | `/api/v1/sets/{id}` | any | One set with members. |
| POST | `/api/v1/sets/{id}/replace` | admin | Replace a failed member with a new disk and rebuild. Body: `{failed, new}`. |
| POST | `/api/v1/sets/{id}/convert` | admin | Convert a set to another profile (for example P1 to P2) using one more disk. Body: `{profile, disk}`. |
| POST | `/api/v1/sets/{id}/scrub` | admin | Queue a scrub (verify every file, repair from good copies). |
| POST | `/api/v1/sets/{id}/service` | admin | Enter or leave service mode (suppresses alerts while disks are being swapped). Body: `{on}`. |

## Settings

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/settings` | admin | All settings. |
| PUT | `/api/v1/settings` | admin | Change settings (object of key: value). Unknown keys are rejected. |
| POST | `/api/v1/alerts/test` | admin | Send a test notification through every configured channel. |

## System

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/health` | public | Liveness probe. Returns 200 when the service answers. |
| GET | `/api/v1/setup/status` | public | Whether first-run setup (first administrator) is still needed. |
| POST | `/api/v1/setup` | public | Create the first administrator. Only works while there are no users. Body: `{name, full_name, password, org}`. |

## Users

| Method | Path | Role | Description |
|---|---|---|---|
| GET | `/api/v1/users` | admin | List users. |
| POST | `/api/v1/users` | admin | Create a user. The user must change the password at first login. Body: `{name, full_name, password, role: admin|standard|auditor, email}`. |
| PUT | `/api/v1/users/{id}` | admin | Change role, name, e-mail or disable a user. Body: `{role, full_name, email, disabled}`. |
| DELETE | `/api/v1/users/{id}` | admin | Delete a user. |
| POST | `/api/v1/users/{id}/password` | admin | Reset a user's password (forces change at next login). Body: `{password}`. |
| GET | `/api/v1/users/{id}/grants` | admin | Per-project grants of a user. |
| PUT | `/api/v1/users/{id}/grants` | admin | Set a project grant: level none|read|write. Body: `{project, level}`. |


## Added in 1.2.0
| Method | Path | Role | Purpose |
|---|---|---|---|
| GET | `/api/v1/ready` | public | Readiness (503 with failing checks) |
| GET | `/api/v1/diagnostics` | admin | Support bundle tar.gz |
| GET | `/api/v1/reports/audit` | reports.export | Audit CSV (from, to) |
| GET | `/api/v1/reports/compliance` | reports.export | Compliance report, `format=html` or json |
| GET, POST | `/api/v1/webhooks` | admin | List and create signed webhooks |
| DELETE | `/api/v1/webhooks/{id}` | admin | Delete |
| POST | `/api/v1/webhooks/{id}/test` | admin | Send a test event |
| GET | `/api/v1/events` | any | Event names |
| GET | `/api/v1/backup` | admin | Backup status |
| POST | `/api/v1/backup/run`, `/backup/verify`, `/backup/restore/{id}` | admin | Run, verify, restore one file |
| GET | `/api/v1/search/engine` | any | Active engine and health |
| POST | `/api/v1/search/reindex` | admin | Rebuild OpenSearch index |
| POST | `/api/v1/me/tokens` | any (full key or session) | Body adds `scope` (read, write, full), `expires_days`, `projects` |
| GET/POST/PUT/DELETE | `/api/v1/roles`, `/permissions`, `/users/{id}/sessions`, `/users/{id}/unlock`, `/users/{id}/logins` | users.manage, roles.manage | RBAC |
| GET/PUT | `/api/v1/network`, `/network/validate`, `/network/apply`, `/network/confirm`, `/time`, `/time/chrony`, `/host`, `/logs`, `/logs/histogram`, `/metrics/history`, `/metrics` | admin | Network, time, logs, metrics |

`/api/v1/search` responses now include `engine` and, with OpenSearch, `highlights`. The complete live list is `/api/v1/openapi.json`.

## 1.3.0 additions
- `GET /files/{id}/proxy` (Range supported), `GET /files/{id}/poster`, `GET /files/{id}/proxy-info`, `POST /files/{id}/proxy[?wait=1]`, `GET /proxies/status`, `POST /proxies/backfill` (admin), `GET /formats`. See FORMATS.md.
- Deletion: `DELETE /files/{id}` now returns 409. Use `POST /files/{id}/delete-request`, `GET /delete-requests[?state=]`, `POST /delete-requests/{id}/approve`, `/execute`, `/close`, and `POST /trash/purge` with `{password, confirm}`. See DELETION.md.
- CLI: `hexarch bench -dir A,B,C [-size MB] [-files N] [-threads N] [-target-mbps 200]`.
