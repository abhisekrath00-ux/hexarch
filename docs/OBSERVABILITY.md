# Observability

HexArch ships its own monitoring and log view. Nothing in this document is required to run
the archive: the dashboard has a "Logs and metrics" page, the server keeps a log in its
catalog, and `/api/v1/metrics` answers in Prometheus format. The optional profile adds the
standard tools for a site that wants dashboards, retention and log search outside the app.

## What is always on

| Surface | Where | Notes |
|---|---|---|
| Metrics | `GET /api/v1/metrics` | Prometheus text format, bearer token with the Auditor role |
| Metric history | `GET /api/v1/metrics/history?key=...` | stored samples, retention set by `metrics_retention_days` |
| Log | dashboard, "Logs and metrics" | every line the service writes, stored in the catalog, searchable, `log_retention_days` |
| Alerts | dashboard, "Alerts" | disk, set, job, clock and replication rules, with e-mail, syslog and SNMP hooks |
| Log format | `HEXARCH_LOG_JSON=1` | one JSON object per line: `{"ts","level","service","msg"}` |

## The optional profile

```bash
sudo bash hexarch-setup.sh --monitoring          # Prometheus + Grafana (metrics)
sudo bash hexarch-setup.sh --logs                # the above plus Loki + Vector (logs)
```

`--logs` implies `--monitoring`. Both are off by default: a two-disk site should not pay for
four extra containers. Air-gapped sites get every image from `container/make-offline-bundle.sh`,
which pulls Prometheus, Grafana, Loki and Vector into `images/`.

What starts:

| Container | Image | Job |
|---|---|---|
| prometheus | `prom/prometheus:v2.54.1` | scrapes `/api/v1/metrics` every 30 s, keeps 180 days, runs the alert rules |
| grafana | `grafana/grafana-oss:11.2.0` | dashboards: HexArch overview, storage, server, logs |
| loki | `grafana/loki:3.5.1` | log store, filesystem, 30 day retention, no object store |
| vector | `timberio/vector:0.49.0-alpine` | reads the app container's log from the Docker socket, parses it, ships it to Loki |

## The log shipper decision

Logstash was named in the request. It is not what is shipped, for these reasons:

- **Memory and size.** Logstash is a JVM service: roughly 0.6 to 1 GB of memory once warm, for
  a job that moves a few hundred lines a second on this appliance. Vector is a single static
  binary, about 55 MB as an image, tens of MB resident. The same box runs PostgreSQL, the
  archive service and (optionally) OpenSearch; 1 GB for log shipping is a poor trade.
- **Air-gapped operation.** Both work offline, but Logstash pulls a JDK base image and a
  plugin tree, which is more to carry and more to keep patched on a site with no internet.
- **Failure behaviour.** Vector buffers to disk when Loki is down (`[sinks.loki.buffer]`,
  1 GB, `drop_newest` when full), so a Loki restart does not lose the lines that explain it.
  Logstash can do this too, with more moving parts.
- **Config review.** Vector's config is one TOML file a site can read in a minute, and the
  test in `tests/observability` checks that every `inputs` names a section that exists.

Considered and rejected:

- **Fluent Bit** is lighter still, but its Loki output is a separate plugin with its own
  release cadence, and multi-line handling would have to be configured twice (container side
  and shipper side). Vector parses the JSON the app already writes, with no plugin surface.
- **Promtail** only pushes to Loki and is on its way to being folded into Grafana Alloy. A
  component that is being retired is a bad dependency for a ten-year appliance.
- **Structured logs plus a reader only** (no shipper, no Loki): this is what the product does
  by default, and it stays the default. It does not give retention beyond the catalog's
  `log_retention_days`, log search across months, or log based alerting in Grafana, which is
  what "a proper product" asks for. The optional profile adds those without forcing them.

## Metrics exported

Server: `hexarch_up`, `hexarch_build_info`, `hexarch_uptime_seconds`,
`hexarch_catalog_replica`, `hexarch_users`, `hexarch_alerts_open`, `hexarch_alerts{level,state}`,
`hexarch_jobs{state}`, `hexarch_job_errors_total`, `hexarch_jobs_queued_oldest_seconds`,
`hexarch_log_lines{level}`, `hexarch_ingest_endpoints_enabled`, `hexarch_host_load1`,
`hexarch_host_memory_available_bytes`, `hexarch_host_memory_total_bytes`,
`hexarch_host_temp_celsius{sensor}`, `hexarch_clock_offset_seconds`,
`hexarch_write_bytes_total`, `hexarch_read_bytes_total`.

Storage: `hexarch_files`, `hexarch_files_bytes`, `hexarch_disks_total`, `hexarch_disks_online`,
`hexarch_disk_state{disk,bay,state}`, `hexarch_disk_free_bytes{disk}`,
`hexarch_disk_size_bytes{disk}`, `hexarch_disk_temp_celsius{disk}`,
`hexarch_disk_errors_total{disk}`, `hexarch_disk_power_on_hours{disk}`,
`hexarch_disk_smart_ok{disk}`, `hexarch_pool_size_bytes`, `hexarch_pool_free_bytes`,
`hexarch_pool_used_bytes`, `hexarch_set_healthy{set,protection}`, `hexarch_set_service_mode{set}`,
`hexarch_set_scrub_age_seconds{set}`, `hexarch_set_files{set}`, `hexarch_set_bytes{set}`.

Sixteen alert rules ship in `container/monitoring/alerts.yml`: service down, disk not online,
disk almost full, disk hot, disk SMART failing, disk I/O errors, set not healthy, pool almost
full, job errors, job queue stuck, no log lines stored, clock drift, server hot, low host
memory, open alerts pending, restarted recently.

A test (`tests/observability`) fails the build when a dashboard panel or an alert rule
references a metric the server does not export, when the Vector config pipes from a section
that does not exist, or when the log profile stops being wired together.

## Tested, and not

Tested in the build sandbox: the exposition itself (parsed line by line as a scraper would,
labels escaped, every family declared and sampled, the names the dashboards use), the JSON log
line, the plain log line staying plain by default, the dashboards and alert rules against the
exported metric names, the Vector config's structure and inputs, the Loki datasource and the
logs dashboard wiring.

Not tested: nothing here ran against a real Prometheus, Grafana, Loki or Vector. The sandbox
has no Docker daemon. That means no dashboard has been rendered in a browser, no alert has
fired, and the Vector config has not been loaded by Vector itself. Image tags were checked
against Docker Hub (`grafana/loki:3.5.1`, `timberio/vector:0.49.0-alpine` both exist), not
pulled. Treat the profile as shipped-but-unproven until it runs on a real host.
