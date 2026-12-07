# Integrations

## REST API and OpenAPI
Everything the UI does goes through `/api/v1`. Live reference: `/api/v1/openapi.json` and [API.md](API.md).

## API keys
Integrations page (API keys), or `POST /api/v1/me/tokens` with `{name, scope, expires_days, projects}`. The key (starts `hxa_`) is shown once.
- `read`: GET only. No administration routes.
- `write`: read and write files and jobs. No administration routes.
- `full`: whatever the owning user can do.
- `projects`: comma list; the key only sees those projects.
- A limited key cannot create more keys. Keys expire on the date given and stop working if the user is disabled or deleted.
Use `Authorization: Bearer hxa_...`.

## Outbound webhooks
`POST /api/v1/webhooks` `{name, url, events}`; events: `alert`, `file.stored`, `job.done`, `job.failed`, `test`, or `*`. Each delivery is JSON `{event, ts, host, data}` with headers `X-HexArch-Event` and `X-HexArch-Signature: sha256=<hex HMAC-SHA256 of the raw body with your secret>`. A non-2xx answer is retried 3 times (1 s, 2 s, 4 s) then counted as a failure. Test button: `POST /api/v1/webhooks/{id}/test`. See `examples/webhook_receiver.py`.

## Python SDK
`sdk/python` (standard library only): `Client.upload`, `search`, `download` (with byte ranges), `alerts`, `audit`, `create_webhook`, `verify_signature`. See `examples/`.

## File transfer protocols
SFTP and FTPS endpoints (config `ingest`, up to 4, each maps to a project and a folder). Plain FTP is not offered by default because it sends passwords in clear text. To use it set the endpoint `protocol` to `ftp` AND the setting `ftp_plain_allowed` to `true` (both are needed; a warning is logged at start). Only on an isolated network where you accept clear-text passwords.

## Alert outputs
Email, syslog, SNMP trap, webhook (`webhook_url` setting for a single alert URL, or the signed webhooks above), command for SMS.

## Prometheus and Grafana
`docker-compose.monitoring.yml` adds both with a provisioned dashboard. Scrape `/api/v1/metrics` with the token in `HEXARCH_METRICS_TOKEN` (read-only, opens nothing else).

## Reports
`GET /api/v1/reports/audit?from=&to=` (CSV, formula-safe), `GET /api/v1/reports/compliance?format=html|json`. Permission `reports.export`.

## Backup to an external drive
Settings: `backup_target` (a mounted folder on a separate drive), `backup_enabled`, `backup_interval_hours`. `POST /api/v1/backup/run`, `GET /api/v1/backup`, `POST /api/v1/backup/verify`, `POST /api/v1/backup/restore/{id}`. Copies are made as stored, incremental, SHA-256 checked, with a catalog snapshot. A target inside an archive disk is refused. Plain FTP is not used for backup.
