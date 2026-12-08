# install-ha-node.ps1 - install one HexArch HA node on Windows Server (docs/windows/HA-WINDOWS.md).
# Run in an elevated PowerShell from the unpacked release folder. Example (standby):
#   $env:HEXARCH_ADMIN_PASS='...'; .\multivm\install-ha-node.ps1 -Role standby -NodeId hx-b `
#     -DatabaseUrl "postgres://hexarch:***@localhost/hexarch" -VipCidr 192.168.10.50/24 -VipIface "Ethernet" `
#     -Peer https://192.168.10.11:8443 -Fence "ipmitool -I lanplus -H 192.168.10.2 -U user -P *** power off"
# UNTESTED: written without a Windows machine; the Codex run of docs/windows/TEST-CASES-WINDOWS-HA.md covers it.
param([Parameter(Mandatory=$true)][ValidateSet('active','standby')][string]$Role,
      [Parameter(Mandatory=$true)][string]$NodeId,
      [Parameter(Mandatory=$true)][string]$DatabaseUrl,
      [string]$VipCidr = "", [string]$VipIface = "", [string]$Peer = "", [string]$Fence = "",
      [string]$Disks = "", [switch]$NoStart)
$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$root = Split-Path -Parent $here
$exe  = Join-Path $root 'hexarch.exe'
if (-not (Test-Path $exe)) { throw "hexarch.exe not found next to packaging\; run from the unpacked release folder" }
$conf = 'C:\ProgramData\HexArch\config.json'

Write-Host "== 1/6 base install ==" -ForegroundColor Cyan
$args = @('-Yes','-DatabaseUrl',$DatabaseUrl)
if ($Disks) { $args += @('-Disks',$Disks) }
& powershell -ExecutionPolicy Bypass -File (Join-Path $root 'install.ps1') @args

Write-Host "== 2/6 disk hook helper ==" -ForegroundColor Cyan
$lib = 'C:\ProgramData\HexArch'
Copy-Item (Join-Path $here 'ha-disks.ps1') (Join-Path $lib 'ha-disks.ps1') -Force
Copy-Item (Join-Path $here 'ha-check.ps1') (Join-Path $lib 'ha-check.ps1') -Force
if (-not (Test-Path (Join-Path $lib 'ha-disks.csv'))) {
  @"
Number,Mount
# disk numbers from Get-Disk, one row per shared disk, mount folder per INSTALL-WINDOWS.md:
# 3,E:\archive\bay01
"@ | Set-Content (Join-Path $lib 'ha-disks.csv')
  Write-Host "   wrote $lib\ha-disks.csv - EDIT IT with your real disk numbers" }

Write-Host "== 3/6 node identity ==" -ForegroundColor Cyan
$j = Get-Content $conf -Raw | ConvertFrom-Json
$j | Add-Member -Force -NotePropertyName node_id -NotePropertyValue $NodeId
$j | Add-Member -Force -NotePropertyName role -NotePropertyValue $Role
$j | ConvertTo-Json -Depth 8 | Set-Content $conf

Write-Host "== 4/6 HA settings ==" -ForegroundColor Cyan
$env:HEXARCH_CONFIG = $conf
function Set-KV($k,$v){ & $exe setting set $k $v | Out-Null; Write-Host "   $k = $v" }
Set-KV ha_mount_command  "powershell -NoProfile -ExecutionPolicy Bypass -File C:\ProgramData\HexArch\ha-disks.ps1 mount"
Set-KV ha_umount_command "powershell -NoProfile -ExecutionPolicy Bypass -File C:\ProgramData\HexArch\ha-disks.ps1 umount"
if ($VipCidr) { Set-KV ha_vip_cidr $VipCidr }
if ($VipIface){ Set-KV ha_vip_iface $VipIface }
if ($Peer)    { Set-KV ha_peer_url $Peer }
if ($Role -eq 'standby') {
  if ($Fence) { Set-KV ha_fence_command $Fence }
  else { Write-Host "   WARNING: no -Fence given: automatic failover will refuse (manual takeover still works)" -ForegroundColor Yellow }
}

Write-Host "== 5/6 administrator ==" -ForegroundColor Cyan
if ($env:HEXARCH_ADMIN_PASS) { $env:HEXARCH_PASSWORD = $env:HEXARCH_ADMIN_PASS
  & $exe user add admin admin | Out-Null; if ($LASTEXITCODE) { Write-Host "   admin already exists (kept)" } else { Write-Host "   admin created" } }
else { Write-Host "   HEXARCH_ADMIN_PASS not set: create the admin later with: hexarch.exe user add admin admin" }

Write-Host "== 6/6 start ==" -ForegroundColor Cyan
if (-not $NoStart) { Restart-Service HexArch; Get-Service HexArch }
Write-Host "Done. Edit C:\ProgramData\HexArch\ha-disks.csv, then run ha-disks.ps1 -Action list to check the map."
