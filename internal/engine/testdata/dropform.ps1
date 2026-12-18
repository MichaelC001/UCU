# A .NET Windows Forms drop & paste target window for cross-window drag and background
# clipboard file-paste tests. Accepts FileDrop and Text drag-and-drop and Ctrl+V file paste.
param([string]$State = "$env:TEMP\ucu-dropform.json", [int]$X = 760, [int]$Y = 80)

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

$data = [ordered]@{
    droppedFiles = @()
    droppedText  = ""
    pastedFiles  = @()
    enters       = 0
}
function Save-State {
    $data | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $State -Encoding UTF8
}

$form = New-Object System.Windows.Forms.Form
$form.Text = "ucu drop target"
$form.StartPosition = [System.Windows.Forms.FormStartPosition]::Manual
$form.Location = New-Object System.Drawing.Point($X, $Y)
$form.Size = New-Object System.Drawing.Size(440, 340)
$form.KeyPreview = $true

$panel = New-Object System.Windows.Forms.Panel
$panel.Name = "DropZone"
$panel.AccessibleName = "Drop zone"
$panel.Dock = [System.Windows.Forms.DockStyle]::Fill
$panel.BackColor = [System.Drawing.Color]::FromArgb(220, 235, 255)
$panel.AllowDrop = $true

$label = New-Object System.Windows.Forms.Label
$label.Name = "DropStatus"
$label.AccessibleName = "Drop status"
$label.Text = "Drop here"
$label.AutoSize = $false
$label.Dock = [System.Windows.Forms.DockStyle]::Fill
$label.TextAlign = [System.Drawing.ContentAlignment]::MiddleCenter
$label.Font = New-Object System.Drawing.Font("Segoe UI", 12)
$label.AllowDrop = $true

$onEnter = {
    param($s, $e)
    $data.enters++
    if ($e.Data.GetDataPresent([System.Windows.Forms.DataFormats]::FileDrop) -or
        $e.Data.GetDataPresent([System.Windows.Forms.DataFormats]::UnicodeText)) {
        $e.Effect = [System.Windows.Forms.DragDropEffects]::Copy
    } else {
        $e.Effect = [System.Windows.Forms.DragDropEffects]::None
    }
    Save-State
}

$onDrop = {
    param($s, $e)
    if ($e.Data.GetDataPresent([System.Windows.Forms.DataFormats]::FileDrop)) {
        $files = @($e.Data.GetData([System.Windows.Forms.DataFormats]::FileDrop))
        $data.droppedFiles = $files
        $names = ($files | ForEach-Object { [System.IO.Path]::GetFileName($_) }) -join ", "
        $label.Text = "Dropped: $names"
        $label.AccessibleName = $label.Text
        Save-State
    } elseif ($e.Data.GetDataPresent([System.Windows.Forms.DataFormats]::UnicodeText)) {
        $txt = [string]$e.Data.GetData([System.Windows.Forms.DataFormats]::UnicodeText)
        $data.droppedText = $txt
        $label.Text = "Dropped: $txt"
        $label.AccessibleName = $label.Text
        Save-State
    }
}

$panel.Add_DragEnter($onEnter)
$panel.Add_DragDrop($onDrop)
$label.Add_DragEnter($onEnter)
$label.Add_DragDrop($onDrop)

$form.Add_KeyDown({
    param($s, $e)
    if ($e.Control -and $e.KeyCode -eq [System.Windows.Forms.Keys]::V) {
        if ([System.Windows.Forms.Clipboard]::ContainsFileDropList()) {
            $list = [System.Windows.Forms.Clipboard]::GetFileDropList()
            $files = @()
            foreach ($f in $list) { $files += [string]$f }
            $data.pastedFiles = $files
            $names = ($files | ForEach-Object { [System.IO.Path]::GetFileName($_) }) -join ", "
            $label.Text = "Pasted: $names"
            $label.AccessibleName = $label.Text
            Save-State
        }
        $e.Handled = $true
    }
})

$panel.Controls.Add($label)
$form.Controls.Add($panel)
$form.Add_Shown({ Save-State })

[void]$form.ShowDialog()
