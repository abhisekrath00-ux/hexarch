# Changelog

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
