# A window with two tabs, each a text box of its own in the same place. "New tab" shows the
# second and leaves the keyboard focus in the first, as Notepad on Windows 11 did behind the
# user: -Way hidden hides the first, covered lays the second over it, gone has no second,
# unfocused hides the first and takes the focus out of the window. "Focus back" puts the
# focus there again. What the boxes hold is in the file -State.
param([string]$State, [string]$Way = 'hidden')
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
Add-Type -Namespace Ucu -Name Win -MemberDefinition '
[DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int w, int t, uint flags);
[DllImport("user32.dll")] public static extern IntPtr SetFocus(IntPtr h);'
$form = New-Object Windows.Forms.Form -Property @{ Text = 'ucu tabs'; Width = 520; Height = 320; StartPosition = 'Manual'; Location = New-Object Drawing.Point(200, 200) }
function Tab($label, $text) {
    $panel = New-Object Windows.Forms.Panel
    $panel.SetBounds(20, 60, 460, 200)
    $box = New-Object Windows.Forms.TextBox -Property @{ AccessibleName = $label; Text = $text; Multiline = $true }
    $box.SetBounds(0, 0, 460, 200)
    $box.Add_KeyDown({ param($from, $e) if ($e.Control -and $e.KeyCode -eq 'A') { $from.SelectAll(); $e.SuppressKeyPress = $true } })
    $box.Add_TextChanged({ Write-State })
    $panel.Controls.Add($box)
    $form.Controls.Add($panel)
    $box
}
function Write-State { [IO.File]::WriteAllText($State, (ConvertTo-Json -Compress @{ first = $first.Text; second = "$($second.Text)" })) }
$first = Tab 'First text' "the user's own text"
if ($Way -ne 'gone') { $second = Tab 'Second text' '' }
$keep = 0x13 # neither moved, sized nor activated
function Back { [void][Ucu.Win]::SetFocus($(if ($Way -eq 'unfocused') { [IntPtr]::Zero } else { $first.Handle })); Write-State }
$new = New-Object Windows.Forms.Button -Property @{ Text = 'New tab' }
$new.SetBounds(20, 14, 120, 32)
$new.Add_Click({ [void]$form.BeginInvoke([Action]{
    if ($Way -eq 'covered') { [void][Ucu.Win]::SetWindowPos($second.Parent.Handle, [IntPtr]::Zero, 0, 0, 0, 0, $keep) }
    else { [void][Ucu.Win]::SetWindowPos($first.Parent.Handle, [IntPtr]::Zero, 0, 0, 0, 0, $keep -bor 0x84) } # hidden, its order kept
    Back
}) })
$back = New-Object Windows.Forms.Button -Property @{ Text = 'Focus back' }
$back.SetBounds(160, 14, 120, 32)
$back.Add_Click({ [void]$form.BeginInvoke([Action]{ Back }) })
$form.Controls.AddRange(@($new, $back))
$form.Add_Shown({ $first.Select($first.TextLength, 0); [void]$first.Focus(); Write-State })
[void]$form.ShowDialog()
