# install-laptop1.ps1 - HexArch laptop test rig, LAPTOP 1 (active). docs/windows/LAPTOP-HA.md.
# Run in an elevated PowerShell from the unpacked release folder:
#   $env:PGSUPER_PASS='postgres password chosen during the PostgreSQL install'
#   .\windows-laptop-kit\install-laptop1.ps1 -Laptop2IP 192.168.1.22 -VipCidr 192.168.1.50/24
# Needs: PostgreSQL 16+ installed (winget install -e --id PostgreSQL.PostgreSQL.16), a free LAN
# IP for the floating address. This laptop hosts the shared "JBOD" (an SMB share of test folders).
# The release signing key is generated on THIS laptop during the base install (passphrase prompt).
# UNTESTED: written without a Windows machine; docs/windows/TEST-CASES-LAPTOP-HA.md covers it.
param([Parameter(Mandatory=$true)][string]$Laptop2IP,
      [Parameter(Mandatory=$true)][string]$VipCidr,
      [string]$VipIface = "", [string]$NodeId = "hx-a",
      [string]$PgBin = "C:\Program Files\PostgreSQL\16\bin",
      [string]$Drive = "H:", [string]$ShareUser = "", [string]$SharePass = "")
$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$root = Split-Path -Parent $here
$exe  = Join-Path $root 'hexarch.exe'
if (-not (Test-Path $exe)) { throw "hexarch.exe not found; run from the unpacked release folder" }
if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw "Run PowerShell as Administrator." }
$psql = Join-Path $PgBin 'psql.exe'
if (-not (Test-Path $psql)) { throw "psql not found at $psql - install PostgreSQL 16: winget install -e --id PostgreSQL.PostgreSQL.16" }
$pgSvc = (Get-Service postgresql* | Select-Object -First 1).Name
if (-not $pgSvc) { throw "no postgresql* service found" }
if (-not $env:PGSUPER_PASS) { throw 'set $env:PGSUPER_PASS to the postgres superuser password first' }
if (-not $VipIface) { $VipIface = (Get-NetAdapter | Where-Object Status -eq 'Up' | Select-Object -First 1).Name }
$myIP = (Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.PrefixOrigin -ne 'WellKnown' -and $_.IPAddress -notlike '169.254*' -and $_.IPAddress -ne '127.0.0.1' } | Select-Object -First 1).IPAddress
if (-not $ShareUser) { $ShareUser = "$env:COMPUTERNAME\$env:USERNAME" }
$conf = 'C:\ProgramData\HexArch\config.json'
$lib  = 'C:\ProgramData\HexArch'

# --- one path for every JSON write -------------------------------------------------
# A byte-order mark (PowerShell 5.1's "Set-Content -Encoding UTF8" adds one), a single value
# where the program needs an array, an object cut off by ConvertTo-Json's default depth of 2,
# and a write nobody read back: each of those stopped an install before. Every JSON write
# below goes through Write-HexArchJson, and every config write is read back by the program
# itself before anything is reported as done.
function Write-HexArchJson([string]$Path, $Object) {
  $json = $Object | ConvertTo-Json -Depth 10
  $tmp = "$Path.new"
  [IO.File]::WriteAllText($tmp, $json, (New-Object System.Text.UTF8Encoding($false)))
  Move-Item -LiteralPath $tmp -Destination $Path -Force
}
function Assert-HexArchConfig([string]$Path, [string]$Exe) {
  if (-not (Test-Path -LiteralPath $Path)) { throw "config file missing: $Path" }
  $o = & $Exe config-check --config $Path 2>&1
  if ($LASTEXITCODE -ne 0) {
    Write-Host "`n  The configuration failed its own check:" -ForegroundColor Red
    $o | ForEach-Object { Write-Host "    $_" -ForegroundColor Red }
    throw "config-check failed for $Path; fix the [ERROR] line above and run the installer again"
  }
  Write-Host "  [ok] config read back and checked: $Path" -ForegroundColor Green
}
function Assert-HexArchInstallCheck([string]$Exe, [string]$Path) {
  & $Exe install-check --config $Path
  if ($LASTEXITCODE -ne 0) { throw "install-check reported [FAIL] lines above: this install is NOT ready" }
}


