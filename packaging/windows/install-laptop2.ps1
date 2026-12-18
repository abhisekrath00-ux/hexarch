# install-laptop2.ps1 - HexArch laptop test rig, LAPTOP 2 (standby). docs/windows/LAPTOP-HA.md.
# Run in an elevated PowerShell from the unpacked release folder, AFTER install-laptop1.ps1:
#   $env:PGSUPER_PASS='postgres password on THIS laptop'
#   .\windows-laptop-kit\install-laptop2.ps1 -Laptop1IP 192.168.1.21 -VipCidr 192.168.1.50/24 `
#     -ReplPass '...' -PeerToken '...' -ShareUser 'HX-A\hxshare' -SharePass '...'
# This laptop becomes a streaming replica of laptop 1's PostgreSQL and the standby HexArch node.
# It never maps the shared drive while standby. No release key here: the key lives on laptop 1.
# UNTESTED: written without a Windows machine; docs/windows/TEST-CASES-LAPTOP-HA.md covers it.
param([Parameter(Mandatory=$true)][string]$Laptop1IP,
      [Parameter(Mandatory=$true)][string]$VipCidr,
      [Parameter(Mandatory=$true)][string]$ReplPass,
      [Parameter(Mandatory=$true)][string]$PeerToken,
      [Parameter(Mandatory=$true)][string]$ShareUser,
      [Parameter(Mandatory=$true)][string]$SharePass,
      [string]$VipIface = "", [string]$NodeId = "hx-b",
      [string]$PgBin = "C:\Program Files\PostgreSQL\16\bin",
      [string]$Drive = "H:")
$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$root = Split-Path -Parent $here
$exe  = Join-Path $root 'hexarch.exe'
if (-not (Test-Path $exe)) { throw "hexarch.exe not found; run from the unpacked release folder" }
if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw "Run PowerShell as Administrator." }
$psql = Join-Path $PgBin 'psql.exe'
$basebackup = Join-Path $PgBin 'pg_basebackup.exe'
if (-not (Test-Path $basebackup)) { throw "pg_basebackup not found at $basebackup - install PostgreSQL 16: winget install -e --id PostgreSQL.PostgreSQL.16" }
$pgSvc = (Get-Service postgresql* | Select-Object -First 1).Name
if (-not $pgSvc) { throw "no postgresql* service found" }
if (-not $env:PGSUPER_PASS) { throw 'set $env:PGSUPER_PASS to the postgres superuser password on THIS laptop first' }
if (-not $VipIface) { $VipIface = (Get-NetAdapter | Where-Object Status -eq 'Up' | Select-Object -First 1).Name }
$env:PGPASSWORD = $env:PGSUPER_PASS
$pgData = (& $psql -U postgres -h 127.0.0.1 -tAc "SHOW data_directory").Trim()
if (-not $pgData) { throw "cannot read the PostgreSQL data directory - is PGSUPER_PASS correct for THIS laptop?" }
$conf = 'C:\ProgramData\HexArch\config.json'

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

$lib  = 'C:\ProgramData\HexArch'

Write-Host "== 1/6 PostgreSQL standby (pg_basebackup from laptop 1) ==" -ForegroundColor Cyan
if (Test-Path (Join-Path $pgData 'standby.signal')) { Write-Host "   already a standby, keeping the existing data directory" }
else {
  Stop-Service $pgSvc
  $bak = "$pgData.preshexarch-$(Get-Date -Format yyyyMMddHHmmss)"
  Rename-Item $pgData $bak
  $env:PGPASSWORD = $ReplPass
  & $basebackup -h $Laptop1IP -U repl -D $pgData -P -X stream -R
  if ($LASTEXITCODE) { throw "pg_basebackup failed (check laptop 1 pg_hba and the replication password). The old data directory was kept at $bak" }
  (Get-Acl $bak) | Set-Acl $pgData   # same service-account permissions as the installer set
  Remove-Item Env:PGPASSWORD -ErrorAction SilentlyContinue
  Start-Service $pgSvc; Start-Sleep 3
}
$env:PGPASSWORD = $env:PGSUPER_PASS
$inRecovery = (& $psql -U postgres -h 127.0.0.1 -tAc "SELECT pg_is_in_recovery()").Trim()
if ($inRecovery -ne 't') { throw "this PostgreSQL is not in recovery; standby setup failed" }
Write-Host "   streaming replica of ${Laptop1IP}: ok"

