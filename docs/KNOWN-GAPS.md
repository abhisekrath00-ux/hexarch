# Known gaps and unverified areas

This list is the honest state at v1.21.0. "Untested" means the code exists and its logic is covered where possible, but it has not run against the real thing.

## Never run on real hardware or real services
- Seagate Exos 5U84 on the real unit: SES locate and fault LEDs, slot mapping, SMART through the SAS HBA. Simulated only. (OEM confirmed it is a plain JBOD: per-drive exposure, no enclosure RAID, no LUN mapping; the Exos SSH CLI adapter exists only for controller-based arrays.)
- A real NTFS mount (ntfs3 or ntfs-3g) and a real Windows PC reading the disks. Name, path and case rules are unit tested; the mounts are not.
- Docker and Docker Compose: the single-command installer was run with a stub Docker and its `--check` mode ran for real. The images, PostgreSQL, OpenSearch, Prometheus and Grafana containers have never been started. The v1.21.0 HA install scripts (install-server1.sh / install-server2.sh / enable-ha-on-standalone.sh) are `bash -n`-checked only; the replication topology they build is covered by tests/ha/replication-local.sh outside Docker.
- OpenSearch: tested against a small fake server that speaks only the calls HexArch makes. Real relevance, mapping and memory behaviour are unverified.
- Applying a static IP on a real host (netplan, NetworkManager, systemd-networkd, ifupdown, Windows netsh). Rendering and the rollback logic are tested with a fake network layer.
- Real NTP clients against the built-in NTP server; chrony and Windows Time integration.
- systemd service, Windows service, apt/dnf installs.
- Mail (SMTP), SNMP traps and syslog delivery to real receivers.
- The 200 Mbps sustained ingest target on real disks. `hexarch bench -dir A,B,C` exists; it has not been run on the real array yet.

## Design limits
- Automatic standby takeover exists (ha_auto_takeover) but is off by default and only runs with a working fence command; without one the failover is manual by design. On the container HA path (docs/CONTAINER-HA.md) the catalog streams to the standby with PostgreSQL replication, tested with two real PostgreSQL 16 clusters on one machine; on the other HA paths the standby still restores the on-disk snapshot and replays manifests at takeover. None of it has run on two real servers yet.
- Fencing (Redfish, IPMI, or Proxmox `qm stop`) is a command hook you supply; no fence device has been tested.
- BitLocker: key escrow only.
- Image thumbnails cover JPEG, PNG and GIF. RAW, HEIC, TIFF, DICOM, CAD, 3D and GIS files are stored and classified but have no in-browser preview. Video and audio previews need ffmpeg and a browser that plays H.264/AAC. Text is searchable for plain text, code, CSV, Office, OpenDocument and PDF only (PDF needs pdftotext).
- Encrypted files get no preview and no text index (by design).
- Deletion approval cannot be skipped. With a single super admin, that person approves their own request (still three steps); with two or more, the requester cannot approve. Automatic purge of the recycle bin is off unless setting trash_auto_purge is true.
- Content search extracts text from txt/csv/json/xml/html, docx/xlsx/pptx/odt/ods/odp and PDF (PDF needs `pdftotext`). Scanned images are not OCRed.
- OpenSearch is updated on ingest and edit. Deleting or restoring a file is corrected on the next reindex, but search results are always re-checked against the catalog so deleted files do not show.
- Single catalog database server. On the container HA path, PostgreSQL streaming replication to the standby is built in (install scripts + promote/rewind runbook); on other deployments it remains the operator's job.
- One writer node. The standby's dashboard is read-only; client writes go to the active node only (the VIP enforces this).

## Process gaps
- No load or soak test on 84 disks.
- No penetration test. See SECURITY.md for what was reviewed.
- A file must fit on one set (no striping across sets). SFTP and FTPS uploads do not resume after a disconnect. A real 1 TB file on real disks is untested. See LARGE-FILES.md.
- Moving to the next set during a write needs a re-readable source (staged or spooled). A live FTPS or single-request stream that hits a full set stops and must be resent. A file larger than every set is refused; it is not split across sets.
