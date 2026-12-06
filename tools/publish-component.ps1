# publish-component.ps1 — git-публикация компонентной сборки
# (спека Документы/Задачи/2026-12-05-component-build-updates.md §7).
#
# Шаги:
#   1. Артефакт компонента: dist/components/<id>/<ver>/ (собран build.bat <id>).
#   2. Пакет: <id>.zip (всё содержимое папки) + checksum.sha256 (SHA-256 zip).
#   3. Ветка components/<id>: через временный git worktree (рабочая копия
#      разработчика не переключается); коммит builds/<id>-v<ver>.json;
#      push origin components/<id>.
#   4. GitHub-релиз тега <id>-v<ver> на HEAD ветки (gh release create
#      --target components/<id>) с ассетами <id>.zip, checksum.sha256,
#      version.txt, manifest.json. Релиз уже существует — ассеты обновляются
#      (--clobber), идемпотентный перепублик.
#
# Токен: gh auth (gh auth login) или переменные окружения GH_TOKEN/GITHUB_TOKEN.
# Вызов: powershell -File tools\publish-component.ps1 -RepoRoot <root> -Component tray -Version 1.0.0
param(
    [Parameter(Mandatory = $true)][string]$RepoRoot,
    [Parameter(Mandatory = $true)][string]$Component,
    [Parameter(Mandatory = $true)][string]$Version,
    [string]$NotesFile = ''
)

$ErrorActionPreference = 'Stop'
$RepoRoot = (Resolve-Path $RepoRoot).Path
$Branch = "components/$Component"
$Tag = "$Component-v$Version"

$distDir = Join-Path $RepoRoot "dist\components\$Component\$Version"
if (-not (Test-Path $distDir)) {
    Write-Output "[ERROR] нет артефактов: $distDir — сначала выполни: build.bat $Component"
    exit 1
}

# --- 2. Пакет + контрольная сумма
$zipPath = Join-Path $distDir "$Component.zip"
if (Test-Path $zipPath) { Remove-Item $zipPath -Force }
Write-Output "[INFO] packing $Component.zip..."
Push-Location $distDir
try {
    $items = Get-ChildItem -File | Where-Object { $_.Name -ne "$Component.zip" } | ForEach-Object { $_.FullName }
    Compress-Archive -Path $items -DestinationPath $zipPath -Force
} finally { Pop-Location }

$sha = (Get-FileHash $zipPath -Algorithm SHA256).Hash.ToLower()
[IO.File]::WriteAllText((Join-Path $distDir 'checksum.sha256'), "$sha  $Component.zip`r`n", (New-Object Text.UTF8Encoding $false))
Write-Output "[INFO] checksum.sha256: $sha"

# --- 3. Ветка components/<id> через временный worktree
$wt = Join-Path $env:TEMP "zpui-publish-$Component"
if (Test-Path $wt) { Remove-Item $wt -Recurse -Force }
# native stderr (git/gh) под ErrorActionPreference=Stop роняет скрипт —
# штатные «не найдено» глушим через cmd /c, не через 2>$null
cmd /c "git -C `"$RepoRoot`" worktree remove --force `"$wt`" 2>nul" | Out-Null

$localBranch = git -C $RepoRoot rev-parse --verify --quiet "refs/heads/$Branch"
if ($LASTEXITCODE -eq 0 -and $localBranch) {
    git -C $RepoRoot worktree add $wt $Branch | Out-Null
} else {
    git -C $RepoRoot worktree add -b $Branch $wt HEAD | Out-Null
}
if ($LASTEXITCODE -ne 0) {
    Write-Output "[ERROR] не удалось создать worktree для ветки $Branch"
    exit 1
}

try {
    $buildsDir = Join-Path $wt 'builds'
    New-Item -ItemType Directory -Force -Path $buildsDir | Out-Null
    $meta = [ordered]@{
        component = $Component
        version   = $Version
        tag       = $Tag
        sha256    = $sha
        built_at  = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
    }
    if (Test-Path (Join-Path $distDir 'manifest.json')) {
        $mf = Get-Content (Join-Path $distDir 'manifest.json') -Raw | ConvertFrom-Json
        $meta.files = $mf.files
        $meta.artifact = $mf.artifact
    }
    $meta | ConvertTo-Json -Depth 5 | Set-Content (Join-Path $buildsDir "$Tag.json") -Encoding UTF8

    git -C $wt add builds/"$Tag.json"
    git -C $wt -c user.name='ZPUI build' -c user.email='build@zpui-life.ru' commit -m "build($Component): v$Version" | Out-Null
    git -C $wt push origin "HEAD:refs/heads/$Branch"
    if ($LASTEXITCODE -ne 0) {
        Write-Output "[ERROR] push ветки $Branch не удался - выполни git fetch origin и повтори"
        exit 1
    }
    $headSha = git -C $wt rev-parse HEAD

    # --- 4. GitHub-релиз тега <id>-v<ver>
    $assets = @(
        (Join-Path $distDir "$Component.zip"),
        (Join-Path $distDir 'checksum.sha256'),
        (Join-Path $distDir 'version.txt')
    ) | Where-Object { Test-Path $_ }
    $notes = "Component build $Component v$Version`n`nSHA-256 ($Component.zip): $sha"
    $notesArg = @('--notes', $notes)
    if ($NotesFile -ne '' -and (Test-Path $NotesFile)) {
        $notesArg = @('--notes-file', $NotesFile)
    }

    cmd /c "gh release view $Tag --repo suzcuaru/ZPUI 2>nul" | Out-Null
    if ($LASTEXITCODE -eq 0) {
        Write-Output "[INFO] релиз $Tag уже существует — обновляю ассеты"
        gh release upload $Tag @assets --repo suzcuaru/ZPUI --clobber
    } else {
        gh release create $Tag @assets --repo suzcuaru/ZPUI --target $Branch --title "$Component v$Version" @notesArg
    }
    if ($LASTEXITCODE -ne 0) {
        Write-Output "[ERROR] gh release для $Tag не удался"
        exit 1
    }
    Write-Output "[OK] опубликовано: ветка $Branch ($($headSha.Substring(0,7))), релиз $Tag"
    Write-Output "[OK] ассеты: $Component.zip, checksum.sha256, version.txt (+ manifest.json если был)"
} finally {
    git -C $RepoRoot worktree remove --force $wt 2>$null | Out-Null
}
