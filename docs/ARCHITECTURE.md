# Architecture

## Components

```
 browser / API client / SFTP device / hot folder
                |
        internal/api  (REST, OpenAPI, embedded UI, TLS 1.3)      internal/ingest (SFTP)
                |
        internal/core (engine)
   catalog (PostgreSQL or SQLite) | replica engine | jobs | HA | alerts | audit | auth | keys | array/SMART
                |
   disks = plain folders on mounted filesystems  (one per physical disk or volume)
```

One Go binary, `hexarch`: `serve` runs everything; other sub-commands are admin tools that open the same data directory.

## The disk is the source of truth

The catalog database is a **cache that can be rebuilt**. Everything needed to rebuild is on the disks:

```
<disk>/
  Data/<project>/<doctype>/<yyyy>/<mm>/<dd>/file.ext     the files, readable by any OS
  _ARCHIVE/disk.json                  disk id, serial, role, set id, owner node, epoch, generation
  _ARCHIVE/manifest/YYYY-MM-DD.jsonl  one JSON line per event (put, ver, del, restore, purge, tags, meta)
  _ARCHIVE/catalog-backup/            gzip snapshots of the catalog (users, settings, policies, audit, keys)
  _ARCHIVE/keyring.json               wrapped encryption keys (needs the passphrase or shares)
  _ARCHIVE/tools/                     offline decrypt tool
  _ARCHIVE/README_RECOVERY.txt        plain-language recovery steps
```

Files in a set have the **same relative path on every member disk**.

## Write path (`core.Put`)

1. Resolve policy (project, doctype, extension, tag, endpoint) to profile and encryption.
2. Pick a healthy set that protects at least as well as that profile and has enough free space: a three-copy set serves a two-copy request, the closest protection wins when several qualify, and a request no set can meet is refused (degraded sets are skipped by default).
3. Stream to a temp file on each member in parallel (same goroutine fan-out, chunked), hashing as it goes. When encrypting, each chunk is AES-256-GCM sealed.
4. fsync, re-read and verify the SHA-256 (setting `verify_after_write`), atomic rename into `Data/`.
5. Append a manifest line to each disk, then commit the catalog row and copy rows.
6. If a member fails mid-write so fewer than the required copies are good (2 for P1, per `ack_policy_1_2` for P2), the write is refused with an error, the temp files are removed and nothing is cataloged: the sender retries. When a set is already degraded and `skip_degraded_for_new_writes` is off, writes are accepted with the copies that are healthy and the missing copies are resynced later.

Which set gets the file: `placement_mode` = `balance` (default: most free space, ties broken by fewest stored bytes, so equal sets fill evenly), `fill-first`, or `project` (keep a project together in one set).

## Read path

`OpenFile` returns a seekable reader over candidate copies ordered by health. On an I/O error or checksum mismatch it moves to the next copy, logs the bad one and marks the disk suspect. Encrypted files decrypt on the fly while the key ring is unlocked.

## Failure model

| Event | What happens |
|---|---|
| Disk missing at boot or removed | After `missing_grace_seconds` the disk is `MISSING`, the set `DEGRADED`, critical alert with instructions. Reads continue from partners. |
| Hot spare available | Rebuild job copies every file from a good member, verifying hashes, throttled by business hours (`rebuild_rate_*`). |
| Disk returns | Pull guard window (`pull_guard_rejoin_minutes`), then a `resync` job copies what it missed. |
| Copy corrupted | Scrub compares hashes across members, majority wins, bad copy is rewritten from a good one. Both bad: alert, file marked lost. |
| SMART predicts failure | Disk marked `SUSPECT`; with `auto_spare` a predictive copy to a spare starts before it dies. |
| Server crash mid-write | Temp files are ignored and removed at start; the manifest and catalog are written only after the files are final. A file with a catalog row but a missing copy is repaired by health check. |
| Catalog lost | `rebuild-catalog` replays manifests from all disks. |

## High availability (manual plug-over)

State on every disk: `owner_node`, `epoch`. A node only mounts disks it owns or that were released.

- **Planned switchover:** *Release* on server A (stops writing, snapshots the catalog, marks disks released). Connect the JBOD to B. Run *Take over* on B.
- **Server A died:** power A off (or fence it), connect to B, *Take over*, type `SERVER-OFF` (or configure `ha_fence_command`).
- Take over: epoch = max(epoch on disks) + 1, restore users/settings/policies/keys from the newest snapshot on the disks, replay manifests newer than the snapshot so nothing written after the last snapshot is lost, rewrite disk ownership.
- If A comes back and sees a newer epoch on its disks it **freezes writes** and tells the admin. Two writers cannot both succeed.

Not implemented: automatic failover with a witness, and streaming catalog replication. Both can be added without changing the disk format.

## Array adapter

The reference hardware (Seagate Exos 5U84) is a plain JBOD per the OEM: every drive is directly visible over SAS, so `smartctl` and SES (`sg_ses`) work as-is and no array adapter is configured. Only controller-based enclosures that present volumes instead of drives hide the drives from those tools; Setting `"array": {"type":"exos", ...}` in the config makes HexArch read drive health, serial and temperature and light locate LEDs through the array's SSH CLI. `type: "sim"` reads a JSON file for tests and the lab. The adapter maps array slots to HexArch bays by number.

## Security

TLS 1.3 only on the web port (private CA generated on first start, `data_dir/tls/ca.crt`). Passwords use argon2id with lockout. Sessions are HttpOnly cookies with a CSRF header; API tokens are hashed at rest. Role and per-project grants are enforced in the API layer. Audit records are hash-chained. SFTP endpoints only allow uploads: no read-back, delete or rename.
