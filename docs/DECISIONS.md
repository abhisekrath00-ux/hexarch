# Decision log

| # | Decision | Why | Date |
|---|---|---|---|
| 1 | Plain files in plain folders on each disk, no custom container format | Any Windows PC can read a disk; no vendor lock-in; the RFP asks for it | 2026-12 |
| 2 | Disks use NTFS, policy enforced at disk initialise | Customer requirement: readable on any Windows PC. Setting `filesystem_policy=any` turns it off | 2026-12-07 |
| 3 | PostgreSQL is the default and standard catalog everywhere; SQLite only by explicit opt-in (`"database": "sqlite"`) for tiny installs and the lab | Many users, concurrency, backup tooling. One code path through `dialect.go` | 2026-12-07 |
| 4 | Catalog is a rebuildable index, manifests on disks are the truth | A lost catalog server must not lose data | 2026-12 |
| 5 | 1:2 protection means 3 copies (original plus 2) | Confirmed by the customer | 2026-12-07 |
| 6 | Manual JBOD plug-over, epoch plus fence, no automatic split-brain risk | Customer chose manual move. Automatic takeover with shared SAS disks can corrupt data | 2026-12 |
| 7 | Air-gapped design: no DHCP, static IP set in the GUI or CLI, rollback timer on apply | Customer deployment is an isolated network | 2026-12-07 |
| 8 | Time: host clock or built-in NTP (own SNTP, no extra daemon). HexArch never steps the OS clock | Safe default; the OS or chrony owns the clock | 2026-12-07 |
| 9 | Search: built-in PostgreSQL/SQLite engine always on; OpenSearch (Apache 2.0) optional and on by default in Docker Compose, with automatic fallback | Customer wants Elasticsearch-class features. OpenSearch is open licence and offline friendly. Fallback keeps search alive if the 2 GB container fails. Elasticsearch itself was rejected: licence and size | 2026-12-07 |
| 10 | Logs and metrics: built-in log store and charts, plus optional Prometheus and Grafana containers | Works with zero extra containers; Grafana for sites that want it | 2026-12-07 |
| 11 | RBAC: permissions are fixed (13), roles are editable, three built-in roles | Simple to audit; custom roles for each site | 2026-12-07 |
| 12 | Scoped API keys (read, write, full) and signed webhooks instead of an SDK-only integration | RFP lists an optional SDK; a small stdlib Python SDK sits on the REST API | 2026-12-07 |
| 13 | Plain FTP exists but is off by default (needs endpoint protocol `ftp` plus setting `ftp_plain_allowed`); SFTP and FTPS are the supported protocols | Plain FTP sends passwords in clear text | 2026-12-07 |
| 14 | BitLocker is key escrow and recording only | HexArch does not drive BitLocker; Windows does | 2026-12 |
| 15 | Web UI is plain JavaScript with no build step | Offline builds, nothing to install, easy to patch on site | 2026-12 |
