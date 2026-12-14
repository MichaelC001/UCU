# A window as old .NET programs have them, with made-up stock: two boxes, a list that is
# filled anew after every change and once a second, and buttons, one of which asks for a
# reason in a window of its own. What it holds is in the file -State, as JSON, after every
# change.
param([string]$State)
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$rows = New-Object System.Collections.ArrayList
$form = New-Object Windows.Forms.Form -Property @{ Text = 'ucu form'; Width = 560; Height = 460; StartPosition = 'Manual'; Location = New-Object Drawing.Point(160, 160) }
function Place($control, $x, $y, $w, $h) { $control.SetBounds($x, $y, $w, $h); $form.Controls.Add($control); $control }
$name = Place (New-Object Windows.Forms.TextBox -Property @{ AccessibleName = 'Item name' }) 20 20 220 26
$amount = Place (New-Object Windows.Forms.TextBox -Property @{ AccessibleName = 'Amount' }) 260 20 120 26
$list = Place (New-Object Windows.Forms.ListView -Property @{ View = 'Details'; FullRowSelect = $true; MultiSelect = $false; HideSelection = $false; AccessibleName = 'Stock' }) 20 70 500 240
[void]$list.Columns.Add('Name', 300)
[void]$list.Columns.Add('Amount', 120)
$script:saves = 0
$script:idle = 0
$script:answers = 0
$script:reason = ''
function Write-State { [IO.File]::WriteAllText($State, (ConvertTo-Json -Compress @{ rows = @($rows | ForEach-Object { $_ }); saves = $script:saves; idle = $script:idle; answers = $script:answers; reason = $script:reason; name = $name.Text; amount = $amount.Text })) }
function Fill {
    $picked = if ($list.SelectedIndices.Count) { $list.SelectedIndices[0] } else { -1 }
    $list.BeginUpdate()
    $list.Items.Clear()
    foreach ($r in $rows) { $item = New-Object Windows.Forms.ListViewItem($r.Split('|')[0]); [void]$item.SubItems.Add($r.Split('|')[1]); [void]$list.Items.Add($item) }
    if ($picked -ge 0 -and $picked -lt $list.Items.Count) { $list.Items[$picked].Selected = $true }
    $list.EndUpdate()
}
$save = Place (New-Object Windows.Forms.Button -Property @{ Text = 'Save row' }) 20 330 140 34
$save.Add_Click({ [void]$rows.Add($name.Text + '|' + $amount.Text); $script:saves++; Fill; Write-State })
$drop = Place (New-Object Windows.Forms.Button -Property @{ Text = 'Delete picked' }) 180 330 140 34
$drop.Add_Click({ if ($list.SelectedIndices.Count) { $rows.RemoveAt($list.SelectedIndices[0]); $list.SelectedItems.Clear(); Fill; Write-State } })
$none = Place (New-Object Windows.Forms.Button -Property @{ Text = 'Nothing' }) 340 330 140 34
$none.Add_Click({ $script:idle++; Write-State })
function Ask {
    $question = New-Object Windows.Forms.Form -Property @{ Text = 'ucu question'; Width = 360; Height = 160; StartPosition = 'CenterParent'; FormBorderStyle = 'FixedDialog'; ShowInTaskbar = $false }
    $reason = New-Object Windows.Forms.TextBox -Property @{ AccessibleName = 'Reason' }
    $reason.SetBounds(20, 20, 300, 26)
    $ok = New-Object Windows.Forms.Button -Property @{ Text = 'OK'; DialogResult = 'OK' }
    $ok.SetBounds(20, 60, 100, 34)
    $question.Controls.AddRange(@($reason, $ok))
    $question.AcceptButton = $ok
    if ($question.ShowDialog($form) -eq 'OK') { $script:answers++; $script:reason = $reason.Text; Write-State }
}
$ask = Place (New-Object Windows.Forms.Button -Property @{ Text = 'Ask' }) 20 372 140 34
$ask.Add_Click({ [void]$form.BeginInvoke([Action]{ Ask }) })
$timer = New-Object Windows.Forms.Timer -Property @{ Interval = 1000 }
$timer.Add_Tick({ Fill })
$timer.Start()
$form.Add_Shown({ Write-State })
[void]$form.ShowDialog()
