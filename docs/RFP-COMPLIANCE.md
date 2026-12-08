# RFP compliance matrix (Imaging Data Archival System, PXE Chandipur)

Re-checked line by line against the RFP (20 pages) and the v1.6.0 code. Status words:

- **TESTED**: built, and covered by automated tests in the build sandbox (SQLite and PostgreSQL).
- **BUILT, NOT RUN ON REAL**: built and logic-tested, never run on the real thing (hardware, Windows, Docker, real clients).
- **PARTIAL**: part of the clause is covered, see the note.
- **NOT SOFTWARE**: hardware, civil work, commercial or vendor paperwork. HexArch cannot supply it. It is listed so nothing is lost.

## Overview and scope of work

| RFP | Clause | Status | Where / note |
|---|---|---|---|
| 2.1 | Any video, audio, image, Excel, document, graphic | TESTED | 383 known extensions, content sniffing, any other file stored as "Other". formats_test.go. FORMATS.md |
| 2.2 | Main storage plus a separate backup unit | PARTIAL | Every file is written as 2 copies (P1) or 3 copies (P2) on different disks of a set, and a scheduled, verified backup goes to an external drive or folder (backup_test.go). There is no fixed "Storage 1 / Storage 2" screen: the copies are spread over disks of one JBOD. A second JBOD as the backup target works through the backup job. See ADMIN-MANUAL section 8 |
| 2.3 | 10 Gbps between storage and server | NOT SOFTWARE / BUILT, NOT RUN ON REAL | The software puts no limit on the link. `hexarch bench` measures it on the real server. NETWORK.md |
| 2.4 | Automatic or manual transfer from acquisition locations | TESTED | 4 SFTP/FTPS endpoints, hot folder, web, API. Real cameras and real clients not tried |
| 2.5 | Advanced search | TESTED | Keyword, file type, tag, device, date range, fuzzy, built-in engine and OpenSearch with fallback (search_rfp_test.go, opensearch_test.go) |
| 2.6 | User action database and access control | TESTED | Hash-chained audit log, 13 permissions, custom roles |
| 2.7 | Biometric door control | NOT SOFTWARE | STQC biometric lock is room hardware |
| 2.8 | About 10 TB of existing data stored | TESTED (small), NOT RUN at 10 TB | New in 1.6.0: `hexarch import -src DIR`. Resumable, keeps capture dates and (optionally) folders, lists failures, stops cleanly when space is out. Tested on a small tree. A 10 TB run is untested. See ADMIN-MANUAL |
| 3 | 24x7 running | BUILT, NOT RUN ON REAL | Crash and restart tests pass. No long soak test |
| 3 | Emergency recovery of disk data on a general desktop PC with no special software | PARTIAL | Files are plain folders and files on NTFS with readable names (WINDOWS-NTFS.md). Not tested on a real Windows PC. If per-file encryption is turned on (off by default) the files need the bundled decrypt tool and the key. Decide per site: encryption in storage (6.7.1) and software-free recovery pull in opposite directions. BitLocker is the alternative |
| 3 | VLAN integration with PXE network | BUILT, NOT RUN ON REAL | New in 1.6.0: optional 802.1Q VLAN id in the network settings (netplan and NetworkManager). Switch-side VLAN is NOT SOFTWARE. NETWORK.md |
| 3 | Project documentation, manuals, troubleshooting | TESTED (docs exist) | See documents section |
| 3 | 7 days onsite training, 3 months support | NOT SOFTWARE | TRAINING.md is now a 7-day programme. Delivery is the vendor's |

## Appendix A, 1 Archival system

