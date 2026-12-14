# Copies one window's rectangle off the screen into a PNG, as the user sees it, with the
# agent cursor and anything covering the window. For checking the cursor on a test window:
# copy only windows that hold made-up content. Read-only apart from the PNG.
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File region.ps1 -Process fixture -Out C:\path\shot.png
# -Process takes the program's name without .exe (its main window); -Title an exact title.
# Titles that are not ASCII arrive garbled when passed from WSL: use -Process there.
param([string]$Title, [string]$Process, [Parameter(Mandatory)][string]$Out, [int]$Margin = 0)
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Drawing
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class UcuRegion {
    [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string cls, string title);
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
    [DllImport("dwmapi.dll")] public static extern int DwmGetWindowAttribute(IntPtr h, int a, out RECT r, int n);
}
"@
[UcuRegion]::SetProcessDPIAware() | Out-Null
if ($Process) {
    $p = Get-Process -Name $Process -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne [IntPtr]::Zero } | Select-Object -First 1
    $h = if ($p) { $p.MainWindowHandle } else { [IntPtr]::Zero }
} elseif ($Title) {
    $h = [UcuRegion]::FindWindow([NullString]::Value, $Title) # $null would arrive as ""
} else { Write-Error "give -Process or -Title"; exit 1 }
if ($h -eq [IntPtr]::Zero) { Write-Error "no window for $Process$Title"; exit 1 }
$r = New-Object UcuRegion+RECT
[UcuRegion]::DwmGetWindowAttribute($h, 9, [ref]$r, 16) | Out-Null # extended frame bounds
$x, $y = ($r.L - $Margin), ($r.T - $Margin)
$w, $hgt = ($r.R - $r.L + 2 * $Margin), ($r.B - $r.T + 2 * $Margin)
$bmp = New-Object System.Drawing.Bitmap $w, $hgt
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.CopyFromScreen($x, $y, 0, 0, $bmp.Size)
$bmp.Save($Out, [System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose(); $bmp.Dispose()
Write-Output "$Out ($w x $hgt at $x,$y)"
