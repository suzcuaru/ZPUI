# ============================================================
# upload-extension.ps1 - выложить выпуск браузерного плагина на сервер
# раздачи обновлений (вызывается upload-update.bat).
#
# Кладёт в <uploads>/extension/ (раздача core/extension_updates.go,
# файловый манифест без БД):
#   zpui-extension-<extver>.crx           подписанный пакет
#   ZPUI-Extension-Setup-<extver>.exe     standalone-установщик (если есть)
#   manifest.json                         {"version","file","notes","setup_file"}
# notes - секция «## Extension v<extver>» из CHANGELOG.md; нет секции - пусто.
# ============================================================
param(
    [string]$SshHost = '',
    [string]$V4Dir = '',
    [string]$CoreContainer = '',
    [string]$Version = '',
    [string]$DistDir = '',
    [string]$RepoDir = ''
)

$ErrorActionPreference = 'Stop'

# адрес сервера - в гитигнор-файле tools/server.local.json (не публикуем)
$LocalCfg = Join-Path $PSScriptRoot 'server.local.json'
if (-not (Test-Path $LocalCfg)) { Write-Host '[WARN] tools/server.local.json not found - cannot upload'; exit 1 }
$cfg = Get-Content $LocalCfg -Raw -Encoding UTF8 | ConvertFrom-Json
if ($SshHost -eq '') { $SshHost = $cfg.ssh_host }
if ($V4Dir -eq '') { $V4Dir = $cfg.v4_dir }
if ($CoreContainer -eq '') { $CoreContainer = $cfg.core_container }

if ($RepoDir -eq '') { $RepoDir = Split-Path -Parent $PSScriptRoot }
if ($DistDir -eq '') {
    # версия ZPUI из versions.txt -> dist\<zpui-версия>
    $zpuiVer = ''
    Get-Content (Join-Path $RepoDir 'versions.txt') | ForEach-Object {
        if ($_ -match '^\s*zpui\s*=\s*(\S+)') { $zpuiVer = $Matches[1] }
    }
    if ($zpuiVer -eq '') { Write-Host '[WARN] zpui version not found in versions.txt'; exit 0 }
    $DistDir = Join-Path $RepoDir "dist\$zpuiVer"
}
$extDir = Join-Path $DistDir 'x64\components\extension'
$crx = Join-Path $extDir 'zpui-extension.crx'
if (-not (Test-Path $crx)) {
    Write-Host '[INFO] extension CRX not built - skipping extension upload'
    exit 0
}

# версия плагина: аргумент или versions.txt (extension=...)
if ($Version -eq '') {
    Get-Content (Join-Path $RepoDir 'versions.txt') | ForEach-Object {
        if ($_ -match '^\s*extension\s*=\s*(\S+)') { $Version = $Matches[1] }
    }
}
if ($Version -eq '') { Write-Host '[WARN] extension version not found - skipping'; exit 0 }

$crxName = "zpui-extension-$Version.crx"
$setupName = "ZPUI-Extension-Setup-$Version.exe"
$setup = Join-Path $extDir 'ZPUI-Extension-Setup.exe'
$hasSetup = Test-Path $setup

# notes: секция «## Extension v<ver>» из CHANGELOG.md
$notes = ''
$changelogPath = Join-Path $RepoDir 'CHANGELOG.md'
if (Test-Path $changelogPath) {
    $md = Get-Content $changelogPath -Raw -Encoding UTF8
    $m = [regex]::Match($md, "(?s)## Extension v$([regex]::Escape($Version))\r?\n(.*?)(\r?\n## |\z)")
    if ($m.Success) { $notes = $m.Groups[1].Value.Trim() }
}

$manifest = @{
    version    = $Version
    file       = $crxName
    notes      = $notes
    setup_file = if ($hasSetup) { $setupName } else { '' }
} | ConvertTo-Json -Compress

$enc = New-Object System.Text.UTF8Encoding $false
$tmp = Join-Path $env:TEMP "zpui-ext-$Version"
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
Copy-Item $crx (Join-Path $tmp $crxName) -Force
if ($hasSetup) { Copy-Item $setup (Join-Path $tmp $setupName) -Force }
[IO.File]::WriteAllText((Join-Path $tmp 'manifest.json'), $manifest, $enc)

Write-Host "      Extension: v$Version  crx=$crxName  setup=$hasSetup  notes=$($notes.Length) chars"
$extVol = '/data/uploads/extension'
ssh $SshHost "mkdir -p $V4Dir/upload-tmp-ext" | Out-Null
scp -q (Join-Path $tmp "$crxName") (Join-Path $tmp 'manifest.json') "${SshHost}:$V4Dir/upload-tmp-ext/"
if ($hasSetup) { scp -q (Join-Path $tmp $setupName) "${SshHost}:$V4Dir/upload-tmp-ext/" }

ssh $SshHost "docker exec $CoreContainer mkdir -p $extVol" | Out-Null
ssh $SshHost "docker cp $V4Dir/upload-tmp-ext/$crxName ${CoreContainer}:$extVol/$crxName" | Out-Null
ssh $SshHost "docker cp $V4Dir/upload-tmp-ext/manifest.json ${CoreContainer}:$extVol/manifest.json" | Out-Null
if ($hasSetup) {
    ssh $SshHost "docker cp $V4Dir/upload-tmp-ext/$setupName ${CoreContainer}:$extVol/$setupName" | Out-Null
}
ssh $SshHost "rm -rf $V4Dir/upload-tmp-ext" | Out-Null
Remove-Item -Recurse -Force $tmp

Write-Host "[OK] extension v$Version uploaded to uploads/extension/ (manifest.json)"
exit 0
