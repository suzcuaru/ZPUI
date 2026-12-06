# ============================================================
# upload-component.ps1 - vypustit komponent na server obrablenij.
# Kladet zip v kontejner core: /data/uploads/components/<id>/
# i registriruet vypusk v DB (component_updates, DELETE+INSERT).
# Vyzov: powershell -NoProfile -ExecutionPolicy Bypass -File tools\upload-component.ps1 -Component tray -Version 1.1.0 [-NotesFile <file>] [-Notes <text>]
# ============================================================
param(
    [Parameter(Mandatory = $true)][string]$Component,
    [Parameter(Mandatory = $true)][string]$Version,
    [string]$NotesFile = '',
    [string]$Notes = '',
    [string]$MinCore = ''
)

$ErrorActionPreference = 'Stop'
$RepoDir = Split-Path -Parent $PSScriptRoot

$LocalCfg = Join-Path $PSScriptRoot 'server.local.json'
if (-not (Test-Path $LocalCfg)) { Write-Host '[WARN] tools/server.local.json not found'; exit 1 }
$cfg = Get-Content $LocalCfg -Raw -Encoding UTF8 | ConvertFrom-Json
$SshHost = $cfg.ssh_host
$V4Dir = $cfg.v4_dir
$CoreContainer = $cfg.core_container
$DbContainer = 'v4-db-1'
if ($cfg.db_container) { $DbContainer = $cfg.db_container }

$srcDir = Join-Path $RepoDir ("dist\components\" + $Component + "\" + $Version)
$zipPath = Join-Path $srcDir ($Component + '.zip')
if (-not (Test-Path $zipPath)) {
    Write-Host ('[INFO] packing ' + $Component + '.zip...')
    $files = Get-ChildItem -File $srcDir | Where-Object { $_.Name -ne ($Component + '.zip') -and $_.Name -ne 'checksum.sha256' }
    if (-not $files) { Write-Host '[ERROR] no component artifacts'; exit 1 }
    Compress-Archive -Path $files.FullName -DestinationPath $zipPath -Force
}
$sha = (Get-FileHash -Algorithm SHA256 $zipPath).Hash.ToLower()
$size = (Get-Item $zipPath).Length

if ($MinCore -eq '') {
    Get-Content (Join-Path $RepoDir 'versions.txt') | ForEach-Object {
        if ($_ -match '^\s*zpui\s*=\s*(\S+)') { $script:MinCore = $Matches[1] }
    }
}

if ($Notes -eq '' -and $NotesFile -ne '' -and (Test-Path $NotesFile)) {
    $Notes = (Get-Content -LiteralPath $NotesFile -Raw -Encoding UTF8).Trim()
}
if ($Notes -eq '') { $Notes = ('Component ' + $Component + ' ' + $Version) }
$Notes = $Notes.Replace("'", "''")

Write-Host '[1/4] SQL...'
$sqlFile = Join-Path $env:TEMP ('component_' + $Component + '_' + $Version + '.sql')
$sql = "DELETE FROM component_updates WHERE component = '$Component' AND version = '$Version'; INSERT INTO component_updates (component, version, notes, sha256, force, enabled, is_test, min_core, min_component, filename, size) VALUES ('$Component', '$Version', '$Notes', '$sha', FALSE, TRUE, FALSE, '$MinCore', '', '$Component.zip', $size);"
[IO.File]::WriteAllText($sqlFile, $sql, (New-Object Text.UTF8Encoding $false))

Write-Host '[2/4] scp to server...'
$remoteTmp = $V4Dir + '/upload-tmp'
ssh $SshHost ('mkdir -p ' + $remoteTmp)
if ($LASTEXITCODE -ne 0) { Write-Host '[ERROR] ssh failed'; exit 1 }
scp -q $zipPath ($SshHost + ':' + $remoteTmp + '/')
if ($LASTEXITCODE -ne 0) { Write-Host '[ERROR] scp zip failed'; exit 1 }
scp -q $sqlFile ($SshHost + ':' + $remoteTmp + '/')
if ($LASTEXITCODE -ne 0) { Write-Host '[ERROR] scp sql failed'; exit 1 }

Write-Host '[3/4] docker cp into core...'
$remoteZip = $remoteTmp + '/' + $Component + '.zip'
$contDir = '/data/uploads/components/' + $Component
ssh $SshHost ('docker exec ' + $CoreContainer + ' mkdir -p ' + $contDir)
if ($LASTEXITCODE -ne 0) { Write-Host '[ERROR] mkdir in container failed'; exit 1 }
ssh $SshHost ('docker cp ' + $remoteZip + ' ' + $CoreContainer + ':' + $contDir + '/')
if ($LASTEXITCODE -ne 0) { Write-Host '[ERROR] docker cp zip failed'; exit 1 }

Write-Host '[4/4] register in DB...'
$remoteSql = $remoteTmp + '/component.sql'
ssh $SshHost ('docker cp ' + $remoteTmp + '/component_' + $Component + '_' + $Version + '.sql ' + $DbContainer + ':/tmp/component.sql')
if ($LASTEXITCODE -ne 0) { Write-Host '[ERROR] docker cp sql failed'; exit 1 }
ssh $SshHost ('cd ' + $V4Dir + ' && docker compose exec -T db psql -U zpui -d zpui -f /tmp/component.sql')
if ($LASTEXITCODE -ne 0) { Write-Host '[ERROR] psql failed'; exit 1 }

ssh $SshHost ('rm -rf ' + $remoteTmp)
Remove-Item $sqlFile -Force
Write-Host ('[OK] ' + $Component + ' v' + $Version + ' published (sha256=' + $sha + ', size=' + $size + ', min_core=' + $MinCore + ')')
