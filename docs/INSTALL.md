# HexArch installation and setup guide

RFP 6.8.5: hardware requirements, step-by-step setup, troubleshooting. Read WINDOWS-NTFS.md for disk format and NETWORK.md for the network.

## 1. Hardware requirements

| Part | Minimum | Recommended for the PXE system |
|---|---|---|
| Server | 4 CPU cores, 8 GB RAM, 1 SSD of 100 GB | The RFP server: 2 x 16 core, 128 GB RAM, 1 TB SSD for catalog, staging, previews and logs |
| Memory for search | 4 GB total keeps OpenSearch on. Under 4 GB the built-in search is used | 16 GB or more |
| Archive disks | 2 disks for a mirror, 3 for 1:2 (3 copies), plus 1 hot spare | 30 x 18 TB or larger in the 84-bay Seagate Exos X 5U84 |
| Disk format | NTFS, one volume per disk | NTFS with 64K clusters for 24 TB disks (WINDOWS-NTFS.md) |
| Network | 1 GbE | 10 GbE to the archive server, static IP, no DHCP |
| Staging space | Free space equal to your biggest upload on one archive disk | See LARGE-FILES.md |
| OS | Linux (Debian 12, Ubuntu 22.04 or later, RHEL family) or Windows Server | Linux is the tested platform. Windows is built but never run on real Windows |

## 2. Step by step (Linux, Docker, recommended)

1. Mount each archive disk on its own folder, for example `/srv/hexarch/disks/bay01`, `bay02` and so on.
2. Copy the offline bundle to the server (USB or the intranet). No internet is needed.
3. Run `sudo ./hexarch-setup.sh --check` and fix anything it reports.
4. Run `sudo ./hexarch-setup.sh`. It installs Docker and Compose from the bundle if missing, asks for the static IP, and starts HexArch, PostgreSQL and OpenSearch.
5. Open `https://<server-ip>:8443`. Create the administrator. Keep the password safe.
6. Network and time page: set the static address (and VLAN id if the switch port is a trunk). Apply, then confirm within 90 seconds.
7. Storage sets page: initialise the disks (HexArch refuses non-NTFS), put them in bays, then create sets (mirror or 1:2).
8. Users page: create the standard users and roles. Ingest page: enable the 4 SFTP or FTPS endpoints you need.
9. Settings: check `over_temp_shutdown` (on by default) and `shutdown_command`.
10. Run the checks in ATP.md. Run `hexarch bench -dir <disk folders>` to measure the 200 Mbps target.
11. Bring the old data in with `hexarch import -src <folder>` (ADMIN-MANUAL section 8).

Linux without Docker: `sudo ./install.sh` (OPERATIONS.md section 1). Windows: run `install.ps1` as administrator (not tested on real Windows).

## 3. Update and uninstall
Stop the service, replace the binary or run the new bundle, start it. The catalog is migrated on start and the disks are untouched. Uninstall never touches the archive disks.

## 4. Troubleshooting
The short list. TROUBLESHOOTING.md has the long one.

| Symptom | Check |
|---|---|
| Setup says Docker is missing | The bundle needs the `docker` folder from `make-offline-bundle.sh`. Run `--check` |
| Web page does not open | `hexarch healthcheck`, then firewall for port 8443, then the static address |
| A disk is refused | It is not NTFS, or it is mounted by another host. Run `hexarch status` |
| Search is basic only | Under 4 GB RAM, OpenSearch is off on purpose. Search still works |
| An upload says not enough space | LARGE-FILES.md. A file must fit on one set |
| Locked out after a wrong network change | Wait 90 seconds. The old settings come back |
| Support needs details | `hexarch diagnose` writes a support bundle |
