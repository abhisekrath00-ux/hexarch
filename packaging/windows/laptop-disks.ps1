# laptop-disks.ps1 - map/unmap the simulated shared archive (an SMB share hosted on laptop 1).
# HexArch runs this through ha_mount_command / ha_umount_command. Only the ACTIVE laptop maps
# the drive: the standby never maps it, mirroring how the standby server never mounts the JBOD.
# Map file: C:\ProgramData\HexArch\laptop-share.json, written by install-laptop1/2.ps1:
#   {"host":"HX-A","share":"hxjbod","drive":"H:","user":"HX-A\\hxshare","pass":"..."}
# TEST RIG ONLY (docs/windows/LAPTOP-HA.md). A real setup uses ha-disks.ps1 and physical disks.
param([ValidateSet('mount','umount','list')][string]$Action = 'list',
      [string]$Map = "$env:ProgramData\HexArch\laptop-share.json")
$ErrorActionPreference = 'Stop'
if (-not (Test-Path $Map)) { throw "map file $Map missing (install-laptop1.ps1 / install-laptop2.ps1 writes it)" }
$m = Get-Content $Map -Raw | ConvertFrom-Json
$unc = "\\$($m.host)\$($m.share)"
$drv = $m.drive          # e.g. "H:"
switch ($Action) {
  'list' {
    "share: $unc  drive: $drv"
    if (Test-Path "$drv\") { "state: MAPPED (this laptop may be active)" } else { "state: not mapped (standby)" }
  }
  'mount' {
    if (-not (Test-Path "$drv\")) {
      if ($m.user) { net use $drv $unc "/user:$($m.user)" "$($m.pass)" | Out-Null }
      else         { net use $drv $unc | Out-Null }
    }
    if (-not (Test-Path "$drv\bay01")) { throw "share reachable but $drv\bay01 not visible - check the share and its bays" }
    Write-Output "laptop-disks: $unc mapped at $drv"
  }
  'umount' {
    if (Test-Path "$drv\") { net use $drv /delete /y | Out-Null }
    Write-Output "laptop-disks: $drv unmapped"
  }
}
