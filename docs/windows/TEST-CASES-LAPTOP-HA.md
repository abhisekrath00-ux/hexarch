# HexArch two-laptop HA test cases

Purpose: prove the two-laptop rig (docs/windows/LAPTOP-HA.md) end to end. Rules: run in order,
copy the exact command and full output into the evidence column, passwords as `***`, PASS only
when every "Pass when" line is true. FAIL is a valid, valuable result - never work around a
failure silently. LAPTOP1 = laptop 1's IP, LAPTOP2 = laptop 2's IP, VIP = the floating address.

Status: every case is manual and untested until you run it. The mechanics they exercise passed
the Linux two-machine simulation (C1-C15, v1.21.1) and the automated suites.

## Part L. Two-laptop HA

| ID | Steps | Pass when |
|---|---|---|
| L1 | Fresh installs: `windows-laptop-kit\install-laptop1.ps1` on laptop 1, `install-laptop2.ps1` on laptop 2 (exact commands from LAPTOP-HA.md). During laptop 1's install, choose the release-key passphrase | Both scripts finish without an error line. Laptop 1 prints the one-time secrets and `health: ok`. `C:\ProgramData\HexArch\release.key` and `release.pub` exist on laptop 1 |
| L2 | Release key + download check: `Get-Content C:\ProgramData\HexArch\release.pub` on laptop 1; then `.\hexsign.exe verify -pub C:\ProgramData\HexArch\release.pub SHA256SUMS` against the release's SHA256SUMS + SHA256SUMS.sig ONLY IF that release was signed with this key; otherwise note DEV-KEY and just record the fingerprint | The fingerprint prints and is recorded. Signature outcome recorded honestly (development key is expected until the production key signs a release) |
| L3 | Disk exclusivity: `powershell -File C:\ProgramData\HexArch\laptop-disks.ps1 -Action list` on BOTH laptops | Laptop 1: MAPPED. Laptop 2: not mapped. `Test-Path H:\` is True on laptop 1, False on laptop 2 |
| L4 | Replication: `"C:\Program Files\PostgreSQL\16\bin\psql.exe" -U postgres -c "SELECT client_addr, state, replay_lag FROM pg_stat_replication"` on laptop 1; `... -tAc "SELECT pg_is_in_recovery()"` on laptop 2 | Laptop 1 shows laptop 2 `streaming`, replay_lag under a second; laptop 2 prints `t` |
| L5 | Standby sign-in: open https://LAPTOP2:8443, sign in with the laptop 1 admin | Sign-in works, HA page shows standby; the Disks page shows no archive disks |
| L6 | Floating address: `Get-NetIPAddress -InterfaceAlias * -AddressFamily IPv4` on both; open https://VIP:8443 | Only laptop 1 holds the VIP; https://VIP:8443 serves laptop 1 |
| L7 | 50 MB write through the VIP: upload a 50 MB file in the dashboard at https://VIP:8443, note the time; then `Get-FileHash` the original | Upload succeeds; record seconds |
| L8 | Planned takeover: on laptop 2's HA page, Take over (or `hexarch.exe takeover` with the confirm it prints) | Laptop 2 becomes active; the VIP moves to laptop 2 (`Get-NetIPAddress`); H: maps on laptop 2 and unmaps on laptop 1. Record seconds from click to active |
| L9 | Read-after-takeover integrity: download the L7 file through https://VIP:8443 on the NEW active and `Get-FileHash` it | Hash equals the L7 hash, byte-identical |
| L10 | Rejoin of the old active: after L8, laptop 1 should come back as standby replica (pg_rewind if needed: the HA page tells you) | Laptop 1 shows standby, `pg_is_in_recovery()` = `t`, replication streaming again. Record how long the rejoin took |
| L11 | One-click failback: HA page on laptop 1, "Fail back here" (or `hexarch.exe failback`), confirm | Laptop 1 active again, VIP back on laptop 1, laptop 2 standby. Record seconds |
| L12 | Unplanned "server down": `Stop-Service HexArch` on the ACTIVE laptop (this kills the app, not Windows, so the share survives). Wait ~20 s | Laptop 2 raises a `ha.peer.down` alert (bell / Alerts page). NO automatic takeover happens (no fence device). Manual step: confirm the service is stopped, then Take over on laptop 2 -> it becomes active with the VIP and H:, and serves the L7 file |
| L13 | Alert content: open the alert from L12 on laptop 2 | It names laptop 1, says the peer is unreachable, and advises confirming it is off before takeover |
| L14 | Standalone mode: on a FRESH copy of laptop 2's install (or a third PC): `install.ps1 -Yes -Sqlite -AllowFolders -Disks 'C:\hx-test\bays\bay*'` with three empty folders, then the full single-node flow (admin, set, upload, read) | Everything works with no peer configured; HA page shows standalone/not paired |
| L15 | Standalone -> HA: take the L14 node, and add it to the pair by re-running `install-laptop2.ps1` on it (it basebackups and joins as standby). Then fail back so laptop 1 is active again | The node joins as standby, replication streaming, verify-ha passes below |

## Automatic verification + signed report

On laptop 1 (admin PowerShell, in the unpacked release folder):
```powershell
$env:HEXARCH_VERIFY_PASS='the admin password'
.\hexarch.exe verify-ha -a https://LAPTOP1:8443 -b https://LAPTOP2:8443 -vip https://VIP:8443 -user admin -switchover -out hexarch-laptop-ha-report.txt
```
Pass when: `SUMMARY ... fail=0`. The switchover half proves L8-L11 again automatically, in both
directions, with byte-identical file checks.

Then fill the result table, and sign the report with the on-device key (proves the key flow):
```powershell
Get-FileHash hexarch-laptop-ha-report.txt -Algorithm SHA256
.\hexsign.exe sign -key C:\ProgramData\HexArch\release.key hexarch-laptop-ha-report.txt   # asks the passphrase
```
Send back: the filled table, `hexarch-laptop-ha-report.txt`, `hexarch-laptop-ha-report.txt.sig`,
and the release.pub fingerprint from L2.

## Result table

| Case | Result | Evidence (command + full output, or file name) |
|---|---|---|
| L1..L15, verify-ha | | |