| RFP | Clause | Status | Note |
|---|---|---|---|
| 1.A.1 to 1.A.10 | Form factor, 60+ slots, hot swap, SFP, 2x10G, redundant PSU, power, temperature, humidity | NOT SOFTWARE | Hardware (Seagate Exos X 5U84 is the reference). HexArch works with up to 84 bays |
| 1.A.11 (monitor) | 27 inch monitor | NOT SOFTWARE | |
| 1.A.11 (alert) | Alert beyond operating range and proper shutdown | TESTED | Host temperature alert, then writes freeze and `shutdown_command` runs after 3 hot readings (observe_test.go). Default is now ON (1.6.0). Disk temperature warn 50 C, critical 58 C. Not covered: humidity and voltage (no sensor) |
| 1.B.1 | Windows or Linux | Linux TESTED, Windows BUILT, NOT RUN ON REAL | Windows build, service installer and volume detection compile and unit-test; nothing has run on Windows |
| 1.B.2 | Perpetual licence | TESTED (present) | LICENSE in the repo |
| 1.B.3a | Storage status with disk information | TESTED | Dashboard, Enclosure bay map, Storage sets |
| 1.B.3b | Health of the archival unit and disks | TESTED | SMART (simulated in tests), temperature, state, alerts. Real SMART on real disks not run |
| 1.B.3c | Search, storage and retrieval | TESTED | |
| 1.B.3d | Login ID protection | TESTED | Password rules, lockout, session timeout, sign-in history, force sign-out |
| 1.B.3e | Storage drives in two parts: main and backup | PARTIAL | See 2.2 above |
| 1.B.3f | Standalone operation | TESTED | No internet, no cloud call, no CDN. The web UI is served from the binary |
| 1.B.4 | Hardware and software from the same OEM | NOT SOFTWARE | Commercial |
| 1.C.1 to 1.C.4 | Helium disks, 18 TB or more, 7200 rpm | NOT SOFTWARE | NTFS note for 24 TB drives: format with 64K clusters (WINDOWS-NTFS.md) |
| 1.C.5 | 200 Mbps or more | BUILT, NOT RUN ON REAL | `hexarch bench`. Only a RAM-backed run done |
| 1.C.6 | Readable on a desktop PC without special software | COVERED, untested on real Windows | See the section "1.C.6" at the end and STANDALONE-READABILITY.md |
| 1.C.7 | Disk level redundancy | TESTED | Mirror (2 copies) and 1:2 (3 copies), rebuild, scrub, hot spare, disk-failure tests |

## Appendix A, 2 to 5 and 7, 8 (servers, switches, firewall, rack, room, installation)

All NOT SOFTWARE: server, 16-port 10GbE switch, 24-port 1GbE switch, firewall, rack, biometric lock, work bench, cabling, power, onsite commissioning. 2.15 (monitoring voltage, fans, PSU) is PARTIAL in software: HexArch reads CPU, memory and temperature, and can take SMART and Redfish data, but voltage, fan and PSU LEDs are the server BMC's job. 2.8 (Windows Server) see 1.B.1. NETWORK.md gives the settings these devices need.

## Appendix A, 6 Media management software

| RFP | Clause | Status | Note |
|---|---|---|---|
| 6.1 | Documents, images, audio, video, compressed, executables | TESTED | Including RAR, EXE, BIN, MKV, AVI, TIFF, BMP |
| 6.2 | Windows OS | BUILT, NOT RUN ON REAL | See 1.B.1 |
| 6.3 | Open source or perpetual licence | TESTED (present) | |
| 6.4.1 | Year > Month > Date folders from acquisition date | TESTED | Default folder pattern `project / type / year / month / day / device`. The date folders are under the project and file type. Pattern is editable. Date comes from the acquisition time (the import uses file modified time) |
| 6.4.1 | Categorise by acquisition device | TESTED | `{device}` in the pattern, device facet and filter |
| 6.4.1 | Retrieve partial files | TESTED | HTTP Range (prefix, suffix, past end), also on files over 4 GiB |
| 6.4.2 | 10 or more metadata fields | TESTED | Name, ID, format, type, project, device, point, event, description, tags, dates, size, hashes, custom fields |
| 6.4.3 | 10 or more users, 1 admin and 9 standard, login tracking with timestamps | TESTED | 12-user test, roles, sign-in history |
| 6.4.5 | Versioning and restore | TESTED | |
| 6.4.6 | Duplicate detection | TESTED | Flags duplicates by SHA-256 |
| 6.4.7 | Periodic integrity check | TESTED | Scrub, majority repair of a damaged copy |
| 6.5.1 | 200 Mbps storage and retrieval | BUILT, NOT RUN ON REAL | `hexarch bench`. Files of 5 GB stream with constant memory |
| 6.5.2 | Real-time health monitoring and automatic alerts | TESTED | Alerts in the UI, webhooks, Prometheus |
| 6.5.3 | Scheduled backup to local or external drive | TESTED on folders | Incremental, verified, restore. A real external drive not tried |
| 6.5.3 | Built-in disaster recovery | TESTED | JBOD move, takeover, catalog rebuild from manifests (DR.md) |
| 6.6.1 | Low resolution proxies | TESTED | Image thumbnails, video 480p MP4 with poster, audio AAC with waveform. Skipped above 20 GB. Office documents and PDF have no proxy image (text preview only) |
| 6.6.2 | FTP module, 4 units, secure | TESTED with test clients | 4 endpoints, SFTP or FTPS. Real clients and cameras not tried. Plain FTP exists, off by default |
| 6.6.3 | Drive management with unique drive IDs | TESTED | Disk ID written on the disk, bay map, locate LED |
| 6.6.4 | Folder hierarchy preserved on store and retrieve | TESTED | ZIP download keeps folders, import `-keep-folders` |
| 6.6.5 | Batch upload and download, large files | TESTED | Folder upload, ZIP download, no size cap, 5 GB tested here, 1 TB not tried on real disks (LARGE-FILES.md) |
| 6.6.6 | Search by metadata, keyword, file type, date range, fuzzy | TESTED | |
| 6.7.1 | Encryption in storage and in transfer, RBAC | PARTIAL / TESTED | Transfer: TLS, SFTP, FTPS (tested). Storage: optional AES-256-GCM per file (tested) or BitLocker. Default is OFF so the disks stay readable on any PC. See scope of work |
| 6.7.2 | Detailed logs and compliance reports | TESTED | Audit CSV, compliance report HTML and JSON, hash chain verify |
| 6.7.3 | ISO 27001 and data protection for offline systems | PARTIAL | Technical controls are mapped in ISO27001.md. Certification is an organisation matter and cannot come from software |

