# Operations guide

## 1. Install

**Disk sizing note:** with 24 TB drives a rebuild takes about 27 hours at full speed (about 44 hours at the default 150 MB/s cap). A P1 set has one copy during that time. Use P2 for important data, keep a hot spare, and mix drive batches inside a set.

**Linux or a Proxmox VM guest:** `sudo ./install.sh`. It creates the `hexarch` user, `/etc/hexarch/config.json`, `/var/lib/hexarch`, a systemd unit, and installs `smartmontools` and `sg3-utils` when it can. Options: `--yes` (no questions), `--disks GLOB`, `--host NAME`, `--no-start`, `--no-systemd`, `--db postgres|sqlite` and `--database-url URL`. By default it installs PostgreSQL on the same server, creates the `hexarch` database with a random password and writes `database_url` into the config. Use `--database-url` to point at an existing PostgreSQL instead, `--db sqlite` only for a small single-user install (writes `"database": "sqlite"`). On Windows pass `-DatabaseUrl postgres://...` or `-Sqlite` to install.ps1.

**Docker / Docker Compose:** see [CONTAINERS.md](CONTAINERS.md) (includes an offline bundle for air-gapped sites).

**Windows:** elevated PowerShell, `install.ps1`. Registers the Windows service `HexArch` and opens TCP 8443.

First visit `https://<server>:8443`: create the administrator. Copy `/var/lib/hexarch/tls/ca.crt` to client PCs and trust it to remove the browser warning.

`hexarch menu` is an interactive admin menu (status, add admin, reset password, takeover, release, backup, restart, logs).

## 2. Config file (`/etc/hexarch/config.json`)

| Key | Meaning |
|---|---|
| `node_id` | Name of this server. Must differ between the two servers. |
| `role` | `active` or `standby` (a standby does not mount disks until *Take over*). |
| `data_dir` | TLS keys, temp uploads and (SQLite only) the catalog file. |
| `database_url` | `postgres://user:password@host:5432/hexarch`. Required unless `"database": "sqlite"` is set. Also read from `HEXARCH_DATABASE_URL`. |
| `database` | Only `"sqlite"` is accepted: explicit opt-in to the embedded SQLite file, for tiny installs. Without it and without `database_url` the server refuses to start. To move a SQLite catalog to PostgreSQL: stop HexArch, run `hexarch migrate-db -from /var/lib/hexarch/catalog.db -to postgres://user:pass@host:5432/hexarch` (target must be empty, source is only read, row counts are checked per table), put the URL in `database_url`, delete `"database": "sqlite"`, start. Search indexes are rebuilt by PostgreSQL itself. |
| `listen` | Web address, default `:8443`. |
| `public_host` | Name or IP put in the TLS certificate. |
| `disk_globs` | Where archive disks are mounted, e.g. `["/srv/hexarch/disks/*"]` (each match is one disk). |
| `hot_folder` | Optional folder watched for files. Sub-folder name = project; loose files go to project `Inbox`. Done files move to `.done`, failures to `.failed`. |
| `ingest` | Upload endpoints `{name, port, project, enabled, bind, protocol}`. `protocol` is `sftp` (default) or `ftps` (explicit FTP over TLS; also set `pasv_min`, `pasv_max` and open those ports; `public_ip` when behind NAT). Create user names in the Ingest page. |
| `enclosures` | `{id, name, bays, cols, sg_device}`; `sg_device` (e.g. `/dev/sg3`) enables SES locate LEDs. Default 84 bays for the Exos 5U84. |
| `array` | Controller array adapter, see below. |
| `simulate_smart` | Lab only. |

`placement_mode` (Settings): `balance`, `fill-first` or `project`.

All other settings (alerts, rebuild speed, retention, lockout, thresholds) are in the web UI under **Settings** and stored in the catalog; defaults are listed in `internal/core/db.go`.

## 3. Disks and sets

1. Present each disk to the OS as its own volume, format it (NTFS or ext4/XFS), mount it. Do not use RAID on the disks: HexArch does the mirroring.
2. **Enclosure > disk > Manage** or `POST /disks/init`: registers a blank disk. A folder that already contains other data is refused unless you type the confirmation.
3. Give every disk a bay number (Manage > Set bay) and print its QR label.
4. Mark one or two disks as **hot spare**.
5. **Sets > New set**: choose profile (P1 = 2 copies, P2 = 3 copies) and the disks. A policy decides which files go to which profile (Policies page).

## 4. A disk fails

