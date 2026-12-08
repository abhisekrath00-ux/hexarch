# HexArch HA on two bare-metal Windows Servers with the Exos 5U84 JBOD

This is the primary HA path: two physical Windows Server machines, each with its own SAS HBA,
both cabled to the same Seagate Exos 5U84 JBOD. (The Proxmox/VM alternative is in
docs/PROXMOX-HA.md.)

Test status: the HexArch failover mechanics (release, mount hook, takeover, manifest catch-up,
epoch fencing, standby write refusal) ran green in the automated two-node suite on Linux
(19 of 20 checks, VIP skipped). The Windows-specific parts in this guide were written without a
Windows machine and are UNTESTED until docs/windows/TEST-CASES-WINDOWS-HA.md has been run:
the PowerShell disk hook, the VIP on Windows, the install script. The OEM answers below come from
Seagate/the vendor, December 2026.

## 1. What the OEM confirmed about the Exos 5U84 (and what it means for HexArch)

| # | OEM answer | What HexArch does with it |
|---|---|---|
| 1 | It is a JBOD: 12 Gb/s SAS I/O modules, servers need their own SAS HBA | Each server gets an external SAS HBA (Broadcom/LSI 9300-8e/16e or 9400-8e/16e, IT mode). No RAID card |
| 2 | Two servers can be connected at the same time. Each IOM has 3 x4 mini-SAS HD ports (6 total), usable for expansion too | Both servers see all 84 drives at all times. This is exactly the layout HexArch HA is built for |
| 3 | Each drive is presented individually; no enclosure RAID; limits are the host OS's | HexArch's JBOD model: one NTFS volume per drive, managed by Windows, mirrored by HexArch sets |
| 4 | No SAN-style LUN mapping/unmapping; failover is host-side | Ownership is enforced by HexArch: the standby keeps the shared disks OFFLINE in Windows (Set-Disk -IsOffline), which blocks all I/O, stronger than an unmount. Takeover brings them online; release takes them offline |
| 5 | Per-drive health, serial, temperature, bay, errors via SES, host-side utilities and enclosure management | HexArch reads every drive with smartmontools (`smartctl`, Windows build exists) and the enclosure via SES (`sg_ses`, sg3_utils Windows build) |
| 6 | Locate and fault LEDs via SES | The Disks page Locate button lights the bay LED (`sg_ses --set=locate`), and since v1.20.0 HexArch lights the bay's FAULT LED automatically when a disk turns SUSPECT and clears it on recovery |

## 2. Physical connection plan

```
        Exos 5U84 JBOD (2 IOMs, 3 mini-SAS HD x4 ports each)
          IOM A port 1 ===== SFF-8644 cable ===== HBA in server A (hx-a, active)
          IOM B port 1 ===== SFF-8644 cable ===== HBA in server B (hx-b, standby)
```

- HBA: external (SFF-8644) 12 Gb/s SAS HBA in IT mode, for example Broadcom 9300-8e (8 external
  lanes = 2 ports) or 9400-8e. One per server. Install the Broadcom/LSI Windows driver; no RAID
  software, no volume creation.
- Cabling: server A to IOM A, server B to IOM B, so either IOM or either server can fail without
  losing the path. The remaining ports stay free for expansion shelves later.
- Multipath: not needed for the archive (each server has one path). If you cable both ports of an
  HBA to both IOMs, Windows will show every disk twice unless MPIO is set up; keep to one cable
  per server unless you deliberately configure MPIO.
- Power: both IOMs/PSUs on separate PDUs.

After cabling and boot, `Get-Disk` on EACH server lists all 84 drives. That is expected: both
servers see everything, and HexArch's ownership rules (section 3) keep them safe.

## 3. How disk ownership works without LUN mapping

Windows has the concept HexArch needs built in: an OFFLINE disk accepts no I/O at all.

- **Standby node**: every shared disk is offline (`Set-Disk -IsOffline $true`). The OS cannot
  mount, read or write it. The standby's HexArch sees no disks and stays in standby mode.
- **Takeover** (standby becomes active): HexArch runs `ha_mount_command` =
  `ha-disks.ps1 mount`, which onlines each disk in `C:\ProgramData\HexArch\ha-disks.csv` and
  mounts its NTFS volume on the configured mount folder, and only then scans them.
- **Release** (planned switchover): HexArch drains writes, snapshots the catalog to the disks,
  marks them unowned, runs `ha_umount_command` = `ha-disks.ps1 umount` (remove mount folder,
  set offline), and drops to standby.
- **Epoch fencing** is the safety net: every disk carries the owning node's epoch. A stale node
  that somehow sees the disks (someone onlined them by hand) freezes itself instead of writing.

