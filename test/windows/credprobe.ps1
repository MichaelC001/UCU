# Opens the Windows credential prompt and says what another program can see of it and do to it:
# its window and process, its integrity level, its elements, and whether the password box
# takes a value. The prompt is cancelled at the end; what it is given is made up and never
# checked against anything. It takes the front, so run it only while the user is away.
#
# -Wait leaves the prompt for another program to answer (ucu requests) and prints what it was
# given; -User fills in an account name, without which UCU offers only to refuse.
param([int]$Seconds = 20, [string]$User = '', [switch]$Wait)

Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
Add-Type @'
using System;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
public static class Cred {
  [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
  struct Info { public int size; public IntPtr parent; public string message, caption; public IntPtr banner; }
  [DllImport("credui.dll", CharSet = CharSet.Unicode)]
  static extern int CredUIPromptForWindowsCredentialsW(ref Info info, int err, ref uint package, IntPtr inAuth, uint inSize,
    out IntPtr outAuth, out uint outSize, ref bool save, uint flags);
  [DllImport("ole32.dll")] static extern void CoTaskMemFree(IntPtr p);
  [DllImport("credui.dll", CharSet = CharSet.Unicode, SetLastError = true)]
  static extern bool CredPackAuthenticationBufferW(uint flags, string user, string password, IntPtr buf, ref uint size);
  [DllImport("credui.dll", CharSet = CharSet.Unicode, SetLastError = true)]
  static extern bool CredUnPackAuthenticationBufferW(uint flags, IntPtr buf, uint size, StringBuilder user, ref int nUser,
    StringBuilder domain, ref int nDomain, StringBuilder password, ref int nPassword);
  public static volatile int Result = -1;
  public static string Given = "";
  public static void Ask(string user) {
    var t = new Thread(() => {
      var i = new Info(); i.size = Marshal.SizeOf(typeof(Info));
      i.caption = "UCU probe"; i.message = "Made-up prompt. It closes by itself.";
      uint pkg = 0, n, inSize = 0; IntPtr o, inBuf = IntPtr.Zero; bool save = false;
      if (user != "") { // 4: CRED_PACK_GENERIC_CREDENTIALS
        CredPackAuthenticationBufferW(4, user, "", IntPtr.Zero, ref inSize);
        inBuf = Marshal.AllocHGlobal((int)inSize);
        CredPackAuthenticationBufferW(4, user, "", inBuf, ref inSize);
      }
      int r = CredUIPromptForWindowsCredentialsW(ref i, 0, ref pkg, inBuf, inSize, out o, out n, ref save, 1); // CREDUIWIN_GENERIC
      if (o != IntPtr.Zero) {
        int a = 256, b = 256, c = 256;
        var su = new StringBuilder(256); var sd = new StringBuilder(256); var sp = new StringBuilder(256);
        if (CredUnPackAuthenticationBufferW(0, o, n, su, ref a, sd, ref b, sp, ref c)) Given = "account '" + su + "' password '" + sp + "'";
        CoTaskMemFree(o);
      }
      Result = r; // 1223: cancelled
    });
    t.SetApartmentState(ApartmentState.STA); t.IsBackground = true; t.Start();
  }
  public delegate bool EnumProc(IntPtr h, IntPtr l);
  [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc f, IntPtr l);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
  [DllImport("kernel32.dll")] static extern IntPtr OpenProcess(uint a, bool i, uint pid);
  [DllImport("kernel32.dll")] static extern bool CloseHandle(IntPtr h);
  [DllImport("advapi32.dll")] static extern bool OpenProcessToken(IntPtr p, uint a, out IntPtr t);
  [DllImport("advapi32.dll")] static extern bool GetTokenInformation(IntPtr t, int c, IntPtr b, int n, out int r);
  [DllImport("advapi32.dll")] static extern IntPtr GetSidSubAuthority(IntPtr sid, uint i);
  public static string Integrity(uint pid) {
    IntPtr p = OpenProcess(0x1000, false, pid), t;
    if (p == IntPtr.Zero) return "process not readable";
    try {
      if (!OpenProcessToken(p, 8, out t)) return "token not readable";
      IntPtr b = Marshal.AllocHGlobal(256); int n;
      try { return GetTokenInformation(t, 25, b, 256, out n) ? "0x" + Marshal.ReadInt32(GetSidSubAuthority(Marshal.ReadIntPtr(b), 0)).ToString("x") : "unknown"; }
      finally { Marshal.FreeHGlobal(b); CloseHandle(t); }
    } finally { CloseHandle(p); }
  }
}
'@

$before = New-Object 'System.Collections.Generic.HashSet[IntPtr]'
[void][Cred]::EnumWindows({ param($h, $l) if ([Cred]::IsWindowVisible($h)) { [void]$before.Add($h) }; $true }, [IntPtr]::Zero)
[Cred]::Ask($User)
if ($Wait) {
  $until = (Get-Date).AddSeconds($Seconds)
  while ([Cred]::Result -eq -1 -and (Get-Date) -lt $until) { Start-Sleep -Milliseconds 200 }
  "result $([Cred]::Result) (0 answered, 1223 cancelled, -1 still open) $([Cred]::Given)"
  exit
}
$dialog = [IntPtr]::Zero
$until = (Get-Date).AddSeconds($Seconds)
while ($dialog -eq [IntPtr]::Zero -and (Get-Date) -lt $until) {
  Start-Sleep -Milliseconds 300
  [void][Cred]::EnumWindows({ param($h, $l)
      if ([Cred]::IsWindowVisible($h) -and -not $before.Contains($h)) {
        $c = New-Object Text.StringBuilder 128; [void][Cred]::GetClassName($h, $c, 128)
        if ("$c" -match 'Credential|#32770') { $script:dialog = $h }
      }
      $true }, [IntPtr]::Zero)
}
if ($dialog -eq [IntPtr]::Zero) { "no credential window appeared (result $([Cred]::Result))"; exit 1 }
Start-Sleep -Seconds 1
$cls = New-Object Text.StringBuilder 128; [void][Cred]::GetClassName($dialog, $cls, 128)
[uint32]$id = 0; [void][Cred]::GetWindowThreadProcessId($dialog, [ref]$id)
"window $dialog class '$cls' process $((Get-Process -Id $id).ProcessName) ($id) integrity $([Cred]::Integrity($id)); ours $([Cred]::Integrity($PID)); in front: $([Cred]::GetForegroundWindow() -eq $dialog)"

$root = [Windows.Automation.AutomationElement]::FromHandle($dialog)
$password = $null; $cancel = $null
foreach ($e in $root.FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition)) {
  $c = $e.Current
  $patterns = ($e.GetSupportedPatterns() | ForEach-Object { $_.ProgrammaticName -replace 'PatternIdentifiers.Pattern', '' }) -join ','
  # Only the names of controls and the made-up texts: the prompt offers the user's accounts too.
  $name = if ($c.ControlType.ProgrammaticName -match 'ListItem|Edit') { '(hidden)' } else { $c.Name }
  "  $($c.ControlType.ProgrammaticName) id='$($c.AutomationId)' name='$name' password=$($c.IsPassword) enabled=$($c.IsEnabled) [$patterns]"
  if ($c.IsPassword) { $password = $e }
  if ($c.AutomationId -match 'Cancel|SecondaryButton') { $cancel = $e }
}
if ($password) {
  try {
    $password.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue('made-up-1')
    "password box: took a value without focus"
  } catch { "password box: refused a value: $($_.Exception.InnerException.Message) $($_.Exception.Message)" }
} else { "no password box found" }
if ($cancel) {
  try { $cancel.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke(); "cancel: invoked" } catch { "cancel: refused: $($_.Exception.Message)" }
} else { "no cancel button found: close the prompt by hand" }
Start-Sleep -Seconds 1
"result $([Cred]::Result) (1223 is cancelled)"
