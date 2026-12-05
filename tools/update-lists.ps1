# ============================================================
# update-lists.ps1 - подтянуть системный skip-лист и обновить
# skip-resources-system.txt перед сборкой, чтобы в поставке был
# актуальный серверный набор.
#
# Источники по порядку (первый валидный побеждает):
#   1. ssh: core -lists-export на сервере управления (живая база)
#   2. зеркала списков (GitHub raw suzcuaru/ZPUI-lists - зарезервировано)
# Формат: {"version": N, "items": ["host", ...]}
# Все источники недоступны / битый JSON -> exit 0 c WARNING: сборка
# не падает, пакуется версия из репо. Логи в стиле build.bat: [OK]/[WARN].
#
# Использование (вызывается build.bat):
#   powershell -NoProfile -ExecutionPolicy Bypass -File tools\update-lists.ps1
# ============================================================
param(
    [string]$SshHost = '',
    [string]$SshContainer = '',
    [string[]]$Mirrors = @(
        'https://raw.githubusercontent.com/suzcuaru/ZPUI-lists/main/'
    ),
    [string]$OutFile = '',
    [string]$FileName = 'exclusions.json'
)

$ErrorActionPreference = 'Stop'

# адрес сервера - в гитигнор-файле tools/server.local.json (не публикуем)
$LocalCfg = Join-Path $PSScriptRoot 'server.local.json'
if (Test-Path $LocalCfg) {
    $cfg = Get-Content $LocalCfg -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($SshHost -eq '') { $SshHost = $cfg.ssh_host }
    if ($SshContainer -eq '') { $SshContainer = $cfg.core_container }
}
$HaveServer = ($SshHost -ne '' -and $SshContainer -ne '')

if ($OutFile -eq '') {
    $OutFile = Join-Path (Split-Path -Parent $PSScriptRoot) 'skip-resources-system.txt'
}

function ConvertFrom-ListJson([string]$text) {
    $json = $text | ConvertFrom-Json
    $items = @($json.items) | Where-Object { $_ -and $_.Trim() -ne '' }
    if (-not $json.version -or $items.Count -eq 0) { return $null }
    return @{
        version = $json.version
        hosts   = @($items | ForEach-Object { $_.Trim().ToLower() } | Sort-Object -Unique)
    }
}

function Get-FromSsh {
    $cmd = "ssh -o ConnectTimeout=10 -o BatchMode=yes $SshHost `"docker exec $SshContainer sh -c 'rm -rf /tmp/lists && core -lists-export /tmp/lists >/dev/null 2>&1 && cat /tmp/lists/$FileName'`" 2>nul"
    $out = cmd /c $cmd
    if ($LASTEXITCODE -ne 0 -or -not $out) { return $null }
    return (ConvertFrom-ListJson ($out -join "`n"))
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

if ($HaveServer) { $data = Get-FromSsh }
if ($data) {
    Write-Host "[OK] lists fetched from server (${SshHost}:${SshContainer})"
} else {
    Write-Host "[WARN] server export unavailable - trying mirrors"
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
$enc = New-Object System.Text.UTF8Encoding $false
[IO.File]::WriteAllLines($OutFile, $lines, $enc)
Write-Host "[OK] lists refreshed: $FileName v$($data.version) -> $(Split-Path -Leaf $OutFile) ($($data.hosts.Count) hosts)"
exit 0
