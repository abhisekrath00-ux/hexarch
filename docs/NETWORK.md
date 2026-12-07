# Network design and configuration

RFP: network design and configuration documents, VLAN integration with the PXE network, 10 Gbps between storage and server. HexArch is air-gapped: no internet, no DHCP, a static address only.

## Layout (see diagrams fig01 and fig06)
Acquisition PCs, still photo PC and CCTV client PC reach the archive through the core switch in the PXE network. The archive server has two 10G links to the 10GbE switch. The JBOD is attached by SAS or eSATA to the server and carries no network address.

## Server addressing
- One static IPv4 address with prefix, optional gateway (leave empty for an isolated network), optional DNS, optional MTU (use 9000 only if every switch on the path supports it).
- VLAN: if the switch port is an access port, set nothing in HexArch. If it is a trunk, set the VLAN id on the Network and time page (or `hexarch netcfg -vlan 120 ...`). HexArch writes a VLAN sub-interface for netplan or NetworkManager. For other network managers, use an access port.
- Applying keeps the old settings unless confirmed within 90 seconds.
- Time: use the host clock, or NTP from a server on the LAN. HexArch can also serve NTP to the other machines.

## Ports
| Port | Use | Who needs it |
|---|---|---|
| 8443/tcp | Web UI and API (HTTPS) | Users, SDK |
| 2221 to 2224/tcp | The 4 ingest endpoints (SFTP, or FTPS control) | Acquisition PCs. Only enabled endpoints listen |
| FTPS passive range | Data channel, set per endpoint (`pasv_min`, `pasv_max`) | Only if FTPS is used |
| 123/udp | NTP server | Only if enabled |
| 5432/tcp | PostgreSQL | Only between HexArch and its database. Do not expose |
| 9200/tcp | OpenSearch | Same. Do not expose |

In the Docker setup the compose file maps 8443, 2222, 2121 and 123/udp, bound to the server address.

## Switch and firewall settings (NOT SOFTWARE, for the installer)
- 16-port 10GbE switch: VLAN for the archive, jumbo frames only if end to end, port mirroring for troubleshooting, LACP for the two 10G links if wanted.
- 24-port 1GbE switch: cameras and PCs in the imaging VLAN.
- Firewall: allow the ports above from the imaging VLAN to the archive VLAN. Block everything else and block all outbound traffic from the archive server.
- Test: `hexarch bench`, then copy a large file from an acquisition PC. 10 Gbps was never measured by this software on real hardware.
