# Read-only zero-disturbance sentinel for Windows: polls every 2 ms for foreground window
# changes, real pointer drift (>1 px in strict mode), clipboard sequence number changes,
# Z-order window raises above the foreground window, and unexpected popup windows on the
# foreground process. No window titles are printed.
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File fgwatch.ps1 -Seconds 120 [-StopFile <path>] [-OutFile <path>]
param(
    [int]$Seconds = 120,
    [string]$StopFile = '',
    [string]$OutFile = ''
)
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -TypeDefinition @"
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;

public static class FgWatch {
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X; public int Y; }
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
  delegate bool EnumWindowsProc(IntPtr h, IntPtr l);

  [DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetClassName(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll")] static extern bool GetCursorPos(out POINT p);
  [DllImport("user32.dll")] static extern uint GetClipboardSequenceNumber();
  [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] static extern IntPtr GetWindow(IntPtr h, uint cmd);
  [DllImport("user32.dll")] static extern bool EnumWindows(EnumWindowsProc cb, IntPtr l);
  [DllImport("user32.dll")] static extern long GetWindowLongPtrW(IntPtr h, int idx);
  [DllImport("user32.dll")] static extern bool SetProcessDPIAware();
  [DllImport("winmm.dll")] static extern uint timeBeginPeriod(uint p);
  [DllImport("winmm.dll")] static extern uint timeEndPeriod(uint p);

  const uint GW_HWNDPREV = 3;
  const int GWL_EXSTYLE = -20;
  const long WS_EX_TOPMOST = 0x00000008;
  const long WS_EX_TOOLWINDOW = 0x00000080;

  static StreamWriter writer;
  static void Emit(string line) {
    Console.WriteLine(line);
    if (writer != null) { writer.WriteLine(line); writer.Flush(); }
  }
  static string Describe(IntPtr h) {
    var c = new StringBuilder(256); GetClassName(h, c, 256);
    uint pid; GetWindowThreadProcessId(h, out pid);
    string name = "";
    try { if (pid != 0) name = Process.GetProcessById((int)pid).ProcessName; } catch {}
    return string.Format("0x{0:X} [{1}] pid {2} {3}", h.ToInt64(), c, pid, name);
  }
  static HashSet<long> VisibleProcessWindows(uint pid) {
    var set = new HashSet<long>();
    if (pid == 0) return set;
    EnumWindows((h, l) => {
      if (!IsWindowVisible(h)) return true;
      uint p; GetWindowThreadProcessId(h, out p);
      if (p != pid) return true;
      RECT r;
      if (GetWindowRect(h, out r) && (r.Right - r.Left) >= 40 && (r.Bottom - r.Top) >= 40) set.Add(h.ToInt64());
      return true;
    }, IntPtr.Zero);
    return set;
  }
  static HashSet<long> NormalWindowsAbove(IntPtr fg, uint fgPid) {
    var set = new HashSet<long>();
    if (fg == IntPtr.Zero) return set;
    IntPtr cur = GetWindow(fg, GW_HWNDPREV);
    int steps = 0;
    while (cur != IntPtr.Zero && steps++ < 256) {
      if (IsWindowVisible(cur)) {
        long ex = GetWindowLongPtrW(cur, GWL_EXSTYLE);
        if ((ex & (WS_EX_TOPMOST | WS_EX_TOOLWINDOW)) == 0) {
          uint p; GetWindowThreadProcessId(cur, out p);
          RECT r;
          if (p != fgPid && GetWindowRect(cur, out r) && (r.Right - r.Left) >= 40 && (r.Bottom - r.Top) >= 40) {
            set.Add(cur.ToInt64());
          }
        }
      }
      cur = GetWindow(cur, GW_HWNDPREV);
    }
    return set;
  }
  public static void Run(int seconds, string stopFile, string outFile) {
    SetProcessDPIAware();
    if (!string.IsNullOrEmpty(outFile)) writer = new StreamWriter(outFile, false, Encoding.UTF8);
    timeBeginPeriod(1);
    try {
      IntPtr last = GetForegroundWindow();
      uint fgPid = 0; GetWindowThreadProcessId(last, out fgPid);
      POINT startPt; GetCursorPos(out startPt);
      POINT lastPt = startPt;
      uint lastClip = GetClipboardSequenceNumber();
      var knownFgWins = VisibleProcessWindows(fgPid);
      var knownAbove = NormalWindowsAbove(last, fgPid);
      Emit(string.Format("{0:HH:mm:ss.fff} start {1} ptr={2},{3} clip={4}", DateTime.Now, Describe(last), startPt.X, startPt.Y, lastClip));

      var end = DateTime.Now.AddSeconds(seconds);
      int tick = 0;
      while (DateTime.Now < end) {
        if (!string.IsNullOrEmpty(stopFile) && File.Exists(stopFile)) break;
        IntPtr h = GetForegroundWindow();
        if (h != last) {
          Emit(string.Format("{0:HH:mm:ss.fff} front {1}", DateTime.Now, Describe(h)));
          last = h;
          GetWindowThreadProcessId(last, out fgPid);
          knownFgWins = VisibleProcessWindows(fgPid);
          knownAbove = NormalWindowsAbove(last, fgPid);
        }
        POINT pt;
        if (GetCursorPos(out pt) && (pt.X != lastPt.X || pt.Y != lastPt.Y)) {
          double drift = Math.Sqrt(Math.Pow(pt.X - startPt.X, 2) + Math.Pow(pt.Y - startPt.Y, 2));
          Emit(string.Format("{0:HH:mm:ss.fff} mouse {1},{2} drift={3:F1}", DateTime.Now, pt.X, pt.Y, drift));
          lastPt = pt;
        }
        if ((tick++ % 25) == 0) {
          uint clip = GetClipboardSequenceNumber();
          if (clip != lastClip) {
            Emit(string.Format("{0:HH:mm:ss.fff} clipboard seq={1}", DateTime.Now, clip));
            lastClip = clip;
          }
          var nowWins = VisibleProcessWindows(fgPid);
          foreach (var w in nowWins) {
            if (!knownFgWins.Contains(w)) {
              Emit(string.Format("{0:HH:mm:ss.fff} user_popup {1}", DateTime.Now, Describe(new IntPtr(w))));
            }
          }
          knownFgWins = nowWins;
          var nowAbove = NormalWindowsAbove(last, fgPid);
          foreach (var w in nowAbove) {
            if (!knownAbove.Contains(w)) {
              Emit(string.Format("{0:HH:mm:ss.fff} zorder {1}", DateTime.Now, Describe(new IntPtr(w))));
            }
          }
          knownAbove = nowAbove;
        }
        System.Threading.Thread.Sleep(2);
      }
      Emit(string.Format("{0:HH:mm:ss.fff} end {1}", DateTime.Now, Describe(last)));
    } finally {
      timeEndPeriod(1);
      if (writer != null) writer.Dispose();
    }
  }
}
"@
[FgWatch]::Run($Seconds, $StopFile, $OutFile)
