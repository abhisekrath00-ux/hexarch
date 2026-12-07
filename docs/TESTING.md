# Testing

Run everything: `scripts/test-all.sh` (go vet + `go test -count=1 ./...`).

## Automated, passing (simulated disks = temp folders)

| Area | What is proven |
|---|---|
| Crypto | AES-GCM chunk stream, seek, tamper detection, key ring, Shamir k-of-n |
| Write and read | Parallel mirror write, verify, failover read, versions, duplicates, encryption on and off |
| Failures | Corrupt copy skipped on read; all copies lost gives an error; locked key ring blocks encrypted reads only; returning disk resynced; missing disk degrades the set; spare rebuild; scrub repair |
| HA | Takeover with epoch fencing, release, catalog rebuild from manifests (including empty catalog) |
| Security | RBAC, lockout, CSRF header, token auth, audit chain verification, write-only SFTP |
| API | End-to-end run over HTTP covering setup, login, upload, resumable upload, download, ZIP, search, tags, trash, sets, alerts, users; hot folder |
| Array adapter | Exos `show disks` parser and the simulator |
| Transport | The real binary refuses a TLS 1.2 client |
| UI | Pages loaded in headless Chrome against `hexarch lab`; no JS errors; screenshots reviewed |
| Installer | `install.sh --yes --no-systemd` into a staged root |
| Build | Windows amd64 and Linux arm64 cross-compile |

## Not tested (needs real hardware or a Windows/Proxmox host)

- `smartctl` and `sg_ses` against real drives; Exos CLI command text on real firmware (templates are configurable)
- systemd unit start; `install.ps1`; Windows service mode at runtime
- Proxmox HBA passthrough and the physical JBOD plug-over
- Throughput and long-run soak (hundreds of TB, 84 disks); behaviour on ENOSPC at scale
- BitLocker interplay (HexArch only records recovery keys)
- Clicking every UI dialog under every role
- FTPS (not implemented; SFTP only)

## Acceptance checklist for site

1. Install, create admin, init two disks, create a P1 set, upload a file, confirm it is on both disks.
2. Unmount one disk: alert within grace time; file still downloads; remount: resync.
3. Spare configured: pull a member, watch rebuild finish, verify hashes (Scrub).
4. Plug-over: Release on A, connect to B, Take over; same file count and users.
5. Locate LED on three bays.
