# Launches an unattended Windows Sandbox run of the UCU Windows test bundle and verifies
# all 8 zero-disturbance sentinel checks (foreground focus, activation, Z-order raise,
# real pointer drift <= 1 px, clipboard sequence, unexpected user-app popup, held keys,
# and user typing integrity).
#
# Usage (on a Windows 10/11 Pro/Enterprise host with Windows Sandbox enabled):
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File run-sandbox.ps1 -BundleDir <dir> [-Only <regex>] [-TimeoutSec 900]
param(
    [string]$BundleDir = (Split-Path -Parent $PSScriptRoot),
    [string]$Only = '.',
    [int]$TimeoutSec = 900
)
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

$sandboxExe = Join-Path $env:WINDIR 'System32\WindowsSandbox.exe'
if (-not (Test-Path -LiteralPath $sandboxExe)) {
    Write-Error "Windows Sandbox is not enabled on this machine ($sandboxExe missing). Enable optional feature Containers-DisposableClientVM."
    exit 2
}

$bundle = (Resolve-Path -LiteralPath $BundleDir).Path
$outDir = Join-Path ([IO.Path]::GetTempPath()) ('ucu-sandbox-out-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
New-Item -ItemType Directory -Force -Path $outDir | Out-Null

# Pass filter arguments via output share so the bundle mount stays strictly read-only.
@{ only = $Only; timeout_sec = $TimeoutSec } | ConvertTo-Json -Compress |
    Set-Content -LiteralPath (Join-Path $outDir 'config.json') -Encoding UTF8

$wsbPath = Join-Path $outDir 'ucu-tests.wsb'
$wsb = @"
<Configuration>
  <VGpu>Disable</VGpu>
  <Networking>Disable</Networking>
  <AudioInput>Disable</AudioInput>
  <VideoInput>Disable</VideoInput>
  <ProtectedClient>Enable</ProtectedClient>
  <MappedFolders>
    <MappedFolder>
      <HostFolder>$bundle</HostFolder>
      <SandboxFolder>C:\Users\WDAGUtilityAccount\Desktop\ucu-bundle</SandboxFolder>
      <ReadOnly>true</ReadOnly>
    </MappedFolder>
    <MappedFolder>
      <HostFolder>$outDir</HostFolder>
      <SandboxFolder>C:\Users\WDAGUtilityAccount\Desktop\ucu-out</SandboxFolder>
      <ReadOnly>false</ReadOnly>
    </MappedFolder>
  </MappedFolders>
  <LogonCommand>
    <Command>powershell.exe -NoProfile -ExecutionPolicy Bypass -File C:\Users\WDAGUtilityAccount\Desktop\ucu-bundle\sandbox\sandbox-entry.ps1 -BundleDir C:\Users\WDAGUtilityAccount\Desktop\ucu-bundle -OutDir C:\Users\WDAGUtilityAccount\Desktop\ucu-out</Command>
  </LogonCommand>
</Configuration>
"@
Set-Content -LiteralPath $wsbPath -Value $wsb -Encoding UTF8

Write-Host "Starting Windows Sandbox..."
Write-Host "  Bundle: $bundle"
Write-Host "  Output: $outDir"
$proc = Start-Process -FilePath $sandboxExe -ArgumentList $wsbPath -PassThru

$doneFile = Join-Path $outDir 'done.json'
$deadline = (Get-Date).AddSeconds($TimeoutSec)
while ((Get-Date) -lt $deadline) {
    if (Test-Path -LiteralPath $doneFile) { break }
    if ($proc.HasExited) { break }
    Start-Sleep -Seconds 2
}

if (-not (Test-Path -LiteralPath $doneFile)) {
    Write-Error "Sandbox test run timed out or exited before writing $doneFile"
    if (-not $proc.HasExited) { $proc.Kill() }
    exit 1
}

$summary = Get-Content -LiteralPath $doneFile -Raw -Encoding UTF8 | ConvertFrom-Json
Write-Host ''
Write-Host '=== Windows Sandbox Summary ==='
Write-Host ("Exit code:       {0}" -f $summary.exit_code)
Write-Host ("Sentinel alerts: {0}" -f $summary.sentinel_alerts)
Write-Host ("Log file:        {0}" -f (Join-Path $outDir 'tests.log'))
Write-Host ("Sentinel log:    {0}" -f (Join-Path $outDir 'sentinel.log'))
if ($summary.sentinel_issues) {
    foreach ($issue in $summary.sentinel_issues) { Write-Host ("  [SENTINEL] {0}" -f $issue) }
}
if (-not $proc.HasExited) {
    Start-Sleep -Seconds 2
    Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
}
if ($summary.exit_code -ne 0 -or $summary.sentinel_alerts -gt 0) { exit 1 }
exit 0
