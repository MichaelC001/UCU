# Runs every automatic test of the Windows test programs beside it, one at a time, and says of each
# only whether it passed. A failed test runs once more. Nobody should use the computer meanwhile.
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File 全部测试.ps1 -VSCode <Code.exe> -Sublime <sublime_text.exe> -Godot <Godot 的 exe>
param([string]$VSCode, [string]$Sublime, [string]$Godot, [string]$Only = '.')
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$needs = @{ TestCodeEditorInBackground = $VSCode; TestSublimeTextInBackground = $Sublime; TestGodotInBackground = $Godot }
foreach ($p in $VSCode, $Sublime, $Godot) {
    if ($p -and -not (Test-Path -LiteralPath $p)) { Write-Host "找不到 $p"; exit 2 }
}
$env:UCU_TEST_VSCODE = $VSCode; $env:UCU_TEST_SUBLIME = $Sublime; $env:UCU_TEST_GODOT = $Godot

# The programs run from the Windows disk, also when they were unpacked inside WSL.
$work = Join-Path ([IO.Path]::GetTempPath()) 'ucu-tests'
$null = New-Item -ItemType Directory -Force $work
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'testdata') -Destination $work -Recurse -Force # pictures a test reads
$log = Join-Path $work ('完整输出-' + (Get-Date -Format 'MMdd-HHmmss') + '.txt')
$out = Join-Path $work 'out.txt'; $err = Join-Path $work 'err.txt'

function Append($text) { [IO.File]::AppendAllText($log, $text + "`r`n", [Text.Encoding]::UTF8) }

# Not Start-Process -Wait: it also waits for every program the test started.
function Invoke-Program($program, $arguments) {
    $p = Start-Process -FilePath $program -ArgumentList $arguments -WorkingDirectory $work -NoNewWindow -PassThru `
        -RedirectStandardOutput $out -RedirectStandardError $err
    $null = $p.Handle # without it ExitCode stays empty
    $ended = $p.WaitForExit(660000)
    if (-not $ended) { $p.Kill(); $p.WaitForExit() }
    $lines = @(Get-Content -LiteralPath $out -Encoding UTF8) + @(Get-Content -LiteralPath $err -Encoding UTF8)
    if (-not $ended) { $lines += '11 分钟没有结束，已停止' }
    @{ Ok = $ended -and $p.ExitCode -eq 0; Lines = $lines }
}

$count = @{ '通过' = 0; '跳过' = 0; '没通过' = 0 }
$failed = @()
foreach ($name in '系统', '记录', '操作') {
    $program = Join-Path $work "$name.exe"
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot "$name.exe") -Destination $program -Force -ErrorAction Stop
    $list = Invoke-Program $program '-test.list=.'
    if (-not $list.Ok) { Write-Host "$name.exe 列出测试失败"; $count['没通过']++; continue }
    $all = @($list.Lines | Where-Object { $_ -cmatch '^Test' })
    if (-not $all) { Write-Host "$name.exe 没有列出测试"; $count['没通过']++; continue }
    $tests = @($all | Where-Object { $_ -match $Only })
    if (-not $tests) { Remove-Item -LiteralPath $program -Force -ErrorAction SilentlyContinue; continue }
    foreach ($test in $tests) {
        $again = ''
        if ($needs.ContainsKey($test) -and -not $needs[$test]) {
            $state = '跳过'; $again = '（没有指定程序的位置）'
        } else {
            foreach ($try in 1, 2) {
                $run = Invoke-Program $program "-test.run=^$test`$ -test.v -test.timeout=10m"
                Append "===== $name $test 第 $try 遍"
                Append ($run.Lines -join "`r`n")
                if ($run.Ok) { break }
            }
            if (-not $run.Ok) { $state = '没通过' }
            elseif ($run.Lines -match "^--- SKIP: $test ") { $state = '跳过' }
            else { $state = '通过' }
            if ($state -eq '通过' -and $try -eq 2) { $again = '（第二遍才通过）' }
        }
        $count[$state]++
        Write-Host "$state  $test$again"
        if ($state -eq '没通过') {
            $failed += $test
            $run.Lines | Where-Object { $_.Trim() } | Select-Object -Last 8 | ForEach-Object { Write-Host "        $_" }
        }
    }
    Remove-Item -LiteralPath $program -Force -ErrorAction SilentlyContinue
}
Remove-Item -LiteralPath $out, $err -Force -ErrorAction SilentlyContinue
Write-Host ''
Write-Host ("通过 {0}，跳过 {1}，没通过 {2}" -f $count['通过'], $count['跳过'], $count['没通过'])
if ($failed) { Write-Host ('没通过的：' + ($failed -join '、')) }
Write-Host "完整输出：$log"
exit [int]($count['没通过'] -gt 0)
