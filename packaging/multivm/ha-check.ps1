# ha-check.ps1 - fails (exit 1) unless exactly one node is active and the VIP answers.
# Usage: powershell -File ha-check.ps1 https://hx-a:8443 https://hx-b:8443 [https://VIP:8443]
param([Parameter(Mandatory=$true)][string]$A, [Parameter(Mandatory=$true)][string]$B, [string]$VIP = "")
add-type @" using System.Net; using System.Security.Cryptography.X509Certificates;
public class Idem { public static void Off(){ ServicePointManager.ServerCertificateValidationCallback = delegate { return true; }; } } "@
[Idem]::Off()
function Mode($u) { try { (Invoke-RestMethod -TimeoutSec 10 -Uri "$u/api/v1/ha").mode } catch { "down" } }
$ma = Mode $A; $mb = Mode $B
Write-Output "A($A)=$ma  B($B)=$mb"
if (-not (($ma -eq 'active' -and $mb -ne 'active') -or ($mb -eq 'active' -and $ma -ne 'active'))) {
  Write-Error "not exactly one active node"; exit 1 }
if ($VIP) { try { $h = Invoke-RestMethod -TimeoutSec 10 -Uri "$VIP/api/v1/health"; if ($h.status -ne 'ok') { throw $h } ; Write-Output "VIP ok" }
  catch { Write-Error "VIP does not answer"; exit 1 } }
Write-Output "OK"
