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
# --- one path for every JSON write -------------------------------------------------
# These three helpers exist because two installs failed on the same class of defect: a
# byte-order mark (PowerShell 5.1's "Set-Content -Encoding UTF8" adds one), a single value
# where the program needs an array, an object cut off by ConvertTo-Json's default depth of
# 2, and a write that nobody read back. Every JSON write below goes through Write-HexArchJson
# and every config write is read back with Assert-HexArchConfig before success is claimed.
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
  Write-HexArchJson -Path $cfgPath -Object $cfg
  Ok "wrote $cfgPath"
} else { Ok "kept your existing $cfgPath" }
# Read the file back with the program itself before anything is registered: a config that
# does not load would otherwise produce a service that never starts.
Assert-HexArchConfig -Path $cfgPath -Exe "$dir\hexarch.exe"
$svc = Get-Service HexArch -ErrorAction SilentlyContinue
if ($svc) {
  Stop-Service HexArch -ErrorAction SilentlyContinue
  sc.exe delete HexArch | Out-Null
  for ($i = 0; $i -lt 30 -and (Get-Service HexArch -ErrorAction SilentlyContinue); $i++) { Start-Sleep 1 }
  if (Get-Service HexArch -ErrorAction SilentlyContinue) { throw "the old HexArch service is still registered after 30 seconds; run 'sc.exe delete HexArch' and start the installer again" }
}
New-Service -Name HexArch -DisplayName "HexArch archival storage" -BinaryPathName "`"$dir\hexarch.exe`" serve --config `"$cfgPath`"" -StartupType Automatic | Out-Null
sc.exe failure HexArch reset= 86400 actions= restart/5000/restart/5000/restart/30000 | Out-Null
$qc = sc.exe qc HexArch 2>&1 | Out-String
if ($qc -notmatch [regex]::Escape("$dir\hexarch.exe")) { throw "the service was registered but its command line does not name $dir\hexarch.exe; check: sc.exe qc HexArch" }
if (-not (Get-NetFirewallRule -DisplayName "HexArch web" -ErrorAction SilentlyContinue)) {
  New-NetFirewallRule -DisplayName "HexArch web" -Direction Inbound -Protocol TCP -LocalPort 8443 -Action Allow | Out-Null
}
# Read back the firewall rule instead of trusting the call that created it: a rule that
# already existed with another port or disabled would otherwise be reported as opened.
$fwRule = Get-NetFirewallRule -DisplayName "HexArch web" -ErrorAction SilentlyContinue
$fwPort = if ($fwRule) { $fwRule | Get-NetFirewallPortFilter } else { $null }
if (-not $fwRule -or -not $fwPort -or "$($fwPort.LocalPort)" -ne "8443" -or "$($fwRule.Enabled)" -ne "True" -or "$($fwRule.Direction)" -ne "Inbound") {
  throw "the firewall rule 'HexArch web' is not in place for inbound TCP 8443 (found: port $($fwPort.LocalPort), enabled $($fwRule.Enabled), $($fwRule.Direction)); add it by hand: New-NetFirewallRule -DisplayName 'HexArch web' -Direction Inbound -Protocol TCP -LocalPort 8443 -Action Allow"
}
Ok "service registered, firewall rule for 8443 read back and confirmed"
if (-not $NoStart) {
  Start-Service HexArch; Start-Sleep 3
  $st = (Get-Service HexArch).Status
  if ($st -ne 'Running') {
    Write-Host "`n  The HexArch service did not stay running (status: $st)." -ForegroundColor Red
    Write-Host "  Service log:  Get-Content '$data\logs\hexarch.log' -Tail 40" -ForegroundColor Yellow
    Write-Host "  Or run it once in the foreground to see the error directly:" -ForegroundColor Yellow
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
if (-not $NoStart) {
  Say "self-check"
  Assert-HexArchInstallCheck -Exe "$dir\hexarch.exe" -Path $cfgPath
}
Write-Host "`n  HexArch is installed." -ForegroundColor Green
Write-Host "  Open   https://${HostName}:8443 and create the administrator (first run)."
Write-Host "  Trust  copy $data\data\tls\ca.crt to client PCs to remove the browser warning."
Write-Host "  Menu   & '$dir\hexarch.exe' menu --config '$cfgPath'"
Write-Host "  Check  & '$dir\hexarch.exe' install-check --config '$cfgPath'   (any time; no login needed)`n"
