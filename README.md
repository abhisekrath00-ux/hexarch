# HexArch

Archival storage software for a disk enclosure. HexArch writes every file to two (or three) disks at the same time, checks it, keeps a searchable catalog, raises loud alerts when a disk fails and rebuilds onto a spare, like RAID but file by file. Each disk is an ordinary folder tree, so a disk can be read on any PC without HexArch.

Made with ❤️ by Hexmon Technology.

## What it does

- **Mirror profiles per policy.** P1 = 1:1 (2 copies), P2 = 1:2 (3 copies). Chosen by project, document type, extension, tag or ingest endpoint, from the web UI.
- **Safe writes.** Parallel write to all copies, SHA-256 check after write, atomic rename, a manifest line per file on every disk.
- **Failure handling.** Reads fail over to the partner copy. A missing disk raises a critical alert with what to do. A hot spare rebuilds automatically. A returning disk is brought up to date. A damaged copy is detected and repaired by scrub.
- **Physical identity.** Bay map, QR labels, locate LED (SES, array CLI, or activity blink), pull guard that warns before the wrong disk is removed.
- **Two servers, manual plug-over.** Only one server may write. Moving the JBOD to the other server and running *Take over* restores users, settings and the catalog from the disks. The old server is fenced by an epoch number.
- **Encryption.** Transport TLS 1.3 only. Optional per-file AES-256-GCM with a passphrase or split (k of n) key, plus a free offline decrypt tool. BitLocker is recorded and its recovery keys are stored encrypted (HexArch does not drive BitLocker).
- **Ingest.** Web upload (drag and drop, resumable), REST API, SFTP and FTPS endpoints per device, hot folder.
- **Search.** Full text and fuzzy names, facets (type, project, tag, date, device, size), duplicates, trash and versions.
- **Audit.** Hash-chained log of every action; the chain can be verified from the UI and CLI.

## Install (Linux, including a Proxmox VM)

```bash
tar xzf hexarch-1.21.1-linux-amd64.tar.gz && cd hexarch-1.21.1-linux-amd64
sudo ./install.sh
```

The installer installs PostgreSQL for the catalog (or uses `--database-url`), asks for the server name and where the archive disks are mounted, installs a systemd service, and prints the web address. Open it and create the administrator. Windows: run `install.ps1` in an elevated PowerShell.

**Containers:** `container/install-container.sh` starts HexArch and PostgreSQL with Docker Compose; `container/make-offline-bundle.sh` builds a bundle for an air-gapped site. See [docs/CONTAINERS.md](docs/CONTAINERS.md).

Try it without any hardware: `./hexarch lab` then open http://127.0.0.1:8080 (login `admin` / `Lab-Passw0rd!2026`).

## Documents

| File | For |
|---|---|
| [docs/CONTAINERS.md](docs/CONTAINERS.md) | Docker Compose, passing disks in, offline bundle |
| [docs/CONTAINER-HA.md](docs/CONTAINER-HA.md) | Primary production path: two Debian 12 servers + Docker, PostgreSQL replication, VIP, one-command installs |
| [docs/windows/HA-WINDOWS.md](docs/windows/HA-WINDOWS.md) | Two-server HA on bare-metal Windows with the Exos JBOD: cabling, disk ownership, fencing, VIP |
| [docs/PROXMOX-HA.md](docs/PROXMOX-HA.md) | Two-VM high availability on Proxmox: passthrough, VIP, fencing, failover |
| [docs/OPERATIONS.md](docs/OPERATIONS.md) | Admins: install, disks, failures, plug-over, backup, settings |
| [docs/API.md](docs/API.md) | Developers: REST API (live at `/api/docs`) |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Developers: design, disk layout, data flow, HA |
| [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) | Developers: build, code map, tests |
| [docs/TESTING.md](docs/TESTING.md) | What is tested, and what is not |

## Status and limits

See [docs/TESTING.md](docs/TESTING.md). In short: the engine, API, UI, ingest, HA takeover and failure paths are automated-tested on simulated disks. Real hardware paths (SMART, SES LEDs, the Exos array CLI, passthrough, BitLocker) are not tested here and need a site acceptance run.