Write-Host "== 1/7 shared archive (the simulated JBOD) ==" -ForegroundColor Cyan
foreach ($i in 1..3) { New-Item -ItemType Directory -Force "C:\hx-jbod\bays\bay0$i" | Out-Null }
if (-not (Get-SmbShare -Name hxjbod -ErrorAction SilentlyContinue)) {
  New-SmbShare -Name hxjbod -Path C:\hx-jbod -FullAccess $ShareUser | Out-Null
}
if (-not (Get-NetFirewallRule -DisplayName "HexArch test share (SMB)" -ErrorAction SilentlyContinue)) {
  New-NetFirewallRule -DisplayName "HexArch test share (SMB)" -Direction Inbound -Protocol TCP -LocalPort 445 -Action Allow | Out-Null
}
$smbRule = Get-NetFirewallRule -DisplayName "HexArch test share (SMB)" -ErrorAction SilentlyContinue
$smbPort = if ($smbRule) { $smbRule | Get-NetFirewallPortFilter } else { $null }
if (-not $smbRule -or -not $smbPort -or "$($smbPort.LocalPort)" -ne "445") { throw "the firewall rule for the test share (TCP 445) is not in place; add it by hand: New-NetFirewallRule -DisplayName 'HexArch test share (SMB)' -Direction Inbound -Protocol TCP -LocalPort 445 -Action Allow" }
Write-Host "   \\$env:COMPUTERNAME\hxjbod shared (bays bay01..bay03)"

Write-Host "== 2/7 PostgreSQL catalog + replication role ==" -ForegroundColor Cyan
$env:PGPASSWORD = $env:PGSUPER_PASS
$dbPass = $env:HEXARCH_DB_PASS; if (-not $dbPass) { $dbPass = -join ((48..57)+(65..90)+(97..122) | Get-Random -Count 24 | ForEach-Object {[char]$_}) }
$replPass = $env:HEXARCH_REPL_PASS; if (-not $replPass) { $replPass = -join ((48..57)+(65..90)+(97..122) | Get-Random -Count 24 | ForEach-Object {[char]$_}) }
& $psql -U postgres -h 127.0.0.1 -c "DO \$\$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='hexarch') THEN CREATE ROLE hexarch LOGIN PASSWORD '$dbPass'; END IF; END \$\$;" | Out-Null
& $psql -U postgres -h 127.0.0.1 -c "DO \$\$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='repl') THEN CREATE ROLE repl LOGIN REPLICATION PASSWORD '$replPass'; END IF; END \$\$;" | Out-Null
& $psql -U postgres -h 127.0.0.1 -c "SELECT 'CREATE DATABASE hexarch OWNER hexarch' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname='hexarch')\gexec" | Out-Null
& $psql -U postgres -h 127.0.0.1 -c "ALTER SYSTEM SET listen_addresses = '*'" | Out-Null
$hba = Join-Path (& $psql -U postgres -h 127.0.0.1 -tAc "SHOW hba_file") ''
$hba = $hba.Trim()
$lines = @("host hexarch hexarch $Laptop2IP/32 scram-sha-256", "host replication repl $Laptop2IP/32 scram-sha-256")
$cur = Get-Content $hba -Raw
if ($cur -and -not $cur.EndsWith("`n")) { Add-Content -Path $hba -Value "" -Encoding ASCII; $cur += "`n" }
foreach ($l in $lines) { if ($cur -notmatch [regex]::Escape($l)) { Add-Content -Path $hba -Value $l -Encoding ASCII; Write-Host "   pg_hba: $l" } }
# read back: a pg_hba line that did not land stops the standby from replicating, silently
$hbaAfter = Get-Content $hba -Raw
foreach ($l in $lines) { if ($hbaAfter -notmatch [regex]::Escape($l)) { throw "pg_hba.conf did not keep the line: $l" } }
Restart-Service $pgSvc; Start-Sleep 3
Write-Host "   PostgreSQL ready for streaming replication from $Laptop2IP"