## 4. The service address (VIP) on Windows

Clients use one address, held by whichever node is active. Set `ha_vip_cidr` (e.g.
192.168.10.50/24) and `ha_vip_iface` to the adapter alias from `Get-NetAdapter` (e.g.
"Ethernet"). Since v1.20.0 the built-in VIP manager works on Windows: the active node adds the
address (`New-NetIPAddress`), a standby or draining node removes it; Windows announces the move
itself. The HexArch service must run as an administrator/SYSTEM (the installer does this).
keepalived is Linux-only; do not use it here.

## 5. Fencing on bare metal

With no hypervisor, `qm stop` is not available. The fence must really stop the other server's
writers. Options, best first:

1. **BMC/IPMI** (recommended): `ipmitool -I lanplus -H <peer-bmc-ip> -U <user> -P <pass> power off`
   as the standby's `ha_fence_command`. ipmitool has Windows builds. Test it once by hand.
2. **Switched PDU**: power off the peer's outlet with the PDU's CLI/API.
3. **Manual**: no fence command. Automatic failover stays off; you power the dead server off,
   confirm it, and take over with the SERVER-OFF confirmation (HA page or `hexarch takeover`).

A remote `shutdown` command over SMB/WinRM is NOT a fence: if the peer is hung it never runs, and
if it is split-brained it may not stop the disks.

## 6. Install order (step by step)

1. Rack and cable per section 2. Update HBA firmware/drivers. `Get-Disk` on both servers shows
   all drives.
2. On BOTH servers: install PostgreSQL (INSTALL-WINDOWS.md step 2), create the `hexarch` database
   and user. Each node keeps its OWN catalog; there is no replication by design (takeover restores
   the on-disk snapshot and replays the write manifests; file bytes live only on the disks).
3. On BOTH servers: install smartmontools and sg3_utils for Windows (`smartctl --version`,
   `sg_ses --version` work). Note the enclosure's generic device for sg_ses (Device Manager /
   `sg_scan`) for the config `enclosures[0].sg_device`.
4. On the server that will be ACTIVE first (hx-a), elevated PowerShell in the unpacked release folder:
   ```
   $env:HEXARCH_ADMIN_PASS='<strong password>'
   .\multivm\install-ha-node.ps1 -Role active -NodeId hx-a -DatabaseUrl "postgres://hexarch:***@localhost/hexarch" -VipCidr 192.168.10.50/24 -VipIface "Ethernet" -Peer https://192.168.10.12:8443
   ```
5. On the STANDBY (hx-b): same line with `-Role standby -NodeId hx-b`, the peer pointing at hx-a,
   and `-Fence` from section 5.
6. On BOTH: edit `C:\ProgramData\HexArch\ha-disks.csv` (disk numbers from `Get-Disk`, one mount
   folder per disk as in INSTALL-WINDOWS.md), then check with
   `powershell -File C:\ProgramData\HexArch\ha-disks.ps1 -Action list`.
7. On hx-a only: open the web page, let the wizard scan and init the disks, create the sets,
   upload a test file. The VIP appears on hx-a (`Get-NetIPAddress`). From now on, use the VIP.
8. Prove it (from hx-b or a third machine):
   ```
   $env:HEXARCH_VERIFY_PASS='<the admin password>'
   .\hexarch.exe verify-ha -a https://192.168.10.11:8443 -b https://192.168.10.12:8443 -vip https://192.168.10.50:8443 -user admin -switchover
   ```
   This runs the full planned switchover to hx-b and back, with real files hash-checked both ways,
   and writes `hexarch-ha-report.txt` (SUMMARY + REPORT-SHA256). Then do one unplanned test
   (power off hx-a; hx-b fences and takes over). See docs/windows/TEST-CASES-WINDOWS-HA.md for the
   full list with pass criteria.

## 7. Day-2 rules (same as every HexArch HA install)

- Never online the shared disks by hand on the standby. Use a proper takeover.
- After an unplanned failover, do not power the old server back on until you have confirmed the
  disks on it are still offline and its HexArch comes up as standby/takeover-required (the epoch
  on the disks forces this).
- Settings changed on the active node after the standby was installed must be set on the standby
  too (`hexarch setting set`), or a takeover restores the older snapshot values.
- Keep both servers on the same HexArch version. Upgrade the standby first, switch over, upgrade
  the other.
- `catalog_backup_hours` (default 6) bounds how fresh the on-disk catalog snapshot is; lower it to
  1-2 on busy systems.
- `multivm\ha-check.ps1 https://hx-a:8443 https://hx-b:8443 https://VIP:8443` is a
  Task-Scheduler-friendly health check (exit 1 unless exactly one node is active and the VIP
  answers).
