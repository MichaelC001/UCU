# A WPF window to fill in with a program (run_script): its drop-down list and its table are
# made of objects, which name themselves by their type. -State as in program.ps1.
param([string]$State)
Add-Type -AssemblyName PresentationFramework, PresentationCore, WindowsBase
Add-Type 'namespace Shop { public class Article { public string Name { get; set; } public string Unit { get; set; } } }'
function Article($n, $u) { New-Object Shop.Article -Property @{ Name = $n; Unit = $u } }
[xml]$xaml = @'
<Window xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation" xmlns:x="http://schemas.microsoft.com/winfx/2006/xaml"
    Title="ucu wpf" Width="480" Height="460" Left="260" Top="160" WindowStartupLocation="Manual">
  <StackPanel Margin="16">
    <TextBox x:Name="Item" AutomationProperties.Name="Item" Margin="4"/>
    <ComboBox x:Name="Kind" AutomationProperties.Name="Kind" DisplayMemberPath="Name" SelectedIndex="0" Margin="4"/>
    <CheckBox x:Name="Organic" Content="Organic" Margin="4"/>
    <Slider x:Name="Shelf" AutomationProperties.Name="Shelf" Minimum="0" Maximum="10" Margin="4"/>
    <Button x:Name="Add" Content="Add" Margin="4"/>
    <ListView x:Name="Stock" AutomationProperties.Name="Stock" Height="180" Margin="4"><ListView.View><GridView>
      <GridViewColumn Header="Name" Width="160" DisplayMemberBinding="{Binding Name}"/>
      <GridViewColumn Header="Unit" Width="160" DisplayMemberBinding="{Binding Unit}"/>
    </GridView></ListView.View></ListView>
  </StackPanel>
</Window>
'@
$w = [Windows.Markup.XamlReader]::Load((New-Object Xml.XmlNodeReader $xaml))
$item, $kind, $organic, $shelf, $add, $stock = 'Item', 'Kind', 'Organic', 'Shelf', 'Add', 'Stock' | ForEach-Object { $w.FindName($_) }
foreach ($n in 'box', 'bag', 'jar') { [void]$kind.Items.Add((Article $n '')) }
$kind.SelectedIndex = 0
$script:rows = @()
function Write-State {
    $picked = @($stock.SelectedItems | ForEach-Object { $_.Name })
    [IO.File]::WriteAllText($State, (ConvertTo-Json -Compress @{ rows = $script:rows; picked = $picked; shelf = $shelf.Value }))
}
$add.Add_Click({
    [void]$stock.Items.Add((Article $item.Text $kind.SelectedItem.Name))
    $script:rows += @($item.Text, $kind.SelectedItem.Name, $(if ($organic.IsChecked) { 'yes' } else { 'no' })) -join '|'
    Write-State
})
$stock.Add_SelectionChanged({ Write-State })
$shelf.Add_ValueChanged({ Write-State })
$w.Add_ContentRendered({ Write-State })
[void]$w.ShowDialog()
