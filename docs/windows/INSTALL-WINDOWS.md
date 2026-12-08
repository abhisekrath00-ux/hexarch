# Install HexArch on Windows (test install)

Status: written and reviewed, **never run on a real Windows machine yet**. The first run is the test. If a step fails, copy the exact command and its output into the report (see TEST-CASES.md). Do not work around a failure silently.

Needs: Windows 10/11 or Windows Server 2019 or later (64-bit), an elevated PowerShell (Run as administrator), 8 GB RAM, about 2 GB free for the program and the catalog, and at least one NTFS volume to act as an archive disk. Three volumes are needed for the full set tests. No internet is needed after PostgreSQL and the HexArch zip are downloaded.

## 1. Unpack and check the download
```powershell
cd $env:USERPROFILE\Downloads
Expand-Archive hexarch-VERSION-windows-amd64.zip -DestinationPath C:\hexarch-install
cd C:\hexarch-install\hexarch-VERSION-windows-amd64
.\hexarch.exe version
Get-FileHash .\hexarch.exe -Algorithm SHA256
```
Compare the version with the release page. To check the release signature, download `SHA256SUMS` and `SHA256SUMS.sig` from the same release into this folder, then:
```powershell
.\hexsign.exe verify -pub keys\release.pub SHA256SUMS
```
Expected: `OK SHA256SUMS`. The file lines inside SHA256SUMS then match `Get-FileHash` of the zip.

## 2. PostgreSQL (the standard catalog)
Install PostgreSQL 16 or newer (free). Either download the installer from https://www.postgresql.org/download/windows/ and keep the defaults (remember the `postgres` password you choose), or:
```powershell
winget install -e --id PostgreSQL.PostgreSQL.16
```
Create the HexArch database and user. Pick a long random password for `hexarch` and keep it for step 4:
```powershell
$psql = "C:\Program Files\PostgreSQL\16\bin\psql.exe"      # adjust the version folder
& $psql -U postgres -h 127.0.0.1 -c "CREATE ROLE hexarch LOGIN PASSWORD 'CHOOSE-A-LONG-RANDOM-PASSWORD'"
& $psql -U postgres -h 127.0.0.1 -c "CREATE DATABASE hexarch OWNER hexarch"
```
Check it: `& $psql "postgresql://hexarch:CHOOSE-A-LONG-RANDOM-PASSWORD@127.0.0.1:5432/hexarch" -c "select version()"`

## 3. Archive disks
Each archive disk must be its own NTFS volume, mounted as a drive letter root (`E:\`) or as an empty NTFS folder. HexArch refuses a plain sub-folder as a disk unless you pass `-AllowFolders` (test only).

Real disks: see WINDOWS-NTFS.md (format NTFS, 64K clusters for big disks).

No spare disks? Make three virtual disks (VHDX) as test disks. In the elevated PowerShell:
```powershell
New-Item -ItemType Directory C:\hx-test\bays -Force | Out-Null
foreach ($i in 1..3) {
  $f = "C:\hx-test\disk$i.vhdx"
  New-VHD -Path $f -SizeBytes 4GB -Dynamic | Out-Null     # needs the Hyper-V PowerShell module; if missing use Disk Management > Action > Create VHD
  $d = Mount-VHD -Path $f -Passthru | Initialize-Disk -PartitionStyle GPT -PassThru
  $p = New-Partition -DiskNumber $d.Number -UseMaximumSize
  Format-Volume -Partition $p -FileSystem NTFS -NewFileSystemLabel "HEXARCH-BAY0$i" -Confirm:$false | Out-Null
  $m = "C:\hx-test\bays\bay0$i"; New-Item -ItemType Directory $m -Force | Out-Null
  Add-PartitionAccessPath -DiskNumber $d.Number -PartitionNumber $p.PartitionNumber -AccessPath $m
}
Get-Volume | Where-Object FileSystemLabel -like 'HEXARCH-BAY*'
```
Expected: three volumes, `FileSystem` is `NTFS`. Virtual disks do not survive a reboot unless you mount them again (`Mount-VHD -Path C:\hx-test\disk1.vhdx` and so on). Keep that in mind for the reboot test.

## 4. Install HexArch
```powershell
cd C:\hexarch-install\hexarch-VERSION-windows-amd64
.\install.ps1 -HostName $env:COMPUTERNAME -Disks 'C:\hx-test\bays\bay*' `
  -DatabaseUrl 'postgres://hexarch:CHOOSE-A-LONG-RANDOM-PASSWORD@127.0.0.1:5432/hexarch'
```
Use single backslashes in `-Disks`. With real disks give their pattern, for example `-Disks 'E:\,F:\,G:\'`. Plain folders as disks (test only): add `-AllowFolders`.
Without `-DatabaseUrl` the installer stops and asks you to choose PostgreSQL or `-Sqlite`.

The installer copies the program to `C:\Program Files\HexArch`, writes `C:\ProgramData\HexArch\config.json`, registers the service `HexArch` (automatic start, restart on failure), opens firewall port 8443 and starts it.
```powershell
Get-Service HexArch
& 'C:\Program Files\HexArch\hexarch.exe' config-check --config C:\ProgramData\HexArch\config.json
```
Expected: `Running`, and `config-check` lists `[ ok ]` lines with no `[ERROR]`.

## 5. First sign-in
Open https://localhost:8443 (accept the self-signed certificate warning, or copy `C:\ProgramData\HexArch\data\tls\ca.crt` to the PC and trust it). The page asks for the first administrator. There is no default account or password. Create it with a strong password. The setup wizard opens: skip the fixed IP step on a test PC, check time, database, add the three disks, create a first set, skip encryption.

## 6. Run the checks
Follow TEST-CASES.md. The automatic part is two commands (selftest, verify-install) and writes report files that you send back.

## Uninstall (leaves the archive disks untouched)
```powershell
Stop-Service HexArch; sc.exe delete HexArch
Remove-Item 'C:\Program Files\HexArch' -Recurse
# catalog and config stay in C:\ProgramData\HexArch until you delete the folder
```
