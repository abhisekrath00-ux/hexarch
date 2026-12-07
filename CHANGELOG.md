# Changelog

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