1. A critical alert appears on the dashboard and goes out by e-mail, syslog, SNMP trap, webhook or SMS command, repeating and escalating until acknowledged.
2. If a spare exists the rebuild starts by itself. Progress is on Dashboard and Jobs.
3. Find the failed disk: Enclosure > click it > **Locate** lights the bay LED (or blinks activity).
4. Replace it. Initialise the new disk, mark it spare (or use *Replace* on the set). The rebuild copies everything from the surviving copy and verifies each file.
5. While a P1 set is degraded there is one copy only. New writes skip degraded sets. Keep the window short: use **Urgent** on the Jobs page to rebuild at full speed.

## 5. Two servers: moving the JBOD

Planned: on server A, **High availability > Release disks**. Move the cable or map the volumes to B. On B, **Take over**.

Server A has failed: make sure A is off (pull its power). Connect to B. On B, **Take over** and type `SERVER-OFF`. B restores users, settings and catalog from the disks and replays all manifests. Check **Audit** and the file count.

If A later boots, it sees the newer epoch and freezes writes. Reinstall or keep it as the standby.

## 6. Backup and disaster recovery

- With PostgreSQL also run your normal database backup (`pg_dump -Fc hexarch`). It is the fast restore path; the disk snapshots and manifests remain the safety net.
- The catalog is snapshotted to every disk every `catalog_backup_hours` (and on demand). The disks themselves hold all files and manifests.
- Total catalog loss: `hexarch rebuild-catalog` (or UI). Users and settings come from the newest snapshot on the disks.
- A single disk read on a PC: open `Data/` normally. If files are encrypted use the offline decrypt tool from `_ARCHIVE/tools/` with the keyring file and your passphrase.
- RFP note: 1:1 does not survive two disks failing or the room being lost. Keep an offline copy (a third disk set rotated off-site) for that.

## 7. Encryption
**Decision (user, Dec 2026): per-file encryption is OFF by default and can be switched on when required.** With it off, every disk opens on any Windows PC with no special software (RFP 1.C.6). Turn it on per policy (Policies page, Encrypt) or for everything (setting `encryption_mode`), or use BitLocker, when a site needs encryption at rest (RFP 6.7.1). Transfers are always encrypted (TLS, SFTP, FTPS).

Keys page: create the key ring (passphrase, or k-of-n split shares). Policies with *Encrypt* store those files with AES-256-GCM. After a restart the key ring is locked; unlock it (encrypted files are unreadable while locked). Write the passphrase or shares down offline: nobody can recover them.

BitLocker: enable it on the volumes with Windows tools, then store recovery keys on the Keys page (stored encrypted). HexArch does not unlock BitLocker.

## 8. Seagate Exos 5U84 (JBOD, OEM-confirmed)

The supplied unit is a plain JBOD (OEM answers, December 2026): 12 Gb/s SAS I/O modules, each server connects with its own SAS HBA (for example Broadcom 9300-8e, IT mode), two servers can be attached at the same time, every drive is presented individually with no enclosure RAID, and there is no LUN mapping or unmapping. Drive health, serial, temperature, bay position and the locate/fault LEDs come from SES and host-side tools.

So HexArch uses the plain JBOD path, not an array adapter: `smartctl` reads each drive and `sg_ses` drives the enclosure (set `enclosures[0].sg_device`, for example `/dev/sg3` on Linux or the SES generic device from Device Manager on Windows). Disk ownership between the two servers is host-side: on Windows the standby keeps the shared disks offline, on Linux unmounted; HexArch onlines/mounts them only at takeover. The full wiring and setup: docs/windows/HA-WINDOWS.md (bare-metal Windows) or docs/PROXMOX-HA.md (VMs).

Only for a controller-based enclosure that hides drives behind volumes (not this JBOD) there is an SSH CLI adapter:

```json
"array": { "type": "exos", "host": "10.0.0.50", "user": "manage", "port": 22 }
```
with `HEXARCH_ARRAY_PASSWORD` exported. It reads drive health, serial and temperature and lights locate LEDs through the array CLI (`show disks`, `set led disk <slot> enable`); the command text can be changed with `show_disks_cmd`, `locate_on_cmd`, `locate_off_cmd`. **Untested on real firmware.**

## 9. Monitoring

`GET /api/v1/health` for load balancers and uptime checks. Alerts: SMTP, syslog, SNMP trap, webhook, SMS command; set them in Settings and press *Send test notification*.

## 10. Troubleshooting

| Symptom | Check |
|---|---|
| Web UI will not load | `systemctl status hexarch`, `journalctl -u hexarch -n 50`; port 8443 in the firewall |
| "writes frozen" banner | Another server took the disks (see HA page). Do not force it; decide which server owns the disks |
| Disk shows MISSING but is connected | Is it mounted where `disk_globs` looks? `hexarch status` |
| Upload refused (409) | Standby node, frozen, or no healthy set with free space; see Sets |
| Cannot read encrypted file | Key ring locked; unlock on the Keys page |
