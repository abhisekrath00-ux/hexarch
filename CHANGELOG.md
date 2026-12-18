# Changelog

## 1.22.8
- Windows install, second cause found and fixed: with a single `-Disks` value the installer wrote `"disk_globs": "C:\\hx-archive\\bay*"` (a string, because PowerShell hands ConvertTo-Json a scalar for a one-item pipeline) where HexArch requires an array. The config then failed to load and the service could not start. The installer now always writes an array, and the reader's error names the fix when it sees a string there.
- The installer now runs `hexarch config-check` against the config it just wrote and refuses to register the service when the config does not load, showing the program's own error, instead of reporting success and leaving a service that cannot start.
- Windows services now write a log: `<config dir>\\logs\\hexarch.log`, rotated to `.1` past 10 MB. A service has no console and the Service Control Manager discards stdout and stderr, so until now a failed start left no trace anywhere.
- Tested: unit tests for the array/string config cases and the service log (creation, append, rotation), the full Go suite, and a Windows cross-compile of the binary including the new service log wiring. Not tested: the PowerShell installer on a real Windows machine - still none available here - so the installer changes are verified by review and by the config-check path they rely on.

## 1.22.7
- Windows install fixed: the installer wrote `config.json` with `Set-Content -Encoding UTF8`, and Windows PowerShell 5.1 (the default on Windows 10/11) writes a UTF-8 byte-order mark with that. The JSON reader rejected it, so the service started and exited within a second with `invalid character 'ï' looking for beginning of value`, the dashboard was unreachable and the installer still reported success. The installer now writes UTF-8 without a mark, and it fails loudly - with the exact command to run the program in the foreground - when the service is not Running three seconds after starting it.
- The config reader now tolerates a UTF-8 byte-order mark, so a config written by PowerShell, or hand-edited in Notepad, can no longer stop a server from starting.
- Tested: new unit tests (`TestLoadConfigWithByteOrderMark`, `TestLoadConfigPlainAndBroken`), the full Go suite, and the exact failing config replayed against the fixed binary - it serves instead of exiting. Not tested: the PowerShell installer on a real Windows machine (still none available here); the fix is verified on the reader side, which is where the failure happened.

## 1.22.6
- Development release-signing key regenerated on 16 Dec 2026 (the build sandbox was rebuilt again and its key store is not persistent). `keys/release.pub` carries the current development key, so v1.22.6 verifies against the key shipped inside its own archives. The production key is unaffected: it is generated on the owner's device at install and never leaves it.
- Placement now matches on at least the requested protection instead of exact equality: a triple-copy set (P2) serves a two-copy request (P1) instead of failing with "no healthy set with the required protection profile". A request that asks for more protection than any set provides is still refused with the same error. When both a two-copy and a three-copy set qualify, the request goes to the closest protection that satisfies it, so a two-copy set is not bypassed just because a triple set has more room. The acknowledgement rule is unchanged: it follows the set that is actually written, so a triple set still requires its own number of good copies.
- Degraded behaviour is unchanged and deliberate: a set that is missing a member still refuses new writes by default, and `skip_degraded_for_new_writes=false` remains the only way to write in that state.
- Tested: new core tests (`TestStrongerSetServesWeakerRequest`, `TestRequestStrongerThanAnySetRefused`, `TestClosestProtectionWins`, `TestDegradedTripleSetStillRefusesByDefault`, `TestProfileSatisfies`) plus the full Go suite, all green; and a live run through the HTTP API on a real node: a triple set served a two-copy upload (201, one copy in each of the three bays, download byte-identical), a two-copy set refused a three-copy request (507, same message), a degraded triple set refused by default (507) and accepted with the documented override (201). Not tested: the same behaviour on real hardware, and mixed profiles across nodes of an HA pair (the rule is catalog-side, so it applies identically).

## 1.22.5
- The HA test harness now ships inside every release archive as `ha-tests/` (failover-under-load.sh, the two-node scripts and the VIP rig), so it can be run on the two laptops or the two servers straight from the download.
- `tests/ha/vip-sim/` adds a two-node rig that runs `verify-ha -switchover -vip` with the floating address simulated by an `ip` stand-in plus a TCP proxy. HexArch issues its normal `ip addr add|del|show` commands and the address follows the active node: `verify-ha` now reports 22 pass, 0 fail, 0 skip, with the two VIP checks included. The address is simulated; a real address on a real NIC, gratuitous ARP and the Windows VIP path remain untested.
- Soak results recorded in docs/TEST-CASES-CONTAINER-HA.md: 2623 files written while a planned switchover fired mid-load (0 failed writes), then a disk pulled out of a triple-copy set. Pulling a disk raises CRITICAL disk.missing, WARNING set.degraded and WARNING write.pending, and with the documented default (`skip_degraded_for_new_writes=true`) new uploads are refused with 507; with that setting off, writes continue on the surviving two copies. Both behaviours are the documented design, and the default is left unchanged.
- Tested: everything above, in the build sandbox, on v1.22.3 code. Not tested: a real hypervisor, real hardware, a real VIP on a real NIC, and a continuous soak longer than about 25 minutes - the sandbox terminates background work when a run ends, so the load was run in two blocks (12 and 6 minutes) rather than one long one.

