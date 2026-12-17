<#
 HexArch installer for Windows Server / Windows 10+.
 Run in an elevated PowerShell from the unpacked release folder:
   powershell -ExecutionPolicy Bypass -File .\install.ps1 [-Host name] [-Disks 'D:\\ARCH*,E:\\ARCH*'] [-Yes] [-DatabaseUrl postgres://...  |  -Sqlite] [-AllowFolders (test only: use plain folders as disks)]
 Installs hexarch.exe as the Windows service "HexArch" and opens firewall port 8443.
#>
param([string]$HostName = "", [string]$Disks = "", [switch]$Yes, [switch]$NoStart, [string]$DatabaseUrl = "", [switch]$Sqlite, [switch]$AllowFolders, [switch]$NoKeygen)
$ErrorActionPreference = "Stop"
function Say($m){ Write-Host "  $m" -ForegroundColor Cyan }
function Ok($m){ Write-Host "  [ok] $m" -ForegroundColor Green }
Clear-Host
@'
 _   _               _             _     
| | | | _____  __   / \   _ __ ___| |__  
| |_| |/ _ \ \/ /  / _ \ | '__/ __| '_ \ 
|  _  |  __/>  <  / ___ \| | | (__| | | |
|_| |_|\___/_/\_\/_/   \_\_|  \___|_| |_|
'@ | Write-Host -ForegroundColor Magenta
Write-Host "  archival storage installer" -ForegroundColor DarkGray
Write-Host "  Made with love by Hexmon Technology`n" -ForegroundColor DarkGray

if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw "Run PowerShell as Administrator." }
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$exe = Join-Path $here "hexarch.exe"
if (-not (Test-Path $exe)) { throw "hexarch.exe not found next to install.ps1" }
if (-not $HostName) { $HostName = [System.Net.Dns]::GetHostName() }
if (-not $Yes) {
  $a = Read-Host "  Server name or IP clients will use [$HostName]"; if ($a) { $HostName = $a }
  $a = Read-Host "  Archive disk folders, comma separated (e.g. D:\ARCH*,E:\ARCH*)"; if ($a) { $Disks = $a }
}
$dir = "$env:ProgramFiles\HexArch"; $data = "$env:ProgramData\HexArch"
New-Item -ItemType Directory -Force $dir, $data | Out-Null
Copy-Item $exe "$dir\hexarch.exe" -Force; Ok "program copied to $dir"
[string[]]$globs = @(); if ($Disks) { $globs = @($Disks.Split(",") | ForEach-Object { $_.Trim() } | Where-Object { $_ }) }
$cfgPath = "$data\config.json"
if (-not (Test-Path $cfgPath)) {
  if (-not $DatabaseUrl -and -not $Sqlite) { throw "Choose the catalog database: -DatabaseUrl 'postgres://user:pass@host:5432/hexarch' (standard) or -Sqlite (tiny installs only)." }
  $cfg = [ordered]@{ node_id = $env:COMPUTERNAME; role = "active"; data_dir = "$data\data"; listen = ":8443"; public_host = $HostName; disk_globs = $globs }
  if ($AllowFolders) { $cfg.allow_non_mountpoint = $true }
  if ($DatabaseUrl) { $cfg.database_url = $DatabaseUrl } else { $cfg.database = "sqlite" }
  # UTF-8 WITHOUT a byte-order mark: Windows PowerShell 5.1 adds one with -Encoding UTF8,
  # and a BOM in front of the JSON stops the service from starting.
  $json = $cfg | ConvertTo-Json
  [IO.File]::WriteAllText($cfgPath, $json, (New-Object System.Text.UTF8Encoding($false)))
  Ok "wrote $cfgPath"
} else { Ok "kept your existing $cfgPath" }
# Validate the config with the program itself before anything is registered: a config that
# does not load would otherwise produce a service that never starts.
$cc = & "$dir\hexarch.exe" config-check --config "$cfgPath" 2>&1
if ($LASTEXITCODE -ne 0) {
  Write-Host "`n  The configuration failed its own check:" -ForegroundColor Red
  $cc | ForEach-Object { Write-Host "    $_" -ForegroundColor Red }
  throw "hexarch config-check failed; fix the [ERROR] line above and run the installer again"
}
Ok "configuration checked"
$svc = Get-Service HexArch -ErrorAction SilentlyContinue
if ($svc) { Stop-Service HexArch -ErrorAction SilentlyContinue; sc.exe delete HexArch | Out-Null; Start-Sleep 2 }
New-Service -Name HexArch -DisplayName "HexArch archival storage" -BinaryPathName "`"$dir\hexarch.exe`" serve --config `"$cfgPath`"" -StartupType Automatic | Out-Null
sc.exe failure HexArch reset= 86400 actions= restart/5000/restart/5000/restart/30000 | Out-Null
New-NetFirewallRule -DisplayName "HexArch web" -Direction Inbound -Protocol TCP -LocalPort 8443 -Action Allow -ErrorAction SilentlyContinue | Out-Null
Ok "service registered, firewall port 8443 opened"
if (-not $NoStart) {
  Start-Service HexArch; Start-Sleep 3
  $st = (Get-Service HexArch).Status
  if ($st -ne 'Running') {
    Write-Host "`n  The HexArch service did not stay running (status: $st)." -ForegroundColor Red
    Write-Host "  The service log is not captured, so run it once in the foreground to see the error:" -ForegroundColor Yellow
    Write-Host "    & '$dir\hexarch.exe' serve --config '$cfgPath'" -ForegroundColor Yellow
    Write-Host "  Fix what it reports, then: Start-Service HexArch`n" -ForegroundColor Yellow
    throw "HexArch service failed to start"
  }
  Ok "service is Running"
}
if (-not $NoKeygen -and -not (Test-Path "$data\release.key")) {
  Say "release signing key: generated on THIS machine, the private key never leaves it (docs/RELEASE-KEY.md)"
  $pass = $env:HEXSIGN_PASSPHRASE
  if (-not $pass -and $Yes) {
    Write-Host "  skipped (unattended and HEXSIGN_PASSPHRASE not set). Later: & '$dir\hexarch.exe' release-keygen -out '$data\release.key' -pub '$data\release.pub'" -ForegroundColor Yellow
  } else {
  if (-not $pass) {
    $p1 = Read-Host "  Choose a passphrase for the release key (12+ characters)" -AsSecureString
    $p2 = Read-Host "  Type it again" -AsSecureString
    $s1 = [System.Net.NetworkCredential]::new('', $p1).Password
    $s2 = [System.Net.NetworkCredential]::new('', $p2).Password
    if ($s1 -cne $s2) { throw "passphrases differ" }
    $pass = $s1
  }
  $env:HEXSIGN_PASSPHRASE = $pass
  try { & "$dir\hexarch.exe" release-keygen -out "$data\release.key" -pub "$data\release.pub"
        if ($LASTEXITCODE) { throw "release-keygen failed" }
        Ok "release key at $data\release.key - back it up to two offline places"
  } finally { Remove-Item Env:HEXSIGN_PASSPHRASE -ErrorAction SilentlyContinue }
  }
} elseif (Test-Path "$data\release.key") { Ok "release key already exists (kept)" }
Write-Host "`n  HexArch is installed." -ForegroundColor Green
Write-Host "  Open   https://${HostName}:8443 and create the administrator (first run)."
Write-Host "  Trust  copy $data\data\tls\ca.crt to client PCs to remove the browser warning."
Write-Host "  Menu   & '$dir\hexarch.exe' menu --config '$cfgPath'`n"
