# HexArch RFP traceability (short table, see RFP-COMPLIANCE.md for the full clause by clause check at v1.6.0)

Status: DONE = built and covered by automated tests in the build sandbox (SQLite and PostgreSQL). DONE-U = built, logic tested, but never run on the real thing (hardware, Windows, Docker, real services). PARTIAL = part built. NOT BUILT = not in this release. See KNOWN-GAPS.md.

| RFP | Requirement | v1.2.0 status | Notes |
|---|---|---|---|
| 6.1 | All media types incl. executables | DONE | Executable group (exe, bin, msi, dll, iso) in the type map; editable in settings |
| 6.2 | Windows OS | DONE-U | Windows build, service, netsh, volume detection cross-compile; never run on Windows |
| 6.3 | Open source / perpetual licence | DONE | LICENSE in repo |
| 6.4.1 | Date and device folders; partial retrieval | DONE | HTTP Range tests: prefix, suffix, past-end (416) |
| 6.4.2 | 10+ metadata fields | DONE | |
| 6.4.3 | 10+ users, RBAC, login tracking | DONE | 12-user test, 13 permissions, custom roles, sessions, sign-in history, force logout |
| 6.4.5 | Versioning and restore | DONE | |
| 6.4.6 | Duplicate detection | DONE | |
| 6.4.7 | Periodic integrity check | DONE | scrub jobs, hash verify |
| 6.5.1 | 200 Mbps | DONE-U | `hexarch bench` measures raw disks, SHA-256 speed and the full archive pipeline against a target (default 200 Mbps). Run in the sandbox on a RAM-backed folder only; real disks and network are unmeasured until it is run on the server |
| 6.5.2 | Health monitoring, alerts, over-temperature shutdown | DONE-U | Host CPU, memory, temperature; shutdown after 3 hot readings. Real sensors and SMART untested |
| 6.5.3 | Scheduled backup to local or external drive | DONE | Incremental, SHA-256 verified, catalog snapshot, verify and restore. Tested on folders; real external drive untested |
| 6.5.3 | Disaster recovery mechanism and document | DONE | Manual JBOD move, catalog rebuild tested. DR.md |
| 6.6.1 | Proxy generation | DONE | Image thumbnails (JPEG, PNG, GIF); video 480p H.264 MP4 plus poster; audio AAC M4A plus waveform; ffmpeg needed (in the container image). Tested with real ffmpeg. Encrypted files get no proxy |
| 6.6.2 | FTP module (secure transfer on LAN) | DONE | SFTP and FTPS tested. Plain FTP exists, off by default, double gated, tested |
| 6.6.3 | Unique drive IDs | DONE | |
| 6.6.4 | Folder structure preserved | DONE | |
| 6.6.5 | Bulk upload and download | DONE | Folder upload, ZIP download tested |
| 6.6.6 | Advanced search and fuzzy | DONE | Built-in engine plus OpenSearch with fallback. OpenSearch tested only against a fake server |
| 6.7.1 | Encryption at rest and in transit | DONE | AES-256-GCM per file, TLS, SFTP/FTPS. BitLocker = key escrow only |
| 6.7.2 | Audit logs and compliance reports | DONE | Hash-chained log, CSV export, compliance report (HTML, JSON) |
| 6.7.3 | ISO 27001 aligned | DONE | ISO27001.md mapping of technical controls |
| 6.8.1 | SDK (optional) | DONE | Python SDK (stdlib), live-tested against a lab server |
| 6.8.2 | DFD and ER diagrams | DONE | docs/diagrams (spec Graphviz plus ER from the schema) |
| 6.8.3 | Admin and user manuals | DONE | ADMIN-MANUAL.md, USER-MANUAL.md |
| 6.8.x | DR, install, ATP, training | DONE | DR.md, OPERATIONS.md, ATP.md, TRAINING.md. ATP not yet executed on real hardware |
| 1.B | Storage status, disk info, main/backup in two parts | DONE-U | |
| 1.C | Recovery via ordinary desktop PC | DONE-U | Plain NTFS folders; NTFS policy enforced; real Windows read untested |

## Added by the customer on 2026-12-07
| Request | Status | Notes |
|---|---|---|
| Disks on the Windows file system | DONE-U | Detection, policy refusal, alert, path and name rules tested. Real NTFS mounts untested. WINDOWS-NTFS.md |
| Single-command Docker install that checks and sets up what is missing | DONE-U | `hexarch-setup.sh`; tested with a stub Docker and a real `--check`. Real Docker untested |
| Static IP only, no DHCP, set from the GUI | DONE-U | Rendering for 5 network managers and rollback tested with a fake network layer. Real apply untested |
| Time: host clock or built-in NTP | DONE-U | Own SNTP client and server tested on loopback. Real clients untested |
| Search engine like Elasticsearch | DONE-U | OpenSearch in Compose with automatic fallback. Real OpenSearch container untested |
| Built-in log manager, Prometheus and Grafana | DONE-U | Log store, search, chart, download, metrics tested. Prometheus and Grafana containers untested |
| SFTP/FTP and external API integration | DONE | SFTP, FTPS, optional FTP, scoped API keys, signed webhooks, SDK |
| Production-grade backend, easy diagnosis | DONE | /ready, support bundle, config-check, config validation at start |
| Handover documentation | DONE | HANDOVER.md index |
| SMB, NFS, WebDAV | NOT BUILT | Not in the RFP |


## Added in 1.3.0
| Item | Status | Notes |
|---|---|---|
| In-browser viewer | DONE (browser run in sandbox) | Video and audio with seeking, images, PDF, text and code, download original. Checked in headless Chrome |
| Universal file support | DONE | Any bytes under any name are stored. 380+ known extensions, content sniffing for unknown ones, class Other for the rest. Matrix at GET /formats |
| Deletion control | DONE | Request, super admin approval with password, typed confirmation with password. Purge is gated the same way. Audited. See DELETION.md |
| No file size cap | DONE (5 GB streamed in sandbox, 1 TB untested on real disks) | Streaming, staging on archive disk, resumable across restart, 507 on no space, preview limit. See LARGE-FILES.md |
| Move to next set when full, with notice | DONE (sandbox, fault-injected) | Skips full sets, restarts on next set, notice in UI/API/FTPS, alert, audit. See LARGE-FILES.md |