Write-Host "== 3/7 base install (creates the on-device release key) ==" -ForegroundColor Cyan
& powershell -ExecutionPolicy Bypass -File (Join-Path $root 'install.ps1') -Yes -NoStart -HostName $myIP `
  -Disks "$Drive\bay*" -AllowFolders -DatabaseUrl "postgres://hexarch:$dbPass@127.0.0.1:5432/hexarch"

Write-Host "== 4/7 disk map (share mapped only while active) ==" -ForegroundColor Cyan
Copy-Item (Join-Path $here 'laptop-disks.ps1') (Join-Path $lib 'laptop-disks.ps1') -Force
$share = [ordered]@{ host = $env:COMPUTERNAME; share = 'hxjbod'; drive = $Drive; user = $ShareUser; pass = $SharePass }
Write-HexArchJson -Path (Join-Path $lib 'laptop-share.json') -Object $share
$back = Get-Content (Join-Path $lib 'laptop-share.json') -Raw | ConvertFrom-Json
if ($back.share -ne 'hxjbod' -or $back.drive -ne $Drive -or $back.user -ne $ShareUser) {
  throw "laptop-share.json did not read back as written (share=$($back.share) drive=$($back.drive) user=$($back.user))"
}
& powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $lib 'laptop-disks.ps1') mount

Write-Host "== 5/7 node identity + HA settings ==" -ForegroundColor Cyan
$peerToken = $env:HEXARCH_PEER_TOKEN; if (-not $peerToken) { $peerToken = -join ((48..57)+(65..90)+(97..122) | Get-Random -Count 32 | ForEach-Object {[char]$_}) }
$j = Get-Content $conf -Raw | ConvertFrom-Json
$j | Add-Member -Force -NotePropertyName node_id -NotePropertyValue $NodeId
$j | Add-Member -Force -NotePropertyName role -NotePropertyValue 'active'
$j | Add-Member -Force -NotePropertyName peer_token -NotePropertyValue $peerToken
Write-HexArchJson -Path $conf -Object $j
Assert-HexArchConfig -Path $conf -Exe $exe
$env:HEXARCH_CONFIG = $conf
function Set-KV($k,$v){ & $exe setting set $k $v | Out-Null; Write-Host "   $k = $v" }
Set-KV ha_mount_command  "powershell -NoProfile -ExecutionPolicy Bypass -File C:\ProgramData\HexArch\laptop-disks.ps1 mount"
Set-KV ha_umount_command "powershell -NoProfile -ExecutionPolicy Bypass -File C:\ProgramData\HexArch\laptop-disks.ps1 umount"
Set-KV ha_vip_cidr $VipCidr
Set-KV ha_vip_iface $VipIface
Set-KV ha_peer_url "https://${Laptop2IP}:8443"
Set-KV ha_auto_takeover "false"   # laptops have no fence device: takeover is always a confirmed, manual step

Write-Host "== 6/7 start ==" -ForegroundColor Cyan
Start-Service HexArch; Start-Sleep 3
add-type @" using System.Net; using System.Security.Cryptography.X509Certificates;
public class Idem { public static void Off(){ ServicePointManager.ServerCertificateValidationCallback = delegate { return true; }; } } "@
[Idem]::Off()
try { $h = Invoke-RestMethod -TimeoutSec 15 -Uri "https://127.0.0.1:8443/api/v1/health"; Write-Host "   health: $($h.status)" }
catch { Write-Host "   app not answering yet: check Get-Service HexArch and the logs" -ForegroundColor Yellow }
Assert-HexArchConfig -Path $conf -Exe $exe
Assert-HexArchInstallCheck -Exe $exe -Path $conf

Write-Host "== 7/7 done - SAVE THESE (shown once) ==" -ForegroundColor Cyan
Write-Host @"
   laptop 1 IP:        $myIP
   floating address:   $($VipCidr -replace '/.*','')  (https://$($VipCidr -replace '/.*',''):8443)
   HEXARCH_REPL_PASS:  $replPass
   HEXARCH_DB_PASS:    $dbPass
   HEXARCH_PEER_TOKEN: $peerToken
   Next: on laptop 2 run install-laptop2.ps1 with the values above, then open the
   dashboard on laptop 1 -> High availability -> Add second node ($Laptop2IP).
   Create the admin on https://${myIP}:8443 (first run). Test cases: docs/windows/TEST-CASES-LAPTOP-HA.md
"@
