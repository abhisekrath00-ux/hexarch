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

## Install

Every path below is one paste. Prompts need a terminal, so the scripts are fetched to a file first and then run (that is also the only difference from a plain `curl | bash`).

**Single server, Linux (Debian, Ubuntu, a Proxmox VM guest), PostgreSQL catalog installed for you:**

```bash
curl -fsSL -o /tmp/hx.tgz https://github.com/abhisekrath00-ux/hexarch/releases/download/v1.24.0/hexarch-1.24.0-linux-amd64.tar.gz \
 && tar xzf /tmp/hx.tgz -C /tmp && sudo bash /tmp/hexarch-1.24.0-linux-amd64/install.sh
```

**Single server with Docker (the container path):**

```bash
curl -fsSL -o /tmp/hx-setup.sh https://raw.githubusercontent.com/abhisekrath00-ux/hexarch/v1.24.0/container/hexarch-setup.sh \
 && sudo bash /tmp/hx-setup.sh
```

It fetches the release files itself, installs Docker and the Compose plugin if they are missing, builds the HexArch image from the public source at the release tag (or loads `images/*.tar.gz` on an air-gapped site), sets the static address and starts the stack.

**Two servers with high availability, one command per server:**

```bash
# on server 1 (primary)
curl -fsSL -o /tmp/hx1.sh https://raw.githubusercontent.com/abhisekrath00-ux/hexarch/v1.24.0/packaging/ha/install-server1.sh && sudo bash /tmp/hx1.sh
# on server 2 (standby), after server 1 prints its three secrets
curl -fsSL -o /tmp/hx2.sh https://raw.githubusercontent.com/abhisekrath00-ux/hexarch/v1.24.0/packaging/ha/install-server2.sh && sudo bash /tmp/hx2.sh
```

They ask for the IPs, the floating address and the passwords. No image registry, no prebuilt download and no extra account: the HexArch image is built on the server from the public source at the release tag, unless you point `HEXARCH_IMAGE_URL` at a `docker save` tarball or drop the offline bundle in `/opt/hexarch-offline`. Unattended: set `MY_IP`, `PEER_IP`, `VIP_CIDR`, `VIP_IFACE`, `HEXARCH_ADMIN_PASS`, `HEXARCH_REPL_PASS`, `HEXARCH_DB_PASS`, `HEXARCH_PEER_TOKEN` first.

**Windows:** unpack the Windows zip and run `install.ps1` in an elevated PowerShell (it asks for the catalog, the disks and the release-key passphrase). Two-laptop HA test rig: `windows-laptop-kit\install-laptop1.ps1` then `install-laptop2.ps1` (docs/windows/LAPTOP-HA.md).

**Observability (optional):** `sudo bash hexarch-setup.sh --monitoring` adds Prometheus and Grafana with four provisioned dashboards; `--logs` adds Loki and Vector for log search and retention. Both are off by default and work offline. See [docs/OBSERVABILITY.md](docs/OBSERVABILITY.md).

**Air-gapped:** `container/make-offline-bundle.sh --with-docker` on a connected machine, copy the result to the site. See [docs/CONTAINERS.md](docs/CONTAINERS.md).

**After any install, on that machine, with no login:** `hexarch install-check --config /etc/hexarch/config.json`
(`C:\ProgramData\HexArch\config.json` on Windows). It reads the config file back, validates it, writes to the
data directory, loads the TLS pair, checks the catalog endpoint, dials the listen address, asks the service
manager, checks the release key and whether the disk globs match. Exit code 2 if any check fails. Every
installer above runs it as its last step and refuses to report success when a check fails. For the
end-to-end checks that need an administrator login, use `hexarch verify-install -user admin`.

Status, stated plainly: the single-server Linux and Docker paths were run end to end in the build sandbox; the two-server path passed a full two-machine simulation (docs/TEST-CASES-CONTAINER-HA.md); the Windows paths are untested until they run on real Windows machines. Real hardware items are listed in [docs/MATURITY.md](docs/MATURITY.md).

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
