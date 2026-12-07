# HexArch in containers

The stack is two containers: `hexarch` (this program) and `db` (PostgreSQL 16). Files are written to the archive disks, never into a container volume.

## Why PostgreSQL, and why not only SQLite

Several people upload, search and browse at the same time. PostgreSQL handles many concurrent writers and readers, keeps full-text search indexed, can run on its own server and has standard backup tools. SQLite is a single-writer file: perfect for a one-person lab, but the catalog becomes the bottleneck as users are added. HexArch still supports SQLite (`--db sqlite`) for tiny installs. Either way the disks hold every file and manifest, so the catalog can be rebuilt.

## Quick start (online)

```bash
cd container
./install-container.sh        # writes .env with a random DB password, builds, starts, waits for "healthy"
```
Open `https://<host>:8443`, create the administrator. Stop with `./install-container.sh --stop` (data is kept in the named volumes `pgdata`, `state`, `config`).

## Passing the disks in

1. **Mount the disks on the host**, one folder each, e.g. `/srv/hexarch/disks/bay01`, `bay02` ... (same as a non-container install). Give them to the user the container runs as (`HEXARCH_UID`/`HEXARCH_GID` in `.env`, default 10001), e.g. `chown 10001:10001 /srv/hexarch/disks/bay*` once, or set the variables to the owner of the folders.
2. Compose bind-mounts `${HEXARCH_DISKS:-/srv/hexarch/disks}` to `/srv/hexarch/disks` with `rslave` propagation, so a disk mounted on the host later appears inside without a restart.
3. HexArch only reads and writes files below those mount points. It never formats or mounts anything, so the container needs no privileges.
4. Optional, for SMART and bay LEDs: `docker compose -f docker-compose.yml -f docker-compose.hardware.yml up -d` after listing your `/dev/sg*` devices in that file (adds `SYS_RAWIO`, the `disk` group and the device nodes).

## Moving the JBOD to the other server (single mounter rule)

A disk must be mounted by **one** host at a time.
1. On server A: *High availability > Release disks* (or `docker compose exec hexarch hexarch release`), then `docker compose stop hexarch` and unmount the disks on the host.
2. Plug the JBOD into server B, mount the disks under `/srv/hexarch/disks`.
3. On B: start the stack, open *High availability* and *Take over* (or `docker compose exec hexarch hexarch takeover`). Type `SERVER-OFF` only if A is really powered off. B restores users and settings from the newest snapshot on the disks and rebuilds the file catalog from the manifests.

If A died, power it off first (the fence check), then take over on B. Never run both stacks against the same disks.

## Health and logs

The image has a `HEALTHCHECK` (`hexarch healthcheck`, asks `/api/v1/health` on loopback). `docker compose ps` shows `healthy`. Logs: `docker compose logs -f hexarch`. PostgreSQL has its own healthcheck and HexArch waits for it.

## Air-gapped site (offline bundle)

On a machine with internet and Docker:
```bash
cd container && ./make-offline-bundle.sh 1.2.0     # creates hexarch-offline-1.2.0.tar
```
Carry the tar to the offline server:
```bash
tar xf hexarch-offline-1.2.0.tar && cd hexarch-offline
sha256sum -c SHA256SUMS && ./install-container.sh   # loads both images from ./images, starts the stack
```
No registry or internet is needed on the offline server. Docker Engine 24+ with the Compose plugin must be installed there.

## Settings

| Variable (`.env`) | Meaning |
|---|---|
| `HEXARCH_DB_PASSWORD` | PostgreSQL password (generated). |
| `HEXARCH_NODE_ID`, `HEXARCH_PUBLIC_HOST` | Node name and the name in the TLS certificate. |
| `HEXARCH_DISKS` | Host folder holding the disk mount points. |
| `HEXARCH_HTTPS_PORT`, `HEXARCH_SFTP_PORT`, `HEXARCH_FTPS_PORT` | Published ports. Enable ingest endpoints in the UI to match 2222 / 2121. |
| `HEXARCH_UID`, `HEXARCH_GID` | User the container runs as. |
| `HEXARCH_PG_SHARED_BUFFERS` | PostgreSQL cache size (default 512MB; about 25% of RAM on a dedicated host). |

An external PostgreSQL: remove the `db` service and set `HEXARCH_DATABASE_URL` on `hexarch` yourself.

## Status of testing

The Compose file and scripts are syntax-checked, and HexArch is tested against PostgreSQL 16 outside Docker, including the `healthcheck` command. **Building and running the images with Docker was not possible in the build environment and is untested.** Run `./install-container.sh` on a Docker host and check `docker compose ps` shows both services healthy before relying on it.

## 1.2.0 additions
- **Single command:** `sudo ./hexarch-setup.sh` (`--check` to only report, `--yes` for no questions). It checks Docker, Compose, memory and `vm.max_map_count`, installs missing parts from `./docker-offline` or the package manager, asks for the static IP (`--interface --ip --gateway --dns`), loads images from `./images`, starts the stack. Options: `--monitoring`, `--ntp-server`, `--disks`, `--keep-ip`.
- **No DHCP:** the host address is static; the container network uses a fixed subnet (`HEXARCH_DOCKER_SUBNET`). Inside Docker the Network page produces a host script instead of changing the host.
- **Time:** host clock by default; the built-in NTP server is published on UDP 123 (`HEXARCH_NTP_PORT`).
- **Search:** the `opensearch` service (internal network only, 1 GB heap, `HEXARCH_SEARCH_HEAP`). Stop it any time; HexArch falls back to its built-in search. Needs about 2 GB RAM and `vm.max_map_count=262144`.
- **Monitoring:** add `-f docker-compose.monitoring.yml` for Prometheus and Grafana (provisioned dashboard). Set `HEXARCH_METRICS_TOKEN`.
- **Untested:** none of the container pieces above have run on a real Docker host.
