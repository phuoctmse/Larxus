$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$options = @{
    Path = [WildcardPattern]::Escape($root)
    Recurse = $true
    Settings = Join-Path $root 'PSScriptAnalyzerSettings.psd1'
    ErrorAction = 'SilentlyContinue'
    ErrorVariable = 'crashes'
}
$tries = 3

$rules = @(Get-ScriptAnalyzerRule | ForEach-Object RuleName)
if ($rules.Count -eq 0) { throw 'PSScriptAnalyzer lists no rules' }

$findings = @()
$failed = @()
foreach ($rule in $rules) {
    foreach ($try in 1..$tries) {
        $found = @(Invoke-ScriptAnalyzer @options -IncludeRule $rule)
        $findings += $found
        if ($found.Count -gt 0 -or $crashes.Count -eq 0) { break }
        Write-Warning "$rule crashed in try $try of ${tries}: $($crashes.Exception -join ' ')"
        if ($try -eq $tries) { $failed += $rule }
    }
}

$findings | Sort-Object -Property ScriptPath, Line, Column, RuleName, Message -Unique
if ($failed.Count -gt 0) { Write-Warning "no result from $($failed -join ', ')" }
if ($findings.Count -gt 0 -or $failed.Count -gt 0) { exit 1 }
"PSScriptAnalyzer: $($rules.Count) rules, no findings"
exit 0
