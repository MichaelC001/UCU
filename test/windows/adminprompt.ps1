# Turns Windows' administrator prompt to its default (ask, on the secure desktop) for a while
# on a PC where it is off, then puts the two settings back. Run it elevated, in a window of
# its own: once the prompt is on, nothing else can put them back without someone clicking.
# A task run by SYSTEM restores them too, some minutes later or at the next start, should
# this process end early; it is tried out before anything changes.
#
#   adminprompt.ps1 -Minutes 20 [-Ordinary]   # -Ordinary: ask in a window, not on the secure desktop
#   New-Item $env:TEMP\ucu-prompt.stop        # ends it early
param([double]$Minutes = 20, [switch]$Ordinary, [string]$Log = "$env:TEMP\ucu-prompt.log")
$ErrorActionPreference = 'Stop'
$key = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System'
$regKey = 'HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System'
$stop = "$env:TEMP\ucu-prompt.stop"
$task = 'UCU-restore-admin-prompt'

function Say($text) { $line = (Get-Date -Format 'HH:mm:ss') + ' ' + $text; Write-Host $line; Add-Content -Path $Log -Value $line -Encoding UTF8 }
function Now { $p = Get-ItemProperty $key; "EnableLUA=$($p.EnableLUA) ConsentPromptBehaviorAdmin=$($p.ConsentPromptBehaviorAdmin) PromptOnSecureDesktop=$($p.PromptOnSecureDesktop)" }

$me = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { Say 'not elevated; nothing changed'; exit 1 }
Remove-Item $stop -ErrorAction SilentlyContinue
$was = Now
$ask = (Get-ItemProperty $key).ConsentPromptBehaviorAdmin
$secure = (Get-ItemProperty $key).PromptOnSecureDesktop
if ($null -eq $ask -or $null -eq $secure) { Say "a setting is missing ($was); nothing changed"; exit 1 }
Say "before: $was"

# The fallback, tried while it changes nothing.
$undo = "/c reg add $regKey /v ConsentPromptBehaviorAdmin /t REG_DWORD /d $ask /f && reg add $regKey /v PromptOnSecureDesktop /t REG_DWORD /d $secure /f"
$when = @((New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes($Minutes + 3)), (New-ScheduledTaskTrigger -AtStartup))
Register-ScheduledTask -TaskName $task -Force -User 'SYSTEM' -RunLevel Highest -Trigger $when `
    -Action (New-ScheduledTaskAction -Execute 'cmd.exe' -Argument $undo) `
    -Settings (New-ScheduledTaskSettingsSet -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries) | Out-Null
try {
    Start-ScheduledTask -TaskName $task
    $deadline = (Get-Date).AddSeconds(20)
    do { Start-Sleep -Milliseconds 500; $info = Get-ScheduledTaskInfo -TaskName $task } while (($info.LastTaskResult -ne 0 -or (Get-ScheduledTask -TaskName $task).State -eq 'Running') -and (Get-Date) -lt $deadline)
    if ($info.LastTaskResult -ne 0 -or (Now) -ne $was) { throw "the restoring task does not work (result $($info.LastTaskResult), $(Now))" }
    Say 'the restoring task works'

    Set-ItemProperty $key ConsentPromptBehaviorAdmin 5 -Type DWord
    Set-ItemProperty $key PromptOnSecureDesktop $(if ($Ordinary) { 0 } else { 1 }) -Type DWord
    Say "on for $Minutes min: $(Now)"
    $end = (Get-Date).AddMinutes($Minutes)
    while ((Get-Date) -lt $end -and -not (Test-Path $stop)) { Start-Sleep -Milliseconds 500 }
} finally {
    Set-ItemProperty $key ConsentPromptBehaviorAdmin $ask -Type DWord
    Set-ItemProperty $key PromptOnSecureDesktop $secure -Type DWord
    $after = Now
    Say "after: $after"
    if ($after -eq $was) {
        Unregister-ScheduledTask -TaskName $task -Confirm:$false
        Remove-Item $stop -ErrorAction SilentlyContinue
        Say 'as before; the restoring task is removed'
    } else { Say 'NOT AS BEFORE; the restoring task stays' }
}
