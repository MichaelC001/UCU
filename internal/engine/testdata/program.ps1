# A .NET window to fill in with a program (run_script), with made-up stock: a new row comes a
# moment after "Add". What it holds is in the file -State, as JSON, after every change.
param([string]$State, [switch]$DrawnMenu, [switch]$Themed)
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
if ($Themed) { [Windows.Forms.Application]::EnableVisualStyles() }
$form = New-Object Windows.Forms.Form -Property @{ Text = 'ucu program'; Width = 620; Height = 640; StartPosition = 'Manual'; Location = New-Object Drawing.Point(200, 120) }
function Place($control, $x, $y, $w, $h) { $control.SetBounds($x, $y, $w, $h); $form.Controls.Add($control); $control }
$name = Place (New-Object Windows.Forms.TextBox -Property @{ AccessibleName = 'Item' }) 20 20 200 26
$unit = Place (New-Object Windows.Forms.ComboBox -Property @{ AccessibleName = 'Unit'; DropDownStyle = 'DropDownList' }) 240 20 120 26
[void]$unit.Items.AddRange(@('box', 'bag', 'jar'))
$unit.SelectedIndex = 0
$organic = Place (New-Object Windows.Forms.CheckBox -Property @{ Text = 'Organic' }) 380 20 120 26
$secret = Place (New-Object Windows.Forms.TextBox -Property @{ AccessibleName = 'PIN'; UseSystemPasswordChar = $true; Text = 'old' }) 20 60 200 26
$shelf = Place (New-Object Windows.Forms.TrackBar -Property @{ AccessibleName = 'Shelf'; Minimum = 0; Maximum = 10 }) 240 60 240 40
$add = Place (New-Object Windows.Forms.Button -Property @{ Text = 'Add' }) 20 110 120 34
$count = Place (New-Object Windows.Forms.Label -Property @{ Text = '0 items' }) 160 116 160 26
$list = Place (New-Object Windows.Forms.ListView -Property @{ View = 'Details'; FullRowSelect = $true; MultiSelect = $true; HideSelection = $false; AccessibleName = 'Stock' }) 20 160 560 220
foreach ($c in 'Name', 'Unit', 'Organic') { [void]$list.Columns.Add($c, 160) }
$prices = Place (New-Object Windows.Forms.DataGridView -Property @{ AccessibleName = 'Prices'; ReadOnly = $true; AllowUserToAddRows = $false }) 20 400 560 130
foreach ($c in 'Article', 'Price') { [void]$prices.Columns.Add($c, $c) }
[void]$prices.Rows.Add('Salt', '3')
[void]$prices.Rows.Add('Pepper', '5')
$script:rows = @(); $script:menu = 0; $script:asked = 0; $script:answers = @()
function Write-State {
    $picked = @($list.SelectedItems | ForEach-Object { $_.Text })
    [IO.File]::WriteAllText($State, (ConvertTo-Json -Compress @{ rows = $script:rows; picked = $picked; menu = $script:menu; pin = $secret.Text; item = $name.Text; shelf = $shelf.Value; asked = $script:asked; answers = $script:answers }))
}
$timer = New-Object Windows.Forms.Timer -Property @{ Interval = 400 }
$timer.Add_Tick({
    $timer.Stop()
    $item = New-Object Windows.Forms.ListViewItem($name.Text)
    [void]$item.SubItems.Add([string]$unit.SelectedItem)
    [void]$item.SubItems.Add($(if ($organic.Checked) { 'yes' } else { 'no' }))
    [void]$list.Items.Add($item)
    $script:rows += ($item.SubItems | ForEach-Object { $_.Text }) -join '|'
    $count.Text = "$($list.Items.Count) items"
    Write-State
})
$add.Add_Click({ $timer.Start() })
$list.Add_SelectedIndexChanged({ Write-State })
$secret.Add_TextChanged({ Write-State })
$name.Add_TextChanged({ Write-State })
$shelf.Add_ValueChanged({ Write-State })
function Ask {
    $script:asked++; Write-State
    $script:answers += [string][Windows.Forms.MessageBox]::Show($form, 'Made-up question', 'ucu message', 'OKCancel'); Write-State
}
$ask = Place (New-Object Windows.Forms.Button -Property @{ Text = 'Ask' }) 340 110 100 34
$ask.Add_Click({ Ask })
$closed = Place (New-Object Windows.Forms.TextBox -Property @{ AccessibleName = 'Closed'; Enabled = $false }) 460 112 120 26
$bar = New-Object Windows.Forms.ToolStrip -Property @{ Dock = 'Bottom' }
$tool = $bar.Items.Add('Ask from the bar')
$tool.Add_Click({ Ask })
$form.Controls.Add($bar)
$link = Place (New-Object Windows.Forms.LinkLabel -Property @{ Text = 'Ask by a link' }) 490 62 100 20
$link.Add_LinkClicked({ Ask })
$tick = Place (New-Object Windows.Forms.CheckBox -Property @{ Text = 'Ask when ticked' }) 490 84 110 24
$tick.Add_CheckedChanged({ Ask })
if ($DrawnMenu) {
    $menu = New-Object Windows.Forms.MenuStrip -Property @{ Dock = 'Bottom' }
    $tools = $menu.Items.Add('Tools')
    $fromMenu = $tools.DropDownItems.Add('Ask from a menu')
    $fromMenu.Add_Click({ Ask })
    $form.Controls.Add($menu)
}
$stock = New-Object Windows.Forms.MenuItem('Stock')
$recount = New-Object Windows.Forms.MenuItem('Count again')
$recount.Add_Click({ $script:menu++; Write-State })
[void]$stock.MenuItems.Add($recount)
if (-not $DrawnMenu) {
    $form.Menu = New-Object Windows.Forms.MainMenu
    [void]$form.Menu.MenuItems.Add($stock)
}
$form.Add_Shown({ Write-State })
[void]$form.ShowDialog()
