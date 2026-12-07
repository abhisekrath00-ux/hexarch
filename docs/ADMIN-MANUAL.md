# HexArch administrator manual

For the person who installs, configures and looks after the archive. Users of the archive read USER-MANUAL.md.

## 1. Install
- Docker (recommended): copy the bundle to the server and run `sudo ./hexarch-setup.sh`. It checks what is missing (Docker, Compose, memory, `vm.max_map_count`), installs it from the bundle or the package manager, asks for a static IP, and starts HexArch, PostgreSQL and OpenSearch. `--check` only reports. See CONTAINERS.md.
- Linux package: `sudo ./install.sh` (OPERATIONS.md). Windows: `install.ps1`.
- First visit `https://<server>:8443`: create the first administrator, then set the static network address on the Network and time page.
- Air-gapped: no internet is needed after the bundle is copied. There is no DHCP anywhere; the address is always fixed.

## 2. Disks
1. Format each disk NTFS (WINDOWS-NTFS.md). HexArch refuses other file systems at initialise unless Settings `filesystem_policy` is `any`.
2. Mount under the disk folder (default `/srv/hexarch/disks/<name>`).
3. Storage sets page, Scan, then Initialise each blank disk. Create sets from the proposal: P1 = 2 copies, P2 = 3 copies (1:2). Mark one disk per enclosure as hot spare.
4. Enclosure page shows the 84-bay map and lets you light the locate LED.

## 3. Users and roles
Users page. Create users, assign a role, give project access, reset passwords, unlock, force sign-out, see sessions and sign-in history. Roles: `admin`, `standard`, `auditor` are built in; add custom roles by choosing from the 13 permissions. Changes apply at once without a new sign-in. The last administrator cannot be deleted or disabled. Password rules and lockout are in Settings.

## 4. Network and time
Network and time page: pick interface, enter address, prefix, gateway, DNS. DHCP cannot be selected. Apply starts a 90 second timer: press Confirm when the page still answers, otherwise the old settings return. Inside Docker the page prepares a host script instead.
Time: `host` mode uses the server clock. `ntp` mode follows listed NTP servers (HexArch alerts on drift but never steps the OS clock). Turn on the built-in NTP server to serve time to other machines on the isolated network (UDP 123). A chrony.conf is offered for the host.

## 5. Protection and care
Policies set the default profile, scrub interval, rebuild speed, trash days and spare use. Jobs page shows rebuilds and scrubs. Alerts page: acknowledge with a note; critical alerts repeat until acknowledged.

## 6. Search
Built-in always; OpenSearch when running. Integrations page shows which answers and lets you Reindex. SEARCH.md.

## 7. Logs, metrics, monitoring
Logs and metrics page: search logs by text, level and time, see the chart, download. Host CPU, memory and temperature are shown; set `host_temp_warn_c` and `host_temp_crit_c`. Three hot readings in a row above critical start a safe shutdown (`shutdown_command`). Optional Grafana: `docker compose -f docker-compose.yml -f docker-compose.monitoring.yml up -d`.

## 8. Backup, reports, integrations
**Bring in existing data (for example the old 10 TB).** Mount the old drive read-only, then run `hexarch import -src /mnt/old -dry-run` to count, then `hexarch import -src /mnt/old`. Top-level sub-folders become projects (or use `-project NAME`). The file modified time becomes the acquisition date, so Year/Month/Date folders follow the real capture date. `-keep-folders` keeps the source sub-folders under the project. Every file is hashed and mirrored like a normal upload. The run is resumable: stop with Ctrl+C or when space runs out, add disks, run the same command again. Failed files are listed and retried next time. With SQLite stop the service first; with PostgreSQL it can run beside the service.

Integrations page: API keys, webhooks, backup to an external drive (set `backup_target`, run, verify), audit CSV and compliance report downloads. INTEGRATIONS.md.

## 9. High availability and moving the JBOD
High availability page and DR.md. Always power the other server off first.

## 10. Encryption
**Decision (user, Dec 2026): per-file encryption is OFF by default and can be switched on when required.** With it off, every disk opens on any Windows PC with no special software (RFP 1.C.6). Turn it on per policy (Policies page, Encrypt) or for everything (setting `encryption_mode`), or use BitLocker, when a site needs encryption at rest (RFP 6.7.1). Transfers are always encrypted (TLS, SFTP, FTPS).
Encryption page: unlock with the passphrase after each restart if encryption is on. Store the data key escrow and BitLocker recovery keys in a second safe place.

## 11. Updates
Take a catalog snapshot (`hexarch backup`), install the new package or image, check `hexarch config-check`, open the dashboard, confirm `/api/v1/ready`. Roll back by installing the old binary (schema changes are additive).

## 12. When something is wrong
TROUBLESHOOTING.md. Create a support bundle with `hexarch diagnose`.
