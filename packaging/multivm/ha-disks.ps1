# ha-disks.ps1 - bring the shared HexArch disks online and mounted, or unmounted and offline.
# HexArch runs this through ha_mount_command / ha_umount_command. The standby keeps the shared
# disks OFFLINE (Windows refuses all I/O to an offline disk: stronger than an unmount), so the
# two servers can never write the same NTFS volumes.
# Map file: C:\ProgramData\HexArch\ha-disks.csv with header Number,Mount and one row per disk:
#   1,E:\archive\bay01
# Disk numbers come from Get-Disk. Use mount FOLDERS, not drive letters (INSTALL-WINDOWS.md).
# UNTESTED: written without a Windows machine. Run Action 'list' first and check by hand.
param([ValidateSet('mount','umount','list')][string]$Action = 'list',
      [string]$Map = "$env:ProgramData\HexArch\ha-disks.csv")
$ErrorActionPreference = 'Stop'
if (-not (Test-Path $Map)) { throw "map file $Map missing (create it: Number,Mount per line)" }
$rows = Import-Csv $Map
foreach ($r in $rows) {
  $n = [int]$r.Number; $mp = $r.Mount
  $disk = Get-Disk -Number $n
  switch ($Action) {
    'list'  { "{0}  {1}  offline={2} readonly={3}" -f $n, $mp, $disk.IsOffline, $disk.IsReadOnly }
    'mount' {
      if ($disk.IsOffline)  { Set-Disk -Number $n -IsOffline $false }
      if ($disk.IsReadOnly) { Set-Disk -Number $n -IsReadOnly $false }
      $part = Get-Partition -DiskNumber $n | Where-Object { $_.Type -eq 'Basic' -or $_.DriveLetter } | Select-Object -First 1
      if (-not $part) { throw "disk $n has no usable partition" }
      $existing = (Get-Partition -DiskNumber $n -PartitionNumber $part.PartitionNumber).AccessPaths
      if ($existing -notcontains $mp) {
        New-Item -ItemType Directory -Force -Path $mp | Out-Null
        Add-PartitionAccessPath -DiskNumber $n -PartitionNumber $part.PartitionNumber -AccessPath $mp
      }
      # drop any drive letter: clients must reach the archive through HexArch, not Explorer
      foreach ($ap in $existing) { if ($ap -match '^[A-Z]:\\$' -and $ap -ne $mp) {
        Remove-PartitionAccessPath -DiskNumber $n -PartitionNumber $part.PartitionNumber -AccessPath $ap } }
      Write-Output "ha-disks: disk $n online and mounted at $mp"
    }
    'umount' {
      $parts = Get-Partition -DiskNumber $n
      foreach ($p in $parts) { foreach ($ap in $p.AccessPaths) { if ($ap -eq $mp) {
        Remove-PartitionAccessPath -DiskNumber $n -PartitionNumber $p.PartitionNumber -AccessPath $ap } } }
      Set-Disk -Number $n -IsOffline $true
      Write-Output "ha-disks: disk $n unmounted and offline"
    }
  }
}