## 1.22.4
- Development release-signing key regenerated again on 13 Dec 2026 (the build sandbox was rebuilt overnight and its key store is not persistent). `keys/release.pub` carries the current development key, so v1.22.4 verifies against the key shipped inside its own archives. The production key is unaffected: it is generated on the owner's device at install and never leaves it.
- New test harness `tests/ha/failover-under-load.sh`: several writers upload continuously while the active node hands over, then every acknowledged file is downloaded again and compared byte for byte. Runs against any real pair (`-a`, `-b`, `HEXARCH_PASS`, optional `-vip`, `-switchover`), so the same test can be run on the two laptops or the two servers. Exit status is 0 only when nothing was lost or corrupted.
- Recorded the multi-node results of the 13 Dec run in docs/TEST-CASES-CONTAINER-HA.md: real PostgreSQL streaming replication, planned failover in 206 ms, `verify-ha -switchover` 19 pass / 0 fail / 1 skip, 32/32 files intact across a switchover under load, unplanned failure recovered with a confirmed takeover, standalone node clean.
- Tested: the harness itself, against a live two-node rig (12/12 files byte-identical, PASS). Not tested: any real hypervisor or real hardware; the sandbox has no KVM, so the nodes are isolated processes on one kernel.

## 1.22.3
- The native Linux installer (`install.sh`) now generates the release signing key on the server during install, the same way the Windows installer and the HA installer already did: the owner only chooses the passphrase, the private key never leaves the machine. Unattended runs set `HEXSIGN_PASSPHRASE`; with no terminal it is skipped with the exact command to run later.
- Linux tarballs now ship `hexsign` and `keys/release.pub` (previously Windows only), so a Linux owner can sign a release or a test report, and verify a download, on the server itself.
- `container/hexarch-setup.sh` honours `HEXARCH_IMAGE_URL` (a `docker save` tarball) the same way the two HA installers do, so all three install paths accept a prebuilt image when one exists.
- Tested: the native installer runs end to end from the published v1.22.2 tarball (install, start, `/api/v1/health` ok, `needs_setup` true); `bash -n` on every changed script; the keygen path through the CLI (`release-keygen` -> `hexsign sign` -> `hexsign verify`). Not tested: the new interactive passphrase prompt in a real terminal.

## 1.22.2
- Development release-signing key regenerated on 11 Dec 2026 (the previous development key was lost with the build sandbox). `keys/release.pub` now carries the new development key, so releases from v1.22.2 verify against it; releases up to v1.22.1 verify against the earlier development key. Neither is the production key: that one is generated on the owner's device at install time (docs/RELEASE-KEY.md).
One command per machine, with no registry and no prebuilt image.
- Two-server HA installers (`install-server1.sh`, `install-server2.sh`) now get the HexArch image themselves: an image already on the machine, else the offline bundle, else `HEXARCH_IMAGE_URL` (a `docker save` tarball, the path a published image asset would use), else they clone the public source at the release tag and `docker build` it on that server. The old behaviour - refusing to continue unless someone had built the image elsewhere - is gone, so the HA path is a genuine one-paste install per node.
- `container/hexarch-setup.sh` works as a standalone download: it fetches the release files itself when the compose files are not next to it, and builds the HexArch image from the public source when there is no offline bundle. `curl -fsSL .../container/hexarch-setup.sh -o /tmp/hx.sh && sudo bash /tmp/hx.sh` is the whole single-server Docker install.
- README rewritten: one-paste commands for the four install paths (Linux single server, Docker single server, two-server HA, Windows), with an honest status line. Fixed the tarball name/folder name version mismatch that would have broken the copy-paste.
- Tested: `bash -n` on every changed script; the image-acquisition ladder driven through all three branches with a recording Docker shim (image already present / `HEXARCH_IMAGE_URL` download + load / clone + build, including the tag-not-found fallback to the default branch); the real `hexarch-setup.sh` piped through stdin, which downloaded and unpacked the actual v1.22.1 release, found the compose files and ran its pre-flight checks. Not tested: `docker build`, `docker load` and `docker run` themselves - the build sandbox has no Docker daemon - so the image path is verified as far as command sequencing, download and error handling, not as a built image.

## 1.22.1
Laptop-kit hotfix before the first real run: the health checks in install-laptop1/2.ps1 used Invoke-RestMethod -SkipCertificateCheck, which does not exist in the stock Windows PowerShell 5.1 (both scripts would have failed at the final step); switched to the same certificate-callback pattern as ha-check.ps1. install-laptop2.ps1 also read the PostgreSQL data directory before setting the superuser password, which would have hung psql on a password prompt; the password is now set first, with a clear error if it is wrong.

