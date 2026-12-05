# ============================================================
# update-lists.ps1 - подтянуть серверные списки и обновить
# системный skip-лист + seed-файлы перед сборкой (build.bat).
#
# Источники по порядку (первый валидный побеждает):
#   1. ssh: core -lists-export на сервере управления (живая база)
#   2. зеркала списков (GitHub raw suzcuaru/ZPUI-lists)
# Формат: {"version": N, "items": [...]}, autoselect: {"version": N, "data": {...}}
#
# Результат:
#   skip-resources-system.txt      - из exclusions.json (skip-лист поставки)
#   build\lists\dns-providers.json - seed DNS-провайдеров (в payload, рядом с exe)
#   build\lists\autoselect.json    - seed настроек автоподбора (в payload)
#
# Все источники недоступны / битый JSON -> exit 0 c WARNING: сборка
# не падает, пакуются версии из репо. Логи в стиле build.bat: [OK]/[WARN].
# Адрес сервера - в гитигнор-файле tools/server.local.json (не публикуем).
# ============================================================
param(
    [string]$SshHost = '',
    [string]$SshContainer = '',
    [string[]]$Mirrors = @(
        'https://raw.githubusercontent.com/suzcuaru/ZPUI-lists/main/'
    ),
    [string]$OutFile = '',
    [string]$SeedDir = ''
)

$ErrorActionPreference = 'Stop'

if ($OutFile -eq '') {
    $OutFile = Join-Path (Split-Path -Parent $PSScriptRoot) 'skip-resources-system.txt'
}
if ($SeedDir -eq '') {
    $SeedDir = Join-Path (Split-Path -Parent $PSScriptRoot) 'build\lists'
}

# адрес сервера - в гитигнор-файле tools/server.local.json (не публикуем)
$LocalCfg = Join-Path $PSScriptRoot 'server.local.json'
if (Test-Path $LocalCfg) {
    $cfg = Get-Content $LocalCfg -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($SshHost -eq '') { $SshHost = $cfg.ssh_host }
    if ($SshContainer -eq '') { $SshContainer = $cfg.core_container }
}
$HaveServer = ($SshHost -ne '' -and $SshContainer -ne '')

$SeedFiles = @('dns-providers.json', 'autoselect.json')
New-Item -ItemType Directory -Force -Path $SeedDir | Out-Null

function ConvertFrom-ListJson([string]$text) {
    try {
        $json = $text | ConvertFrom-Json
    } catch { return $null }
    $items = @($json.items) | Where-Object { $_ -and $_.Trim() -ne '' }
    if (-not $json.version -or $items.Count -eq 0) { return $null }
    return @{
        version = $json.version
        hosts   = @($items | ForEach-Object { $_.Trim().ToLower() } | Sort-Object -Unique)
    }
}

function Get-FromSsh {
    $cmd = "ssh -o ConnectTimeout=10 -o BatchMode=yes $SshHost `"docker exec $SshContainer sh -c 'rm -rf /tmp/lists && core -lists-export /tmp/lists'`" 2>nul"
    cmd /c $cmd | Out-Null
    if ($LASTEXITCODE -ne 0) { return $null }
    foreach ($f in $SeedFiles) {
        $txt = cmd /c "ssh -o BatchMode=yes $SshHost `"docker exec $SshContainer cat /tmp/lists/$f`" 2>nul"
        if ($LASTEXITCODE -eq 0 -and $txt) {
            [IO.File]::WriteAllLines((Join-Path $SeedDir $f), $txt, (New-Object System.Text.UTF8Encoding $false))
            Write-Host "[OK] seed $f fetched"
        } else {
            Write-Host "[WARN] seed $f not exported by server"
        }
    }
    $raw = cmd /c "ssh -o BatchMode=yes $SshHost `"docker exec $SshContainer cat /tmp/lists/exclusions.json`" 2>nul"
    if ($LASTEXITCODE -ne 0 -or -not $raw) { return $null }
    return (ConvertFrom-ListJson ($raw -join "`n"))
}

function Get-FromMirror([string]$base) {
    $url = "$base$FileName"
    try {
        $raw = Invoke-WebRequest -UseBasicParsing -Uri $url -TimeoutSec 20
        $parsed = ConvertFrom-ListJson $raw.Content
        if (-not $parsed) { Write-Host "[WARN] $url : empty or invalid JSON" }
        return $parsed
    } catch {
        Write-Host "[WARN] $url unavailable: $($_.Exception.Message)"
        return $null
    }
}

$data = $null
if ($HaveServer) {
    $data = Get-FromSsh
    if ($data) {
        Write-Host "[OK] lists fetched from server (${SshHost}:${SshContainer})"
    } else {
        Write-Host "[WARN] server export unavailable - trying mirrors"
    }
}
if (-not $data) {
    foreach ($m in $Mirrors) {
        $data = Get-FromMirror $m
        if ($data) { break }
    }
}

if (-not $data) {
    Write-Host "[WARN] lists sources unavailable - packed repo version of $(Split-Path -Leaf $OutFile)"
    exit 0
}

$lines = @(
    '# skip-resources-system.txt - системный список пропускаемых ресурсов.'
    "# Обновлён при сборке из серверного набора, версия: $($data.version)."
    '# Редактирование не предусмотрено: файл заменяется при смене версии с сервера.'
) + $data.hosts
[IO.File]::WriteAllLines($OutFile, $lines, (New-Object System.Text.UTF8Encoding $false))
Write-Host "[OK] lists refreshed: exclusions.json v$($data.version) -> $(Split-Path -Leaf $OutFile) ($($data.hosts.Count) hosts)"
exit 0
