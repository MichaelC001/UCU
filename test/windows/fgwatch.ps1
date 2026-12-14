# Read-only: polls the foreground window every 2 ms for the given seconds and prints each
# change, to the millisecond: window, class, process id and name. No window titles. The
# system's foreground events came tens of milliseconds late and out of order (2026-12-12),
# so this polls.
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File fgwatch.ps1 -Seconds 120
param([int]$Seconds = 120)
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -TypeDefinition @"
using System;
using System.Text;
using System.Diagnostics;
using System.Runtime.InteropServices;
public static class FgWatch {
  [DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetClassName(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("winmm.dll")] static extern uint timeBeginPeriod(uint p);
  [DllImport("winmm.dll")] static extern uint timeEndPeriod(uint p);
  static void Print(string what, IntPtr h) {
    var c = new StringBuilder(256); GetClassName(h, c, 256);
    uint pid; GetWindowThreadProcessId(h, out pid);
    string name = "";
    try { if (pid != 0) name = Process.GetProcessById((int)pid).ProcessName; } catch {}
    Console.WriteLine("{0:HH:mm:ss.fff} {1} 0x{2:X} [{3}] pid {4} {5}", DateTime.Now, what, h.ToInt64(), c, pid, name);
  }
  public static void Run(int seconds) {
    timeBeginPeriod(1);
    IntPtr last = GetForegroundWindow();
    Print("start", last);
    var end = DateTime.Now.AddSeconds(seconds);
    while (DateTime.Now < end) {
      IntPtr h = GetForegroundWindow();
      if (h != last) { Print("front", h); last = h; }
      System.Threading.Thread.Sleep(1);
    }
    Print("end", last);
    timeEndPeriod(1);
  }
}
"@
[FgWatch]::Run($Seconds)
