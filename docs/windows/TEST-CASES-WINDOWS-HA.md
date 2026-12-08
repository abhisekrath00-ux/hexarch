# HexArch Windows Server two-node HA test cases

Purpose: prove the bare-metal two-server HA setup (docs/windows/HA-WINDOWS.md) on the real
machines. Run docs/windows/TEST-CASES.md (single node) on both servers FIRST; this document adds
the HA cases. Same rules as that document: in order, exact commands and full output, passwords as
`***`, PASS only when every "Pass when" line is true.

Status: every case here is manual and untested until you run it. The HexArch mechanics they
exercise passed the automated two-node suite on Linux (19 of 20, VIP skipped).

## Part W. Two-node HA on Windows Server

| ID | Steps | Pass when |
|---|---|---|
| W1 | On both servers: `Get-Disk` | Every JBOD drive listed on BOTH servers. On hx-b every shared disk shows `IsOffline = True`; on hx-a they are online and mounted on their folders |
| W2 | `powershell -File C:\ProgramData\HexArch\ha-disks.ps1 -Action list` on both | One line per shared disk; numbers and mount folders match ha-disks.csv |
| W3 | On hx-b: `Get-NetIPAddress -InterfaceAlias "Ethernet"` and on hx-a the same | hx-a holds the VIP, hx-b does not |
| W4 | `.\hexarch.exe config-check --config C:\ProgramData\HexArch\config.json` on both | No `[ERROR]`; `node_id` and `role` correct on each |
| W5 | `$env:HEXARCH_VERIFY_PASS='***'`, then `.\hexarch.exe verify-ha -a https://HXA:8443 -b https://HXB:8443 -vip https://VIP:8443 -user admin -switchover -out hexarch-ha-report.txt` | `SUMMARY ... fail=0`, no `SKIP` except none expected. H08/H09/H16 (VIP) PASS. During the run, `Get-Disk` on hx-b shows the disks online while hx-b is active, then offline again after the switch back |
| W6 | While hx-b is active (mid-W5 or after a manual release+takeover): on hx-a try `Set-Disk -Number N -IsOffline $false` for a shared disk, then open HexArch on hx-a | The disk onlines but hx-a does NOT write: its HA page shows takeover-required/standby and writes are refused (epoch fencing). Afterwards set the disk offline again on hx-a |
| W7 | Fence check: run the configured fence command by hand from hx-b while hx-a is up (IPMI `power status` variant, or the PDU's status command) | The command reaches the peer BMC/PDU and reports status without error |
| W8 | Unplanned failover: power hx-a OFF hard (power button / PDU). With `ha_auto_takeover=true` and a fence on hx-b | Within about `ha_peer_failures` x 5 s + disk online time, hx-b is active, holds the VIP, serves the files. Alerts show the fence ran |
| W9 | Power hx-a back on after W8 | hx-a boots with its shared disks still offline; HexArch on hx-a shows standby or takeover-required, does not take the VIP, writes refused |
| W10 | Planned failback: release on hx-b, takeover on hx-a (`hexarch.exe takeover` with HEXARCH_CONFIRM=RELEASED or the HA page) | hx-a active again, VIP back, files written during W8 present (manifest catch-up) |
| W11 | SES LEDs: Disks page, pick a bay, Locate | The physical bay's locate LED lights for the chosen time, then clears |
| W12 | SES fault LED: on hx-a, offline one member disk (`Set-Disk -IsOffline $true`) and wait for the health check, or `hexarch.exe check --config ...` after removing a disk | Alert raised, disk SUSPECT, and the bay's FAULT LED is on. Re-online the disk: set recovers, fault LED clears |
| W13 | `smartctl -a` on one shared disk on hx-a (device from the Disks page detail) | Health, serial and temperature read; the Disks page shows the same serial and temperature |
| W14 | `multivm\ha-check.ps1 https://HXA:8443 https://HXB:8443 https://VIP:8443` from your PC | Prints `OK`. Run it mid-switchover: exits 1 with a clear error |

## Result table

| Case | Result | Evidence (command + full output, or file name) |
|---|---|---|
| W1..W14 | | |

Send back: the filled table, `hexarch-ha-report.txt`, and the evidence block from
docs/windows/TEST-CASES.md.
