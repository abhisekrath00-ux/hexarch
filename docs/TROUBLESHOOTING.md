# Troubleshooting

First three commands for any problem:

```
hexarch status            # disks, sets, open alerts
hexarch config-check      # is the configuration valid?
hexarch diagnose          # writes a support bundle (no passwords, no file contents)
```

The web UI has the same: Alerts page, Logs and metrics page (search, level filter, chart, download), and `GET /api/v1/ready` shows which readiness check fails. `GET /api/v1/diagnostics` (admin) downloads the bundle without shell access.

| Symptom | Likely cause | What to do |
|---|---|---|
| Service will not start, message "configuration problems" | Bad value in config.json | `hexarch config-check` names the key |
| "cannot start: ... database" | PostgreSQL down or wrong `database_url` | Check the db container or service; password is in `/etc/hexarch/config.json` or `.env` |
| `/ready` returns 503 with `disks: 0 disks online` | Disks not mounted | Mount the JBOD file systems, then `Disks > Scan` |
| `/ready` says writes are frozen | Epoch mismatch, foreign disk set, or takeover pending | See DR.md "Takeover". The message says which |
| Disk refused at initialise: not NTFS | `filesystem_policy` is `ntfs` | Format NTFS (WINDOWS-NTFS.md) or set `filesystem_policy` to `any` |
| Alert `disk.not_ntfs` | A disk was remounted with another file system | Remount as ntfs3 or ntfs-3g |
| Alert `search.opensearch_down` | OpenSearch container stopped or out of memory | `docker compose ps`, `docker compose logs opensearch`. Search keeps working on the built-in engine. After it returns run Reindex |
| OpenSearch will not start, "max virtual memory areas" | `vm.max_map_count` too low | `sudo sysctl -w vm.max_map_count=262144` (the setup script does this) |
| Search shows old or missing hits | OpenSearch missed events while down | Integrations page, Search engine, Reindex (or `POST /api/v1/search/reindex`) |
| Clock alerts (`time.drift`, `time.unreachable`) | NTP server unreachable or clock jumped | Time page: check mode and servers. In `host` mode fix the OS clock |
| Network apply reverted by itself | You did not confirm within 90 s | The previous settings were restored on purpose. Apply again and press Confirm |
| Lost access after IP change | Wrong gateway or interface | Use the console: `hexarch netcfg --interface IF --address IP/24 --gateway GW --apply` |
| Backup alert `backup.failed` | Drive not mounted, full, or a source copy is damaged | Mount the drive, run the backup again (it resumes). The alert text names the first failing file |
| Webhook shows failures | Receiver down or wrong URL | Integrations page, Test. Deliveries retry 3 times then count a failure |
| User locked out | Too many wrong passwords | Users page, Unlock, or `hexarch user reset NAME` |
| Audit chain broken | Audit table edited outside HexArch | `hexarch verify-audit` reports the first bad record. Keep the evidence; do not repair silently |
| Over-temperature shutdown happened | Three hot readings in a row above `host_temp_crit_c` | Fix cooling first. Check Alerts for which sensor |

## Collecting evidence for support
1. `hexarch diagnose out.tar.gz`
2. Note the time of the problem and what was being done.
3. Send the bundle. It contains settings with secrets masked, disk and set states, alerts, the last 5000 log lines and the audit-chain result. It does not contain file names from the archive other than those mentioned in log lines.

## Log levels and where logs live
Logs go to stdout (journald or `docker logs`) and into the catalog (`logs` table, retention `log_retention_days`, default 90). The Logs page and `GET /api/v1/logs` query that table. Prometheus metrics: `/api/v1/metrics`.
