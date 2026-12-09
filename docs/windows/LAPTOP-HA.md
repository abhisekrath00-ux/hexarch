# HexArch on two Windows laptops (test rig)

Purpose: prove the two-server HA setup end to end on two ordinary Windows 10/11 laptops on the
same LAN, before the real servers and the Exos 5U84 exist. Everything real that laptops can do,
they do: real install scripts, real PostgreSQL streaming replication, a real floating address on
the LAN, real failover and one-click failback, the on-device release key.

Status: these scripts and cases are written and reviewed but UNTESTED until
docs/windows/TEST-CASES-LAPTOP-HA.md has been run on the two laptops and the report sent back.

## What stands in for what

| Real setup | Laptop rig |
|---|---|
| Two bare-metal servers, Debian 12 | Two Windows 10/11 laptops on the same LAN |
| HexArch in Docker | HexArch native (hexarch.exe service) |
| Exos 5U84 JBOD cabled to both servers | An SMB share on laptop 1 (`\\HX-A\hxjbod`) with three bay folders, mapped to `H:` ONLY by the active laptop (laptop-disks.ps1). The standby never maps it |
| VIP on the server NIC | A free LAN address added to the active laptop's adapter (the Windows VIP path, New-NetIPAddress) |
| PostgreSQL 16 in containers, streaming replication | PostgreSQL 16 installed on both laptops (winget), streaming replication laptop 1 -> laptop 2 |
| IPMI/PDU fence | NONE. Laptops have no BMC. Automatic failover stays OFF; failover is a confirmed manual step |

## Honest limits (what this rig cannot prove)

- Powering off laptop 1 also powers off the share (the "JBOD" dies with it). The unplanned-failover
  case therefore stops the HexArch SERVICE on laptop 1 instead of powering it off. Disk survival
  across a dead server is only provable on the real JBOD.
- No fence device: automatic failover cannot be tested on laptops. It stays off.
- NTFS folders as "disks" (`allow_non_mountpoint`), not real NTFS volumes. The real NTFS checks
  (WINDOWS-NTFS.md) still need real disks.
- smartmontools/SES LEDs are not part of this rig (no enclosure).

## Setup (about 15 minutes per laptop)

1. Both laptops: install PostgreSQL 16 (`winget install -e --id PostgreSQL.PostgreSQL.16`), keep
   the postgres password you choose. Unpack the same HexArch release zip on both.
2. Pick: laptop IPs (ipconfig), a free LAN IP for the floating address (e.g. 192.168.1.50).
3. Laptop 1 (elevated PowerShell, in the unpacked release folder):
   ```powershell
   $env:PGSUPER_PASS='the postgres password'
   .\windows-laptop-kit\install-laptop1.ps1 -Laptop2IP 192.168.1.22 -VipCidr 192.168.1.50/24
   ```
   It shares C:\hx-jbod, prepares replication, installs HexArch active, maps H:, generates the
   release signing key ON THIS LAPTOP (asks only for the passphrase) and prints the replication
   password, database password and peer token once. Save them.
4. Laptop 2 (elevated PowerShell):
   ```powershell
   $env:PGSUPER_PASS='the postgres password on laptop 2'
   .\windows-laptop-kit\install-laptop2.ps1 -Laptop1IP 192.168.1.21 -VipCidr 192.168.1.50/24 `
     -ReplPass '...' -PeerToken '...' -ShareUser 'HX-A\the-user-on-laptop-1' -SharePass '...'
   ```
   It pg_basebackup's laptop 1's catalog, installs HexArch as standby (never maps H:).
5. Open https://<laptop1-ip>:8443, create the admin (first run), then High availability ->
   Add second node -> enter laptop 2's IP. All checks should go green.
6. From then on use the floating address: https://192.168.1.50:8443 - it follows the active laptop.

Then run docs/windows/TEST-CASES-LAPTOP-HA.md in order and send back the signed report.

## Notes

- The release key generated in step 3 is the production-style key: it lives only on laptop 1
  (C:\ProgramData\HexArch\release.key, encrypted with your passphrase). The test report is signed
  with it, which also proves the key flow end to end.
- Firewall: the scripts open 8443 (app) and 445 (share) on laptop 1. Laptop 2 needs 8443 open
  (install.ps1 does it).
- If the laptops sleep, the peer check fires: lid open, plugged in, sleep off for the test window
  (`powercfg /change standby-timeout-ac 0`).