## 1.22.0
Two-Windows-laptop test kit and on-device release-key generation.
- Laptop HA kit (`windows-laptop-kit` in the Windows zip): `install-laptop1.ps1` / `install-laptop2.ps1` install HexArch natively on two Windows laptops on the same LAN - laptop 1 hosts the simulated shared archive as an SMB share (mapped to a drive letter ONLY by the active laptop via `laptop-disks.ps1`, mirroring JBOD ownership), real PostgreSQL 16 streaming replication laptop 1 -> laptop 2 (pg_basebackup join), a real floating address on the LAN, one-click failback. No fence device exists on laptops, so automatic failover stays off and failover is a confirmed manual step. Guide: docs/windows/LAPTOP-HA.md; cases: docs/windows/TEST-CASES-LAPTOP-HA.md (L1-L15 plus the automatic `verify-ha -switchover` run, with the report hash-signed by the on-device key).
- On-device release-key generation: the production signing key is now created on the server itself during install, and the owner only chooses the passphrase. Windows `install.ps1` asks for the passphrase and generates `C:\ProgramData\HexArch\release.key`; the Linux `install-server1.sh` runs `hexarch release-keygen` inside the container into the state volume. New: `hexarch release-keygen -out ... -pub ...` CLI, `GET/POST /api/v1/system/release-key` (admin; generate once, refuses overwrite), and an optional `release_passphrase` field on first-run `POST /api/v1/setup`. Key format shared with hexsign (unchanged HXKEY1, PBKDF2 600k + AES-256-GCM); a key made by any of these signs and verifies with the others. docs/RELEASE-KEY.md rewritten for the new flow (no send-the-public-key-first step).
- Test status: Go suites green (new crypto roundtrip/wrong-pass/tamper/format-compat tests, API tests for generate/status/overwrite-refusal/setup-time generation, CLI smoke run: keygen -> hexsign sign -> hexsign verify cross-checked). The PowerShell kit scripts are syntax-reviewed but UNTESTED until the L1-L15 cases run on real laptops; the laptop-run results come back as the signed report described in the test-case document.

