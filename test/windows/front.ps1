# Prints what a background test must leave as it was: the foreground window, its Z-order
# neighbors above it, the pointer position, clipboard sequence number, modifier keys held,
# and how long the user has been idle. Read-only.
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File front.ps1
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type @"
using System;
using System.Runtime.InteropServices;
using System.Text;
public static class UcuFront {
    [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X; public int Y; }
    [StructLayout(LayoutKind.Sequential)] public struct LASTINPUTINFO { public uint cbSize; public uint dwTime; }
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr h, StringBuilder s, int n);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
    [DllImport("user32.dll")] public static extern bool GetCursorPos(out POINT p);
    [DllImport("user32.dll")] public static extern short GetAsyncKeyState(int vk);
    [DllImport("user32.dll")] public static extern bool GetLastInputInfo(ref LASTINPUTINFO i);
    [DllImport("user32.dll")] public static extern uint GetClipboardSequenceNumber();
}
"@
[void][UcuFront]::SetProcessDPIAware()
$h = [UcuFront]::GetForegroundWindow()
$sb = New-Object System.Text.StringBuilder 512
[void][UcuFront]::GetWindowText($h, $sb, 512)
$fgPid = 0
[void][UcuFront]::GetWindowThreadProcessId($h, [ref]$fgPid)
$proc = (Get-Process -Id $fgPid -ErrorAction SilentlyContinue).ProcessName
$p = New-Object UcuFront+POINT
[void][UcuFront]::GetCursorPos([ref]$p)
$held = @()
foreach ($k in @(@{n='shift';v=0x10}, @{n='ctrl';v=0x11}, @{n='alt';v=0x12}, @{n='win';v=0x5B})) {
    if ([UcuFront]::GetAsyncKeyState($k.v) -band 0x8000) { $held += $k.n }
}
$li = New-Object UcuFront+LASTINPUTINFO
$li.cbSize = 8
[void][UcuFront]::GetLastInputInfo([ref]$li)
$idle = ([Environment]::TickCount - $li.dwTime) / 1000
$clipSeq = [UcuFront]::GetClipboardSequenceNumber()
[pscustomobject]@{
    foreground    = "$($sb.ToString()) [$proc, pid $fgPid, hwnd $h]"
    pointer       = "$($p.X),$($p.Y)"
    clipboard_seq = $clipSeq
    held          = ($held -join ',')
    idle_s        = [math]::Round($idle, 1)
} | ConvertTo-Json -Compress
