# Known gaps and unverified areas

This list is the honest state at v1.2.0. "Untested" means the code exists and its logic is covered where possible, but it has not run against the real thing.

## Never run on real hardware or real services
- Seagate Exos X 5U84 specifics: SES LEDs, slot mapping, Exos CLI, SMART through SAS. Simulated only.
- A real NTFS mount (ntfs3 or ntfs-3g) and a real Windows PC reading the disks. Name, path and case rules are unit tested; the mounts are not.
- Docker and Docker Compose: the single-command installer was run with a stub Docker and its `--check` mode ran for real. The images, PostgreSQL, OpenSearch, Prometheus and Grafana containers have never been started.
- OpenSearch: tested against a small fake server that speaks only the calls HexArch makes. Real relevance, mapping and memory behaviour are unverified.
- Applying a static IP on a real host (netplan, NetworkManager, systemd-networkd, ifupdown, Windows netsh). Rendering and the rollback logic are tested with a fake network layer.
- Real NTP clients against the built-in NTP server; chrony and Windows Time integration.
- systemd service, Windows service, apt/dnf installs.
- Mail (SMTP), SNMP traps and syslog delivery to real receivers.
- The 200 Mbps sustained ingest target on real disks (a benchmark command is planned; see TRACEABILITY.md).

## Design limits
- No automatic standby takeover. The move is manual by design. There is no catalog streaming to the standby: the standby rebuilds from manifests or restores a snapshot.
- Redfish or IPMI fencing is a command hook you supply.
- BitLocker: key escrow only.
- Proxies (thumbnails) are generated for images the Go standard library can decode (JPEG, PNG, GIF). Video and audio proxies need ffmpeg and are not built in this release.
- Content search extracts text from txt/csv/json/xml/html, docx/xlsx/pptx/odt/ods/odp and PDF (PDF needs `pdftotext`). Scanned images are not OCRed.
- OpenSearch is updated on ingest and edit. Deleting or restoring a file is corrected on the next reindex, but search results are always re-checked against the catalog so deleted files do not show.
- Single catalog database server. PostgreSQL replication is the operator's job.
- One writer node. Reads from the standby are not supported.

## Process gaps
- No load or soak test on 84 disks.
- No penetration test. See SECURITY.md for what was reviewed.