## 1.21.1
Fixes from a full two-machine simulation of the container-HA path (two isolated nodes, real PostgreSQL clusters, real installers, simulated JBOD and VIP; all C1-C15 cases plus `verify-ha -switchover`, which passes 21/21):
- install-server2.sh / enable-ha-on-standalone.sh: `psql -U postgres` hung or failed because the image creates only the `hexarch` role; now `-U hexarch`. enable-ha also ran its ALTER SYSTEM statements in one `psql -c`, which PG15+ wraps in a transaction (ALTER SYSTEM forbids it) and the script died before its pg_hba append and db restart; now one statement per `-c`.
- Standby sign-in after a pg_rewind rejoin issued a token and then 401'd every call: the read-only check was only done at startup. The node now re-probes pg_is_in_recovery() on the failing write and keeps the session in memory.
- A node that had taken over returned to standby on restart (VIP dropped, nobody active). The taken-over/released role is now persisted node-locally (ha-mode.json) and resumed at boot only when the catalog epoch still matches, the catalog is not a replica, and the peer confirms it is not active; any doubt leaves the node standby with an alert. Boot-active nodes also re-run the (idempotent) mount hook, so a host reboot brings the disks back.
- peerAlive (the standby's health check of the active) used a TLS-verifying client against the peer's self-signed certificate, so a healthy peer always looked dead; with automatic takeover armed this would have fenced a live server. It now follows the same trust model as the other peer calls (the peer token is the credential).
- With automatic takeover off (the default), a dead active server raised no runtime alert; and a replica standby could not persist alerts at all (read-only catalog). The standby now raises a ha.peer.down warning after N failed checks (clears on recovery), and alerts that cannot persist on a replica still log and notify, deduped on the repeat window. Note: on a replica standby, alerts are notification/log-only until takeover.
- Boot order: the boot mount now runs before the foreign-disk check (the check can only see mounted disks), and a node that finds foreign-owned disks at boot unmounts them again and demands a takeover.

## 1.21.0
Two-server HA on Debian 12 + Docker with PostgreSQL streaming replication, one-click failback, and an "Add a second server" wizard. A single node still runs fully standalone; HA is optional and can be added later.
- Two one-command installers: `packaging/ha/install-server1.sh` (primary) and `packaging/ha/install-server2.sh` (standby). Each installs Docker (offline bundle first, apt second), loads the images, starts PostgreSQL, OpenSearch, chrony and the HexArch container, and wires the floating address (VIP), mount hooks and the promote command. Server 2 copies the catalog with pg_basebackup and runs as a hot standby.
- Catalog replication: the standby runs on a read-only streaming replica (pg_is_in_recovery detection; no schema work, no seeding on a replica; settings arrive through the WAL). Standby sign-in works (sessions in memory while read-only, surviving promotion). Catalog RPO is the replication lag (measured ~20 ms locally, async); synchronous replication (RPO 0) is documented.
- Takeover promotes the replica first (`ha_promote_command`, node-local via `node_settings` in config.json), then fences/mounts/adopts as before. `pg_ctl promote` for Docker is in the generated configs.
- One-click failback: "Fail back to the other server" in the dashboard and `hexarch switchover` (alias `failback`) release this node and ask the peer to take over (peer-token-authenticated `/ha/peer-takeover`, `/ha/peer-release`). Automatic failback exists as an off-by-default setting (`ha_auto_failback` + `ha_rejoin_ready_command` + `ha_auto_failback_delay_sec`). Rejoin uses pg_rewind with a base-backup fallback (see docs/CONTAINER-HA.md).
- Dashboard "High availability" page rewritten: floating address card with the application URL, catalog replication health (streaming peers / replay lag), "Add a second server" wizard (enter the peer IP; authenticated checks for reachability, version, role, replication direction), planned switchover, one-click failback. New endpoints: GET /ha/replication, GET /ha/peer-status, POST /ha/pair-check, POST /ha/switchover.
- Standalone stays the default: a node with no HA config runs independently (TestStandaloneMode), and `packaging/ha/enable-ha-on-standalone.sh` adds the replication role to an existing standalone so a second server can join later.
- API hardening: every documented endpoint is now walked by TestAPIFullCoverage (155 endpoints: no-token auth, RBAC, invalid-JSON bodies, success sweep, 240 concurrent calls, 16 MB round trip; zero 5xx). Five handlers that ignored JSON parse errors (one of them /ha/takeover) are fixed. Fixed a latent bug where every catalog write failed on PostgreSQL clusters with a non-UTF8 default encoding (client_encoding is now pinned to UTF8).
- Container image: adds ntfs-3g and the `hexarch-ha-disks` mount helper for the JBOD map. tests/ha/replication-local.sh proves the whole cycle live with two real PostgreSQL clusters: replication lag, standby sign-in, planned failover, byte-identical read-back, pg_rewind rejoin, reverse replication, one-click failback, audit chain intact.

## 1.20.0
Bare-metal Windows Server HA path, and the Exos 5U84 confirmed as a plain JBOD (OEM answers).
- Windows two-node HA is now the primary path: docs/windows/HA-WINDOWS.md (connection plan: one 12 Gb/s SAS HBA per server to the two IOMs, disk ownership by Windows offline/online instead of LUN mapping, fencing by BMC/IPMI or PDU, VIP on Windows, install order, day-2 rules) and docs/windows/TEST-CASES-WINDOWS-HA.md (W1-W14 with pass criteria).
- PowerShell tools in packaging/multivm/ (also in the Windows zip): install-ha-node.ps1 (one command per node), ha-disks.ps1 (online+mount / unmount+offline the shared disks from a CSV map), ha-check.ps1.
- The fence/mount/umount and alert shell hooks now run through PowerShell on Windows (sh on Unix), so the HA hooks work on Windows Server.
- The VIP manager works on Windows: New-NetIPAddress / Remove-NetIPAddress on the adapter alias; Windows announces the move itself.
- The bay fault LED now follows disk state over SES (sg_ses --set/--clear=fault): lights when a disk turns SUSPECT, clears when it is back ONLINE.
- docs/OPERATIONS.md section 8 rewritten: the 5U84 is a JBOD (OEM-confirmed), so smartctl + SES is the path; the Exos SSH CLI adapter is documented as controller-arrays-only. RFP-COMPLIANCE.md maps the OEM answers to HexArch behaviour.

## 1.19.0
Multi-VM high availability: install scripts, mount hooks, a Proxmox guide and an HA verifier.
- New settings `ha_mount_command` and `ha_umount_command`: HexArch mounts the shared disks itself at takeover and unmounts them at release. The standby keeps the disks unmounted (fstab `noauto`), so two nodes can never write to the same NTFS volumes. When a mount hook is set, takeover first fences the peer (or accepts `SERVER-OFF` / `RELEASED`), then mounts; a failing mount aborts the takeover and the node stays standby. A failing unmount makes release return an error.
- `hexarch verify-ha -a URL -b URL [-vip URL] -user NAME [-switchover]`: checks a two-node install end to end (health, sign-in, exactly one active, standby refuses writes, VIP held by the active node, upload through the VIP) and, with `-switchover`, runs a real planned switchover and switch-back with files verified by hash both ways. Writes `hexarch-ha-report.txt` with SUMMARY and REPORT-SHA256.
- New CLI `hexarch setting list|get KEY|set KEY VALUE` (offline, rejects unknown keys) so install scripts do not hand-edit the database. `hexarch takeover` reads HEXARCH_CONFIRM without prompting.
- packaging/multivm/: `install-ha-node.sh` (one command per VM: base install, role, VIP, peer, fence, hooks, admin, service), `ha-disks.sh` (mount/umount helper with a device map), `proxmox-create-vms.sh` (prints or runs the `qm` commands), `ha-check.sh` (cron-friendly "exactly one active + VIP" check).
- docs/PROXMOX-HA.md: the HA architecture, how takeover works, and the full setup on Proxmox (VMs, SAS HBA passthrough, noauto mounts, VIP, SSH/API fencing, planned and unplanned failover, failback, split-brain rules). docs/TEST-CASES-LINUX-HA.md: Linux and HA test cases with pass criteria.

## 1.18.0
Windows test kit and release key tooling.
- `hexarch verify-install`: checks a running install (health, readiness, PostgreSQL, disks, sets, upload and read-back of 1 and 24 MB, range read, Windows-hostile names, over-long path refused, audit chain, per-disk standalone readability, NTFS) and, with `-disk-dir`, the disk itself (volume NTFS, 64 MB write and read-back, names, 240-character path, case). Writes a report with a final count and a SHA-256 over the report.
- docs/windows/INSTALL-WINDOWS.md and docs/windows/TEST-CASES.md: step by step install and test cases for a Windows machine (PostgreSQL, VHDX test disks, installer, service, static IP dry run and apply, restart, migration).
- `hexsign keygen` now encrypts the private key with a passphrase typed by the owner (PBKDF2 + AES-256-GCM), refuses to overwrite a key. hexsign.exe and keys/release.pub are in the Windows zip. docs/RELEASE-KEY.md.
- install.ps1: `-AllowFolders` for test installs on plain folders.

## 1.17.0
Narrow screens.
- Every page checked at 768 px and 390 px: no horizontal overflow (`tests/ui/widths.js`, 40 of 40). Fixed: dashboard grids and the capacity chart overflowed at 390 px, the audit table at 768 px.
- Below 860 px the menu is a single scrolling row instead of a tall block; wide tables scroll inside their card.

## 1.16.0
Guided setup wizard and PostgreSQL as the default catalog.
- Full-screen first-run wizard: fixed IP, time source, catalog database, disks, first set, optional encryption, summary. Progress is saved, steps can be skipped (marked "skipped") and resumed from Getting started. Works in light theme and at phone width.
- "Fixed IP address: Done" now means a static address is saved, not that no DHCP lease was seen.
- PostgreSQL is the default everywhere. Without `database_url` the server refuses to start; SQLite needs `"database": "sqlite"` (installer `--db sqlite`, Windows `-Sqlite`). The checklist shows PostgreSQL as standard and recommends a move when SQLite is in use.
- New command `hexarch migrate-db -from catalog.db -to postgres://...`: copies every table, refuses a non-empty target, advances id sequences, verifies row counts. Source is only read.
- Windows installer needs `-DatabaseUrl` or `-Sqlite`. The lab uses PostgreSQL when `HEXARCH_DATABASE_URL` is set, else SQLite.

## 1.15.0
First-run experience and in-app guidance.
- Setup: password strength bar, no default account or password; after the first administrator is created the Getting started page opens.
- Getting started: live checklist (address, time source, database, disks, first set, first file, encryption, alerts) with a button per step and a progress bar.
- Feature tour (7 steps), Help button on every page, Guides page (quick start, administrator, standard user, auditor, disk failure, moving disks).
- `/me` reports the catalog database type. `hexarch lab -empty` starts an unseeded server for first-run tests.
- New: docs/QUICK-START.md, browser test `tests/ui/firstrun.js`.

## 1.14.0
- Dashboard regression script `tests/ui/regression.js` (18 of 18 pages load without JS or 5xx errors).
- `TestVIPRealIP`: real `ip` commands on a dummy interface in a private network namespace.
- Removed unused fields (4 minor staticcheck notes remain in tests and bitlocker.go).

## 1.13.0
Production-grade pass, milestone 4: soak, backup and restore matrix, monitoring rules, maturity matrix.
- New tests: concurrent soak with checksum verification (`HEXARCH_SOAK_SECONDS`), backup and restore matrix for 1:1 and 3-copy sets.
- 5 more Prometheus alert rules.
- New doc: MATURITY (state, evidence and open items per area).

## 1.12.0
Production-grade pass, milestone 3: offline signed upgrade, self-test and one-script deployment.
- `hexarch upgrade`: verifies signature and checksum, backs up the catalog, swaps the binary, health-checks, rolls back on failure.
- `hexarch selftest`: end-to-end check of the binary on the machine (3 disks, 3-copy set, writes, reads, checksums, catalog backup and rebuild).
- `deploy.sh`: integrity, preflight, self-test, install dependencies, deploy, verify; stops at the first failure.
- New doc: UPGRADE.

## 1.11.0
Production-grade pass, milestone 2: HA service address, automatic failover, time sync container.
- Built-in VIP manager: active node holds the floating address, standby releases it. API `GET /ha/vip`, `GET /ha/keepalived`.
- Optional automatic takeover on the standby: needs peer failures in a row AND a working fence command, otherwise alert only.
- `container/docker-compose.ha.yml`: chrony container and host networking for the VIP.
- New doc: HA-VIP.

## 1.10.0
Production-grade pass, milestone 1: supply chain and security assurance.
- Go toolchain pinned to go1.26.11. `govulncheck` on the binary: 0 findings (go1.26.6 had 12 standard library findings).
- Fixed: a corrupt chunk size in an encrypted file header could panic the reader (found by fuzzing). Now returns an error.
- New: SBOM (CycloneDX), ed25519 signed `SHA256SUMS`, `cmd/hexsign`, `keys/release.pub`, offline module bundle script, security scan script.
- New tests: authorization matrix over all routes, CSRF, lockout, injection and traversal, fuzz targets.
- New docs: SECURITY-ASSURANCE, SUPPORT-LIFECYCLE; release verification and reproducible-build notes in RELEASE.

## 1.9.0
- Standalone readability (RFP 1.C.6): any single disk of a set holds the complete plain tree of its set. New self-check per disk (dashboard card on Storage sets, `hexarch standalone-check [deep]`, GET /standalone, POST /standalone/check, daily warning alert).
- Each set disk now gets `READ ME FIRST (Windows).txt` and `FILE-LIST.csv` in its root, refreshed daily, after rebuilds and when a set is created.
- Fix: file modified dates are now the capture date (before, the upload time). Rebuilt copies keep it.
- Fix: stored paths are kept under the Windows 259 character limit, including the later `.versions` copy.
- docs/STANDALONE-READABILITY.md lists every case where one disk does not hold everything.
- Tested on Linux only; not on a real Windows PC.

## 1.8.0
- Algorithm suites for encryption at rest (off by default, chosen on the Encryption page): AES-256-GCM (default), XChaCha20-Poly1305, and two post-quantum hybrid suites (X25519 + ML-KEM-768 key wrapping, FIPS 203, from the Go standard library). Hybrid suites encrypt with public keys only, so uploads work while the key ring is locked. New API: PUT /keys/suite.
- Fix: the free offline decrypt tool promised in the docs did not exist. `hexarch decrypt -in FILE_OR_FOLDER -out OUT` now works with no server or database (password or shares).
- BitLocker management from the dashboard on Windows hosts (manage-bde): status, turn on, lock, unlock, store recovery key. Typed confirmations, live-set lock warning, key escrow before turn-on. On Linux it explains what is not possible.
- Not built: ML-DSA signatures (not in the Go standard library; see SECURITY.md).
- Tested: suites round trip, tamper and truncation, hybrid while locked, password change keeps post-quantum keys, decrypt tool on a lab disk, GUI in headless Chrome, BitLocker logic with a simulated manage-bde. Not tested: real Windows and BitLocker.

## 1.7.0
- Encryption page is now a full setup from the browser: set a password (or split key), choose "encrypt all new files", change the password later, download the key ring backup, see how many files are encrypted. Encryption stays off by default.
- New API: GET /keys/overview, PUT /keys/default, POST /keys/passphrase, GET /keys/backup.
- Changing the password re-wraps the data key only. No file is re-encrypted.
- Tested: full flow in headless Chrome (set up, upload, lock, read refused, unlock, change password, read again). Not tested: real hardware.

## 1.6.0
- RFP re-check, clause by clause: docs/RFP-COMPLIANCE.md.
- `hexarch import`: resumable bulk import of existing data (the old 10 TB), keeps capture dates and optionally folders.
- Over-temperature shutdown is now on by default (RFP 1.A.11); works on Windows too.
- Optional VLAN id (802.1Q) in the network settings, CLI and UI (netplan, NetworkManager).
- New docs: INSTALL.md (hardware requirements, steps, troubleshooting), NETWORK.md, 7-day TRAINING.md.
- Tests: import, VLAN, built-in search by keyword, date range, tag and fuzzy.

## 1.5.0
- Automatic move to the next set when space runs out. If the best set cannot hold the file, HexArch uses the next healthy set of the same profile that can (placement mode and project affinity still apply). If a set fills up during a write, the file restarts on the next set (staged, SFTP-spooled and API-complete uploads). The user sees "Not enough space in set X, moving to the next set" in the web UI (files page and chunked upload), in the API response (`notices`), in the FTPS reply line, in the alerts and in the audit log (`upload.set_full`).
- If no set can hold the file it is refused with a clear 507 message and an audit entry (`upload.refused`).
- A full disk is no longer counted as a failing disk.
- FTPS honours the ALLO size hint when choosing a set.

## 1.4.0
- No file size cap. The old (unused) max_upload_gb default of 200 is now 0 = unlimited; an admin may still set one.
- Resumable uploads survive a server restart (state kept next to the staged bytes), can be aborted (DELETE /uploads/{id}), refuse chunks past the declared size and answer 507 when the disk is full.
- Large uploads are staged on the archive disk with the most free space (_ARCHIVE/staging), not the system disk. Setting staging_dir overrides. Abandoned staging files are removed after upload_expire_hours (72).
- FTPS uploads stream straight into the archive with no temporary copy. SFTP spools in the staging folder.
- Up-front space check: a file that cannot fit on one set is refused with 507 before any byte is written.
- Previews are skipped above proxy_max_gb (20); the viewer streams the original with Range. Image thumbnails skip huge images.
- Web UI: files over 256 MB upload in 32 MB chunks with progress, speed, automatic retry and resume.
- Docs: LARGE-FILES.md, NTFS volume size limits for 24 TB drives.

## 1.3.0
- Video and audio previews with ffmpeg (480p MP4 + poster, AAC + waveform), generated in the background, rebuildable, never part of the archive copies.
- In-browser viewer: play video and audio with seeking, view images, PDF and text, then download the original.
- Universal file support: any file type is accepted and stored; 380+ extensions classified (CAD, 3D, GIS, medical, email, database, scientific, fonts and more); unknown files are classified by their first bytes; support matrix at GET /formats.
- Deletion control: DELETE /files/{id} is closed. Deleting needs a request with a reason, a super admin approval (password), and a typed confirmation (password). Emptying the recycle bin is gated the same way. New Deletions page. Every step is in the audit log. Automatic purge is off by default.
- `hexarch bench`: disk, hash and archive-pipeline throughput against a Mbps target.
- Fix: unknown extensions no longer depend on map order (dwg/dxf now CAD).

## 1.2.0
- RBAC: custom roles, 13 permissions, user management UI, sessions, sign-in history, unlock, force sign-out.
- NTFS: file system detection and policy, Windows path and name rules, alert, docs.
- Network: static IP only (no DHCP), GUI and `hexarch netcfg`, rollback timer. Time: host or NTP mode, built-in NTP server.
- Logs and metrics: log store, search and chart, host monitor, over-temperature shutdown, Prometheus metrics, Grafana stack.
- Docker: single-command `hexarch-setup.sh`, OpenSearch container, offline bundle with Docker packages.
- Search: optional OpenSearch with automatic fallback, text extraction from office documents and PDF.
- Integrations: scoped API keys, signed webhooks, Python SDK, audit CSV and compliance reports, backup to external drive with verify and restore, optional plain FTP (off).
- Operations: /ready, support bundle (`hexarch diagnose`), `hexarch config-check`, config validation at start.
- Docs: handover set, manuals, DR, ATP, ISO 27001 mapping, diagrams.
- Fix: web UI sources were missing from the v1.1.0 repository (a gitignore rule hid them).

## 1.1.0
PostgreSQL catalog, containers, FTPS, UI refresh.

## 1.24.0 - observability as a product

Server and storage metrics, dashboards that ship with the release, and an optional log
pipeline, all offline. The monitoring that already existed (Prometheus, Grafana, an alert
file) is now a proper profile instead of a corner of the container stack.

Metrics: the exposition went from 15 names to 39. Storage side: per set health, service mode,
scrub age, files and bytes; per disk free, size, temperature, SMART health, I/O error count and
power-on hours; pool capacity, used and free; archive bytes. Server side: catalog replica flag,
jobs by state with the age of the oldest queued job, job errors, alerts by level and state,
log lines stored per level, ingest endpoints enabled, write and read byte counters, build info.
Counters end in _total; every family is declared once with a type; label values are escaped.

Dashboards: "HexArch storage" (12 panels), "HexArch server" (11 panels) and "HexArch logs"
(3 panels) are provisioned alongside the existing overview.

Log pipeline, optional: Loki stores the logs (filesystem, 30 day retention, no object store) and
Vector ships them from the Docker log stream, with a 1 GB disk buffer for a Loki restart. The
app can write one JSON object per line (HEXARCH_LOG_JSON=1, set by the log profile) so the
shipper gets level and message as fields instead of guessing from prose. Logstash was not
adopted: a JVM service costing 0.6 to 1 GB of memory to move a few hundred lines a second is
out of proportion on the appliance. Fluent Bit and Promtail were considered and rejected with
reasons in docs/OBSERVABILITY.md.

Install: `hexarch-setup.sh --monitoring` (Prometheus + Grafana, unchanged) and the new
`--logs` (adds Loki + Vector, implies --monitoring). Both stay off by default. The offline
bundle now carries the Loki and Vector images in images/logs.tar.gz.

Sixteen alert rules (was nine): disk SMART failing, disk I/O errors, set not healthy, pool
almost full, job errors, job queue stuck, and no log lines stored.

Tests: the exposition is parsed the way a scraper parses it (declared families, valid labels,
numeric values, the names the dashboards use); the JSON log line and the plain default line;
every dashboard panel and alert rule checked against the metric names read out of
internal/core/observe.go, so a dashboard that drifts from the code fails the build; the Vector
config's sections and inputs; the Loki datasource and logs dashboard wiring.

Tested in the sandbox: all of the above, as Go tests. Untested: no Docker daemon exists here,
so nothing ran against a real Prometheus, Grafana, Loki or Vector: no dashboard was rendered
in a browser, no alert fired, and the Vector config was not loaded by Vector itself. Image tags
were confirmed to exist on Docker Hub, not pulled.

## 1.23.0 - installer hardening sweep

Every install path that writes a config file, a service registration, a firewall rule or a
service unit now proves what it wrote before it reports success, and a test fails the build
when a new write appears without a matching read-back.

Found and fixed (same class, all paths, not one instance):

- Linux `install.sh` built its config with an unescaped here-document: a `--host` value
  containing `"` or `\` produced a config file that could not be parsed, and the installer
  printed "wrote /etc/hexarch/config.json" anyway. Reproduced on the published v1.22.8
  script: `--host 'weird"name\path'` wrote a file that fails with
  `invalid character 'n' after object key:value pair`. Values are now JSON-escaped and the
  file is read back by `hexarch config-check` before anything is started.
- Linux `--disks 'a/*,b/*'` wrote one glob containing a comma instead of two globs. It is
  now always a JSON array, one element per comma-separated glob.
- `packaging/ha/install-server1.sh`, `install-server2.sh`: the same unescaped here-document
  for `peer_token`, VIP and peer values, and no read-back at all. Escaped, syntax-checked,
  and the app container now runs `hexarch config-check` on the mounted config before the
  script continues.
- `packaging/multivm/install-ha-node.sh`: the jq edit of the node identity was never
  validated. It is now checked with `config-check`, and the node runs `install-check`.
- Windows `install-laptop1.ps1`, `install-laptop2.ps1`, `install-ha-node.ps1`: config and
  `laptop-share.json` were written with `ConvertTo-Json | Set-Content`, which writes ANSI on
  PowerShell 5.1 (mangling any non-ASCII value) and was never read back. All JSON writes now
  go through one helper: UTF-8 without BOM, `-Depth 10`, atomic replace, then `config-check`.
- Windows `install.ps1`: the config write used ConvertTo-Json's default depth of 2 (a nested
  `node_settings` object would have been flattened into a string); the firewall rule was
  created with `-ErrorAction SilentlyContinue` and reported as opened without ever being
  read back; a re-install could race the old service's deletion. All three fixed: depth 10,
  the rule is read back (port, direction, enabled) and the install fails if it is not right,
  and the installer waits for the old service to disappear.
- Windows `install-laptop1.ps1` appended to `pg_hba.conf` without checking the file ended
  with a newline (a joined last line breaks the file) and without reading the lines back.
- The Windows start-failure message still said the service log is not captured; it now
  points at `%ProgramData%\HexArch\logs\hexarch.log`.

New: `hexarch install-check`, the operator self-check. No login, no network: it reads the
config file (including a byte-order mark), validates it, writes and removes a file in the
data directory, loads the TLS pair and reports its expiry, checks the catalog endpoint is
reachable, dials the listen address, asks the service manager, checks the release key, the
log directory and whether the disk globs match anything. Exit code 2 if any check fails, so
it can be used in a script. `install-check` and `verify-install` are complementary: the
first is local and credential-free, the second is end-to-end with an administrator login.

New test: `tests/installer/lint_test.go` walks every `.sh` and `.ps1` under `packaging/` and
`container/` and fails when a config write has no read-back, when `ConvertTo-Json` has no
`-Depth`, when JSON goes through `Set-Content`, when `-Encoding UTF8` appears (BOM on
PowerShell 5.1), when a service or firewall rule is created without being read back, when
`disk_globs` is written as a string, or when a compose/unit start has no readiness check.
A second test proves the rules still catch known-bad lines, so the lint cannot go quiet.

Note: the development signing key was regenerated for this release (the build sandbox does not keep it between runs); production keys are generated on the device at install and never leave it.

Untested: every PowerShell change above. No Windows machine was available; the scripts were
checked by reading them and by the lint test, not by running them. `install-check`'s Windows
branches (`sc.exe query`, the log directory check) are in the same position. The Linux paths
were run: `install.sh` in a staging root with a hostile `--host` value and two globs, and
`install-check` against a live server (8 passed, 0 failed, 4 warnings), a BOM config and a
malformed config.
