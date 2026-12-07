# HexArch RFP traceability (v1.1.0 baseline, updated per release)

Status: DONE = built and tested in the sandbox, PARTIAL = built but incomplete, MISSING = not built.
Test labels: T = automated test passes (SQLite and PostgreSQL), U = untested (needs real hardware or OS not available in the build sandbox).

| RFP | Requirement | v1.1.0 | Plan for v1.2.0 |
|---|---|---|---|
| 6.1 | All media types incl. executables | PARTIAL (doctype map has video, audio, image, doc, archive; no executable group) T | add Executable group |
| 6.2 | Windows OS | PARTIAL: Windows build + service code, cross-compiles; never run on Windows U | doc + cross-compile test |
| 6.3 | Open source / perpetual licence | DONE (LICENSE in repo) | - |
| 6.4.1 | Year/Month/Day folders by acquisition date, by device | DONE T | - |
| 6.4.1 | Partial file retrieval | DONE (HTTP Range via ServeContent) T? verify with test | add explicit Range test |
| 6.4.2 | At least 10 metadata fields | DONE (name, project, type, ext, size, sha256, mime, acq date, device, point, event no, description, tags, custom meta) T | - |
| 6.4.3 | 10+ users, 1 admin + 9 standard | PARTIAL: users unlimited, 3 fixed roles | custom roles, 12-user test |
| 6.4.3 | RBAC | PARTIAL: 3 fixed roles + per-project grants | permission matrix, custom roles, enforcement per route |
| 6.4.3 | Login tracking with timestamps | PARTIAL: last_login + audit; no sessions/login history view | login history, sessions, force logout |
| 6.4.5 | Versioning + restore | DONE T | - |
| 6.4.6 | Duplicate detection | DONE T | - |
| 6.4.7 | Periodic integrity check | DONE T | - |
| 6.5.1 | 200 Mbps | PARTIAL: load test on loopback only; no network or disk benchmark T/U | benchmark command |
| 6.5.2 | Health monitoring + alerts | PARTIAL: disks, sets, jobs, SMART parser (U on real drives); no host CPU/memory/temperature | host monitor + thresholds |
| 6.5.3 | Scheduled backups to local/external drive | PARTIAL: catalog snapshot to disks; no scheduled data backup to external target | backup targets + schedule + restore |
| 6.5.3 | Disaster recovery mechanism | DONE for catalog + JBOD plug-over T; DR document missing | DR doc |
| 6.6.1 | Proxy generation | MISSING | ffmpeg/image proxies (U where ffmpeg absent) |
| 6.6.2 | FTP module (secure transfer on LAN) | DONE: SFTP and FTPS servers T. Plain FTP deliberately not offered (insecure) | label clearly; optional plain FTP off by default |
| 6.6.3 | Unique drive IDs | DONE T | - |
| 6.6.4 | Folder structure preserved | DONE T | - |
| 6.6.5 | Bulk upload/download | PARTIAL: bulk upload via UI and SFTP; bulk download zip? verify | zip download |
| 6.6.6 | Advanced search + fuzzy | DONE (trigram, FTS) T | - |
| 6.7.1 | Encryption at rest and in transit, RBAC | DONE (AES-GCM per file, TLS, SFTP/FTPS) T; BitLocker is key custody only | - |
| 6.7.2 | Audit logs, compliance/audit reports | PARTIAL: tamper-evident log + verify; no report export | CSV/JSON/HTML report export |
| 6.7.3 | ISO 27001 aligned | PARTIAL: controls exist, no mapping | docs/ISO27001.md |
| 6.8.1 | SDK (optional) | MISSING (OpenAPI only) | Python SDK + CLI examples |
| 6.8.2 | DFD + ER diagrams | MISSING as files | render from spec Graphviz |
| 6.8.3 | Separate admin and user manuals | MISSING | two manuals |
| 6.8.x | DR doc, install guide, ATP, training | PARTIAL (install, ops docs exist) | DR, ATP, training |
| 1.B | Storage status, disk info, health, main/backup in two parts, standalone | DONE T (U on real arrays) | - |
| 1.C | Recovery via ordinary desktop PC | PARTIAL: plain folders + README on each disk T; filesystem not checked | NTFS safeguards (below) |
| - | Over-temperature alert + graceful shutdown | MISSING | host monitor + shutdown hook |
| - | External API integration | PARTIAL: REST API + tokens + OpenAPI T; webhook out for alerts only | scoped API keys, event webhooks, SDK |
| - | SMB/NFS/WebDAV | Not in RFP. Not built | optional, not planned |

## NTFS and Windows readability
- Design today: every disk holds plain folders (no proprietary container) and a README. File names pass SafeName (illegal characters, reserved names, trailing dots/spaces, length). Format is whatever the operator mounted; HexArch does not detect it. T for sanitisation unit tests on Linux tmpfs. U on real NTFS.
- Gap: no filesystem type detection, no policy, no case-insensitive collision check, no 260-char path check. v1.2.0 adds all four.
