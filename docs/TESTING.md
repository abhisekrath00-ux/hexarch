# Testing

Run everything: `scripts/test-all.sh` (go vet + `go test -count=1 ./...`).

## Automated, passing (simulated disks = temp folders)

| Area | What is proven |
|---|---|
| Crypto | AES-GCM chunk stream, seek, tamper detection, key ring, Shamir k-of-n |
| Write and read | Parallel mirror write, verify, failover read, versions, duplicates, encryption on and off |
| Placement | Files spread across equal sets; project affinity mode |
| Fault injection | Member disk removed mid-write (write refused, no residue, old data intact, retry on degraded set), all members unwritable, crash leftovers (stale temp files and a torn manifest line) cleaned/tolerated on restart and catalog rebuild, 300 files readable after losing a disk |
| FTPS ingest | AUTH TLS required before login, bad password refused, PROT P required, uploads cataloged, read/delete refused |
| UI click-through | Headless Chrome clicked every control on all 14 pages (about 100 controls, 20+ dialogs), submitted dialogs with empty input: no JS errors, validation messages shown; found and fixed one CSP-blocked inline handler |
| systemd | Generated unit passes `systemd-analyze verify` (service not started) |
| Failures | Corrupt copy skipped on read; all copies lost gives an error; locked key ring blocks encrypted reads only; returning disk resynced; missing disk degrades the set; spare rebuild; scrub repair |
| HA | Takeover with epoch fencing, release, catalog rebuild from manifests (including empty catalog); mount/umount hooks gate the takeover; SES fault LED follows disk state (fake sg_ses); two real server processes with two PostgreSQL catalogs do a full planned switchover and back (`tests/ha/two-node-local.sh`, 19 pass / 0 fail / 1 VIP skip); PostgreSQL streaming replication with two real PG 16 clusters: lag, standby sign-in, planned failover ~213 ms, byte-identical file after takeover, pg_rewind rejoin, one-click failback ~218 ms (`tests/ha/replication-local.sh`, all green); standalone mode with no HA config (`TestStandaloneMode`) |
| Security | RBAC, lockout, CSRF header, token auth, audit chain verification, write-only SFTP |
| API | End-to-end run over HTTP covering setup, login, upload, resumable upload, download, ZIP, search, tags, trash, sets, alerts, users; hot folder; full coverage (`TestAPIFullCoverage`): all 155 endpoints, 0 authorization holes, 83 RBAC checks, 39 bad-input checks, 95 success-2xx, 51 expected-4xx, 9 covered by the HA suites, 0 5xx, 240/240 concurrent OK, 16 MB upload/download round trip |
| Array adapter | Exos `show disks` parser and the simulator |
| Transport | The real binary refuses a TLS 1.2 client |
| UI | Pages loaded in headless Chrome against `hexarch lab`; no JS errors; screenshots reviewed |
| Installer | `install.sh --yes --no-systemd` into a staged root |
| Build | Windows amd64 and Linux arm64 cross-compile |

## Not tested (needs real hardware or a Windows/Proxmox host)

- `smartctl` and `sg_ses` against real drives; Exos CLI command text on real firmware (templates are configurable)
- systemd unit start; `install.ps1`; Windows service mode at runtime
- Proxmox HBA passthrough and the physical JBOD plug-over
- The Windows HA kit: VIP on Windows (New-NetIPAddress), ha-disks.ps1 / install-ha-node.ps1 / ha-check.ps1, smartctl and sg_ses on Windows, IPMI or PDU fencing; the W1-W14 cases in docs/windows/TEST-CASES-WINDOWS-HA.md
- Throughput and long-run soak (hundreds of TB, 84 disks); behaviour on ENOSPC at scale
- BitLocker interplay (HexArch only records recovery keys)
- UI flows with valid input in every dialog (API tests cover the same calls) and under non-admin roles
- FTPS with real devices/clients (tested only with a scripted client); passive-port firewalling
- Fault injection used read-only folders as the stand-in for ENOSPC; a real full filesystem was not tested

## Acceptance checklist for site

1. Install, create admin, init two disks, create a P1 set, upload a file, confirm it is on both disks.
2. Unmount one disk: alert within grace time; file still downloads; remount: resync.
3. Spare configured: pull a member, watch rebuild finish, verify hashes (Scrub).
4. Plug-over: Release on A, connect to B, Take over; same file count and users.
5. Locate LED on three bays.
