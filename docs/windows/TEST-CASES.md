# HexArch Windows test cases

Purpose: close the gaps that cannot be tested in the build sandbox: a real Windows host, real NTFS volumes, the installer and service, PostgreSQL on Windows, and the static IP code. Install first with INSTALL-WINDOWS.md.

Status of this document: every command was written without access to Windows. The checks written in Go (`selftest`, `verify-install`, `migrate-db`) were run on Linux, and `verify-install` passes there 18 of 18 against the lab server. The PowerShell steps have never been run. A failure may be a bug in HexArch or a bug in these instructions: report both the same way.

## Rules for whoever runs the tests (person or Codex)
1. Run the cases in order. Do not skip a case silently: mark it `SKIP` and say why.
2. For every case paste the **exact command** and its **complete output** into the result file. Do not summarise output and do not edit it. Never paste the PostgreSQL or administrator password: replace it with `***`.
3. Result is `PASS` only if every "Pass when" line is true. Otherwise `FAIL`. Use `BLOCKED` if an earlier step stopped you.
4. Do not fix a failure by changing HexArch settings or config unless the case says so. If you must, write what you changed.
5. At the end send back: the filled result table, the two report files (`selftest-report.txt`, `hexarch-verify-report.txt`), and the evidence block from the end of this file.

## Part A. Install

| ID | Steps | Pass when |
|---|---|---|
| A1 | `Get-ComputerInfo -Property OsName,OsVersion,OsArchitecture`; `Get-Volume | Where DriveType -eq Fixed` | Windows 10/11 or Server 2019+, 64-bit. Disks to be used show `FileSystem` = `NTFS` |
| A2 | In the unpacked folder: `.\hexarch.exe version` | Prints `HexArch` and the release version number |
| A3 | Download `SHA256SUMS` and `SHA256SUMS.sig` from the release page, run `.\hexsign.exe verify -pub keys\release.pub SHA256SUMS`. Then `Get-FileHash` the zip and compare with its line in `SHA256SUMS` | Prints `OK SHA256SUMS` and the zip hash equals the listed hash |
| A4 | PostgreSQL check from INSTALL-WINDOWS.md step 2 (`select version()`) | Prints a PostgreSQL 14 or newer version line |
| A5 | Run `install.ps1` as in step 4 | Ends with "HexArch is installed"; `Get-Service HexArch` shows `Running` |
| A6 | `hexarch.exe config-check --config C:\ProgramData\HexArch\config.json` | No `[ERROR]` line; the `database` line names PostgreSQL |
| A7 (negative) | Copy the config to `C:\Temp\nodb.json`, remove the `database_url` line, run `hexarch.exe config-check --config C:\Temp\nodb.json` | Exit code 2 and an `[ERROR]` line saying no catalog database is configured |
| A8 | Browser: https://localhost:8443 | Shows "first administrator" setup. Try signing in as `admin` / `admin`: not possible, no such form before setup |
| A9 | Create the administrator with the weak password `abc` | Refused (strength bar blocks it). A strong password is accepted |
| A10 | After creating the admin | The full-screen setup wizard opens |

## Part B. Automatic checks (send the report files back)

| ID | Command | Pass when |
|---|---|---|
| B1 | `hexarch.exe selftest | Tee-Object selftest-report.txt` | Last line reads `self-test: N passed, 0 failed` (every line `[ ok ]`). It runs in a temp folder and does not touch your archive |
| B2 | `$env:HEXARCH_VERIFY_PASS = Read-Host "admin password"` then `hexarch.exe verify-install -url https://localhost:8443 -user YOURADMIN -disk-dir C:\hx-test\bays\bay01 -expect-version VERSION -out hexarch-verify-report.txt` | `SUMMARY ... fail=0`. Skips allowed only: none expected on Windows. Lines S05 (PostgreSQL), S06, S07, S12, S13 (NTFS), D02 (NTFS), D04, D05, D06 must be `PASS` |
| B3 | `hexarch.exe bench -dir C:\hx-test\bays\bay01,C:\hx-test\bays\bay02,C:\hx-test\bays\bay03 -size 256 | Tee-Object bench-report.txt` | Finishes without error. The numbers are informational on virtual disks; on real disks the target is 200 Mbps (25 MB/s) per stream |

`verify-install` ends with `SUMMARY` and `REPORT-SHA256`. The hash is over every line above it, so the reviewer can tell the file was not edited.

## Part C. Disks, sets and plugging disks into another PC

