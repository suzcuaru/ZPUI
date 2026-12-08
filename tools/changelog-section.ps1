# ============================================================
# changelog-section.ps1 - вырезать из CHANGELOG.md раздел одной версии.
#
# В сборку (cmd\setup\changelog.txt, cmd\updater\changelog.txt) и в запись
# app_updates попадает только информация о ТЕКУЩЕЙ версии, а не весь журнал.
#
# Использование:
#   changelog-section.ps1 -Version 2.1.5 -InputPath CHANGELOG.md -OutputPath out.txt
# Без -OutputPath печатает секцию в stdout.
# Секция - заголовок "## v<версия>" до следующего "## " (или конца файла).
# ============================================================
param(
    [Parameter(Mandatory = $true)][string]$Version,
    [string]$InputPath = '',
    [string]$OutputPath = ''
)

$ErrorActionPreference = 'Stop'

$repo = Split-Path -Parent $PSScriptRoot
if ($InputPath -eq '') { $InputPath = Join-Path $repo 'CHANGELOG.md' }
if (-not (Test-Path -LiteralPath $InputPath)) {
    Write-Host "[ERROR] CHANGELOG not found: $InputPath"
    exit 1
}

$md = Get-Content -LiteralPath $InputPath -Raw -Encoding UTF8
$ver = [regex]::Escape($Version)
$m = [regex]::Match($md, "(?ms)^## v$ver[ \t]*\r?\n(.*?)(?=^## |\z)")
if (-not $m.Success) {
    Write-Host "[ERROR] CHANGELOG.md has no section '## v$Version'"
    exit 1
}

$section = "## v$Version`r`n" + $m.Groups[1].Value.Trim() + "`r`n"
if ($OutputPath -eq '') {
    Write-Output $section
} else {
    $dir = Split-Path -Parent $OutputPath
    if ($dir -and -not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Force -Path $dir | Out-Null }
    [IO.File]::WriteAllText($OutputPath, $section, (New-Object Text.UTF8Encoding $false))
    Write-Host "      Changelog v$Version -> $OutputPath ($($section.Length) chars)"
}
exit 0