Write-Host "== 2/6 catalog login (replicated from laptop 1) ==" -ForegroundColor Cyan
# the hexarch role + database replicate from laptop 1; nothing to create here.
$dbPass = Read-Host "   HEXARCH_DB_PASS printed by install-laptop1.ps1"

Write-Host "== 3/6 base install (no release key on the standby) ==" -ForegroundColor Cyan
& powershell -ExecutionPolicy Bypass -File (Join-Path $root 'install.ps1') -Yes -NoStart -NoKeygen -HostName $NodeId `
  -Disks "$Drive\bay*" -AllowFolders -DatabaseUrl "postgres://hexarch:$dbPass@127.0.0.1:5432/hexarch"

Write-Host "== 4/6 disk map (standby: never mapped) ==" -ForegroundColor Cyan
Copy-Item (Join-Path $here 'laptop-disks.ps1') (Join-Path $lib 'laptop-disks.ps1') -Force
$share = [ordered]@{ host = $Laptop1IP; share = 'hxjbod'; drive = $Drive; user = $ShareUser; pass = $SharePass }
Write-HexArchJson -Path (Join-Path $lib 'laptop-share.json') -Object $share
$back = Get-Content (Join-Path $lib 'laptop-share.json') -Raw | ConvertFrom-Json
if ($back.host -ne $Laptop1IP -or $back.share -ne 'hxjbod' -or $back.drive -ne $Drive) {
  throw "laptop-share.json did not read back as written (host=$($back.host) share=$($back.share) drive=$($back.drive))"
}

Write-Host "== 5/6 node identity + HA settings ==" -ForegroundColor Cyan
$j = Get-Content $conf -Raw | ConvertFrom-Json
$j | Add-Member -Force -NotePropertyName node_id -NotePropertyValue $NodeId
$j | Add-Member -Force -NotePropertyName role -NotePropertyValue 'standby'
$j | Add-Member -Force -NotePropertyName peer_token -NotePropertyValue $PeerToken
Write-HexArchJson -Path $conf -Object $j
Assert-HexArchConfig -Path $conf -Exe $exe
$env:HEXARCH_CONFIG = $conf
function Set-KV($k,$v){ & $exe setting set $k $v | Out-Null; Write-Host "   $k = $v" }
Set-KV ha_mount_command  "powershell -NoProfile -ExecutionPolicy Bypass -File C:\ProgramData\HexArch\laptop-disks.ps1 mount"
Set-KV ha_umount_command "powershell -NoProfile -ExecutionPolicy Bypass -File C:\ProgramData\HexArch\laptop-disks.ps1 umount"
Set-KV ha_vip_cidr $VipCidr
Set-KV ha_vip_iface $VipIface
Set-KV ha_peer_url "https://${Laptop1IP}:8443"
Set-KV ha_auto_takeover "false"   # no fence device on laptops: takeover is a confirmed manual step
Write-Host "   no fence device: automatic failover stays OFF; failover = confirm laptop 1 HexArch is stopped, then takeover" -ForegroundColor Yellow

Write-Host "== 6/6 start ==" -ForegroundColor Cyan
Start-Service HexArch; Start-Sleep 3
add-type @" using System.Net; using System.Security.Cryptography.X509Certificates;
public class Idem { public static void Off(){ ServicePointManager.ServerCertificateValidationCallback = delegate { return true; }; } } "@
[Idem]::Off()
try { $h = Invoke-RestMethod -TimeoutSec 15 -Uri "https://127.0.0.1:8443/api/v1/health"; Write-Host "   health: $($h.status)" }
catch { Write-Host "   app not answering yet: check Get-Service HexArch and the logs" -ForegroundColor Yellow }
Assert-HexArchConfig -Path $conf -Exe $exe
Assert-HexArchInstallCheck -Exe $exe -Path $conf
Write-Host "Standby ready. Sign in with laptop 1's admin (replicated). On laptop 1: High availability -> Add second node, enter this laptop's IP." -ForegroundColor Green