| ID | Steps | Pass when |
|---|---|---|
| C1 | In the wizard (or Storage sets) scan and add the three disks, create a 1:2 set | 3 disks `ONLINE`, one set listed, state healthy |
| C2 | Upload three files through the web page (one over 100 MB, one with a name like `Report: final?.txt`, one in a Unicode name). Download each and run `Get-FileHash` on the original and the download | The hashes are identical for all three |
| C3 | Look at the file in the web page | It shows 3 copies |
| C4 (standalone read) | `Stop-Service HexArch`. Open `C:\hx-test\bays\bay01` in Explorer, open `_ARCHIVE\README_RECOVERY.txt`, find your file under `Data\`, hash it | The file opens in Explorer with no HexArch software, and its hash equals the original |
| C5 (one disk lost) | With the service stopped run `Dismount-VHD C:\hx-test\disk3.vhdx` (or unplug a real disk), then `Start-Service HexArch`. In the web page download a file | Alert about the missing disk, set `DEGRADED`, download still works with the same hash |
| C6 (disk returns) | `Mount-VHD C:\hx-test\disk3.vhdx` and re-add its access path as in INSTALL-WINDOWS.md step 3 (`Add-PartitionAccessPath`) | The disk comes back, the set returns to healthy (a resync job may run first) |
| C7 (move the disks to another server) | `hexarch.exe release --config C:\ProgramData\HexArch\config.json`, `Stop-Service HexArch`, dismount the disks. On a second installed HexArch (or after wiping the catalog with `Remove-Item C:\ProgramData\HexArch\data\catalog.db` if you use the SQLite option) mount them and run `hexarch.exe takeover --config ...` | Files and sets are back, `hexarch.exe verify-audit` reports an intact chain on the second machine. If you cannot do this on Windows, mark `SKIP` with the reason |

## Part D. Static IP (only on a test PC or VM with console access)

| ID | Steps | Pass when |
|---|---|---|
| D1 (dry run, safe) | `Get-NetAdapter` for the interface name, then `hexarch.exe netcfg -interface "Ethernet" -address 192.168.50.20/24 -gateway 192.168.50.1 -dns 192.168.50.1` | Prints `network manager:` and what it would write or run for this OS (expected: netsh commands; if it prints something else, report it). Nothing changes: `Get-NetIPAddress` is the same as before |
| D2 (apply with rollback, DANGEROUS) | Only on a machine where losing the network is fine and you have console access. Use an address valid in your network: `hexarch.exe netcfg -interface "Ethernet" -address <ip>/<prefix> -gateway <gw> -apply -confirm-seconds 90`. Do not confirm. Wait 90 seconds | The old address comes back by itself after the timeout (`Get-NetIPAddress`). If it does not, restore with `netsh interface ip set address "Ethernet" dhcp` |
| D3 (apply and keep) | Repeat D2 and confirm within 90 seconds as the command asks | The new address stays after `Restart-Computer`; the wizard shows "Fixed IP address: Done, Saved" |

## Part E. Restart and service behaviour

| ID | Steps | Pass when |
|---|---|---|
| E1 | `Restart-Computer`. After login (VHDX test disks: mount them again first) `Get-Service HexArch` | `Running` without anyone starting it |
| E2 | Re-run B2 | `fail=0` and the audit chain line (S11) shows more records than before |
| E3 | `Stop-Process -Name hexarch -Force`, wait 10 seconds, `Get-Service HexArch` | The service is `Running` again (restart on failure) |
| E4 | Sign in, upload one file, `Stop-Service HexArch`, `Start-Service HexArch`, download it | Same hash |

## Part F. PostgreSQL migration

| ID | Steps | Pass when |
|---|---|---|
| F1 | `& $psql -U postgres -h 127.0.0.1 -c "CREATE DATABASE hexmig OWNER hexarch"`. In a second PowerShell window run a throw-away SQLite lab: `& 'C:\Program Files\HexArch\hexarch.exe' lab -dir C:\hxlab -listen 127.0.0.1:18080`. Wait 10 seconds, then stop it with Ctrl+C in that window (do not use Stop-Process: it would also stop the service) | `C:\hxlab\data\catalog.db` exists |
| F2 | `hexarch.exe migrate-db -from C:\hxlab\data\catalog.db -to 'postgres://hexarch:***@127.0.0.1:5432/hexmig'` | Ends with `[ ok ] migrated 29 tables, row counts match` |
| F3 | Run the same command again | Refuses: "target already has ... user(s)" |

## Part G. Interface (browser)

| ID | Steps | Pass when |
|---|---|---|
| G1 | Open every menu page in Edge and in Chrome | No page shows an error; the Getting started page shows "Catalog database: Done, PostgreSQL" |
| G2 | Switch Theme to light and back; resize the browser to phone width (about 400 px) | Text readable, no sideways scrolling, menu scrolls sideways |
| G3 | Upload a PDF and a JPEG, open the preview | Preview shows |

## Evidence block (paste at the end of the result file)
```powershell
Get-ComputerInfo -Property OsName,OsVersion,OsBuildNumber,OsArchitecture,CsTotalPhysicalMemory
Get-Volume | Where-Object DriveType -eq Fixed | Format-Table DriveLetter,FileSystemLabel,FileSystem,Size,SizeRemaining
Get-Service HexArch | Format-List Name,Status,StartType
& 'C:\Program Files\HexArch\hexarch.exe' version
(Get-FileHash 'C:\Program Files\HexArch\hexarch.exe').Hash
Get-Content C:\ProgramData\HexArch\config.json | ForEach-Object { $_ -replace '(postgres://[^:]+:)[^@]+@','$1***@' }
```

## Result table to fill in
| ID | Result (PASS / FAIL / SKIP / BLOCKED) | Notes and where the evidence is |
|---|---|---|
| A1 | | |
(one row per case above)

## What the reviewer checks
- `hexarch-verify-report.txt`: SUMMARY line, `REPORT-SHA256` equals the hash of the lines above it (any text editor change breaks it), S05 says `postgresql`, S13 and D02 say NTFS.
- `selftest-report.txt`: no `[FAIL]`.
- Each FAIL has the command and the full output.
- Cases that were SKIPPED or BLOCKED are listed with a reason. They stay "untested" in docs/MATURITY.md.
