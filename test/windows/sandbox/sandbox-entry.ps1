# Runs inside Windows Sandbox via <LogonCommand>: opens a foreground stand-in window,
# starts the 8-check zero-disturbance sentinel, executes the test suite, evaluates
# sentinel violations, and writes done.json to the shared output directory.
param(
    [string]$BundleDir = 'C:\Users\WDAGUtilityAccount\Desktop\ucu-bundle',
    [string]$OutDir = 'C:\Users\WDAGUtilityAccount\Desktop\ucu-out'
)
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

$cfgPath = Join-Path $OutDir 'config.json'
$only = '.'
$timeoutSec = 900
if (Test-Path -LiteralPath $cfgPath) {
    $cfg = Get-Content -LiteralPath $cfgPath -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($cfg.only) { $only = $cfg.only }
    if ($cfg.timeout_sec) { $timeoutSec = [int]$cfg.timeout_sec }
}

$stopFile = Join-Path $OutDir 'stop-sentinel.flag'
$sentinelLog = Join-Path $OutDir 'sentinel.log'
$testsLog = Join-Path $OutDir 'tests.log'
Remove-Item -LiteralPath $stopFile -Force -ErrorAction SilentlyContinue

# Open Notepad as the simulated user's foreground window so focus/Z-order/popup checks are real.
$standIn = Start-Process -FilePath 'notepad.exe' -PassThru
Start-Sleep -Seconds 2

$frontBefore = & (Join-Path $BundleDir 'front.ps1') | ConvertFrom-Json
$watchProc = Start-Process -FilePath 'powershell.exe' -ArgumentList @(
    '-NoProfile', '-ExecutionPolicy', 'Bypass',
    '-File', (Join-Path $BundleDir 'fgwatch.ps1'),
    '-Seconds', $timeoutSec,
    '-StopFile', $stopFile,
    '-OutFile', $sentinelLog
) -WindowStyle Hidden -PassThru
Start-Sleep -Milliseconds 400

$exitCode = 0
try {
    & (Join-Path $BundleDir '全部测试.ps1') -Only $only *>&1 | Tee-Object -FilePath $testsLog | Out-Null
    $exitCode = $LASTEXITCODE
} catch {
    $_ | Out-File -FilePath $testsLog -Append -Encoding UTF8
    $exitCode = 1
}

New-Item -ItemType File -Force -Path $stopFile | Out-Null
if (-not $watchProc.WaitForExit(5000)) { $watchProc.Kill() }
$frontAfter = & (Join-Path $BundleDir 'front.ps1') | ConvertFrom-Json

$issues = @()
if ($frontBefore.clipboard_seq -ne $frontAfter.clipboard_seq) {
    $issues += "clipboard changed ($($frontBefore.clipboard_seq) -> $($frontAfter.clipboard_seq))"
}
if ($frontAfter.held) {
    $issues += "modifier keys left held: $($frontAfter.held)"
}
if (Test-Path -LiteralPath $sentinelLog) {
    foreach ($line in (Get-Content -LiteralPath $sentinelLog -Encoding UTF8)) {
        if ($line -match ' (clipboard|zorder|user_popup) ') {
            $issues += $line
        } elseif ($line -match ' mouse .* drift=([0-9.]+)' -and [double]$Matches[1] -gt 1.0) {
            $issues += $line
        }
    }
}

if (-not $standIn.HasExited) {
    Stop-Process -Id $standIn.Id -Force -ErrorAction SilentlyContinue
}

[pscustomobject]@{
    exit_code       = $exitCode
    sentinel_alerts = $issues.Count
    sentinel_issues = $issues
    front_before    = $frontBefore
    front_after     = $frontAfter
} | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $OutDir 'done.json') -Encoding UTF8