## 6.8 Vendor deliverables and documentation

| RFP | Clause | Status | Where |
|---|---|---|---|
| 6.8.1 | Code with SDK (optional) | TESTED | Commented code, Python SDK, API.md, OpenAPI |
| 6.8.2 | DFD (context) and ER diagram | TESTED (present) | docs/diagrams (context and level 1 flows, ER from the real schema) |
| 6.8.3 | Separate admin and normal user manuals | TESTED (present) | ADMIN-MANUAL.md, USER-MANUAL.md |
| 6.8.4 | Disaster recovery process document | TESTED (present) | DR.md |
| 6.8.5 | Installation and setup guide: hardware requirements, steps, troubleshooting | TESTED (present, new in 1.6.0) | INSTALL.md, TROUBLESHOOTING.md |
OEM answers about the Exos 5U84 (December 2026) and the HexArch behaviour they map to: 12 Gb/s SAS JBOD, one external SAS HBA per server (9300-8e class, IT mode); two servers connected at the same time via the 6 mini-SAS HD ports; each drive presented individually, no enclosure RAID (HexArch mirrors across drives itself); no LUN mapping, so disk ownership is host-side (standby keeps disks offline/unmounted, HexArch onlines/mounts only at takeover, epoch fencing blocks a stale writer); per-drive health/serial/temperature/bay via SES and smartmontools; locate and fault LEDs via SES (locate from the Disks page, fault LED follows disk state since v1.20.0). Full plan: docs/windows/HA-WINDOWS.md.

| 6.8.6 | Compatible with the archival hardware and server | BUILT, NOT RUN ON REAL | Designed for the Seagate Exos 5U84 JBOD (OEM-confirmed: 12 Gb/s SAS, two servers direct, per-drive, no LUN mapping, SES health and LEDs) and standard servers. Not run on them |
| 6.8.7 | 7 days training, 3 months support | TRAINING.md covers the 7 days. Delivery is NOT SOFTWARE | |

## Qualitative requirements, documents and support

| RFP | Clause | Status |
|---|---|---|
| Modular interfaces for future extension | TESTED | REST API, webhooks, SDK, scoped API keys |
| All software, drivers and backups supplied | PARTIAL | Packages for Linux (amd64, arm64) and Windows, offline container bundle. OEM drivers are the hardware vendor's. Offline Docker bundle build was not run here |
| Architecture, design, interface documents | present | ARCHITECTURE.md, CODEMAP.md, API.md |
| Network design and configuration documents | present (new in 1.6.0) | NETWORK.md |
| Hardware manuals, service manuals | NOT SOFTWARE | OEM |
| Acceptance Test Procedure | present | ATP.md (to be run on site) |
| User training documents | present | TRAINING.md, manuals |
| 3 year warranty, same-day support, 3-day onsite, 7 years spares, AMC budget, disk operating life, 3-month delivery | NOT SOFTWARE | Commercial. Disk operating life is the disk maker's figure |
| Appendix B (technical proposal contents), Appendix C (vendor eligibility: ISO 9001, Indian ownership, similar projects, OEM authorisation, 7 year undertaking), Appendix D (bill of materials) | NOT SOFTWARE | Vendor paperwork. Software items in Appendix D: media management software, 4 FTP modules, drive management module, FMS module: all inside HexArch |

## Gaps that need a decision or real hardware

1. DECIDED by the user: per-file encryption stays OFF by default (software-free recovery on any PC) and can be turned on when required.
2. Run `hexarch bench`, ATP.md and a trial import on the real server and disks.
3. Real Windows (service, NTFS, drive letters) has never been run.
4. A second JBOD as a named "backup storage unit" is a backup target, not a live mirror.


## 1.C.6 Pull one disk, read it on a Windows PC (v1.9.0)
Verified per case in [STANDALONE-READABILITY.md](STANDALONE-READABILITY.md): every disk of a set holds the complete plain tree of its set, with a Windows README and FILE-LIST.csv, and a self-check (dashboard, CLI, API, daily alert). Exceptions (pending copies, several sets, encryption on, trash, non-NTFS) are listed there. Tested on Linux; untested on a real Windows PC.
