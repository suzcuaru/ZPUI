@echo off
setlocal enabledelayedexpansion

REM ============================================================
REM release-server.bat - выложить версию на сервер раздачи обновлений.
REM
REM Использование:
REM   release-server.bat [версия]
REM Без аргумента версия берётся из versions.txt (zpui=...).
REM
REM Берёт из dist\<ver>\:
REM   ZPUI-Setup-<ver>.exe  ZPUI-Update-<ver>.exe
REM и CHANGELOG.md (только раздел текущей версии), кладёт в uploads/updates
REM и регистрирует запись в app_updates: notes = раздел «## v<ver>»,
REM sha256 и размер - от ОБНОВЛЯТОРА (именно его качает клиент).
REM Повторный запуск той же версии обновляет запись (DELETE+INSERT).
REM Адрес сервера и контейнеры - tools\server.local.json (в git не входит).
REM ============================================================

set "BAT_DIR=%~dp0"
cd /d "%BAT_DIR%"

set "VERSION=%~1"
if not defined VERSION (
    if not exist "%BAT_DIR%versions.txt" (
        echo [ERROR] versions.txt not found
        exit /b 1
    )
    for /f "usebackq tokens=1,* delims==" %%a in ("%BAT_DIR%versions.txt") do (
        set "key=%%a"
        set "val=%%b"
        set "key=!key: =!"
        set "val=!val: =!"
        if "!key!"=="zpui" set "VERSION=!val!"
    )
)
if not defined VERSION (
    echo [ERROR] version not found
    exit /b 1
)

set "CFG=%BAT_DIR%tools\server.local.json"
if not exist "%CFG%" (
    echo [ERROR] tools\server.local.json not found - server address/containers unknown
    exit /b 1
)
for /f "usebackq delims=" %%a in (`powershell -NoProfile -Command "$c = Get-Content -Raw -LiteralPath '%CFG%'; (ConvertFrom-Json -InputObject $c).ssh_host"`) do set "SSH_HOST=%%a"
for /f "usebackq delims=" %%a in (`powershell -NoProfile -Command "$c = Get-Content -Raw -LiteralPath '%CFG%'; (ConvertFrom-Json -InputObject $c).v4_dir"`) do set "V4_DIR=%%a"
for /f "usebackq delims=" %%a in (`powershell -NoProfile -Command "$c = Get-Content -Raw -LiteralPath '%CFG%'; (ConvertFrom-Json -InputObject $c).core_container"`) do set "CORE_CONTAINER=%%a"
for /f "usebackq delims=" %%a in (`powershell -NoProfile -Command "$c = Get-Content -Raw -LiteralPath '%CFG%'; (ConvertFrom-Json -InputObject $c).db_container"`) do set "DB_CONTAINER=%%a"
if not defined SSH_HOST ( echo [ERROR] ssh_host missing in tools\server.local.json & exit /b 1 )
if not defined V4_DIR ( echo [ERROR] v4_dir missing in tools\server.local.json & exit /b 1 )
if not defined CORE_CONTAINER ( echo [ERROR] core_container missing in tools\server.local.json & exit /b 1 )
if not defined DB_CONTAINER ( echo [ERROR] db_container missing in tools\server.local.json & exit /b 1 )

set "VERDIR=%BAT_DIR%dist\%VERSION%"
set "SETUP_FILE=ZPUI-Setup-%VERSION%.exe"
set "UPDATE_FILE=ZPUI-Update-%VERSION%.exe"
set "CHANGELOG_FILE=CHANGELOG-%VERSION%.md"
set "REMOTE_DIR=upload-tmp"

echo ========================================
echo   Release to server: v%VERSION%  (%SSH_HOST%)
echo ========================================

if not exist "%VERDIR%\%SETUP_FILE%" (
    echo [ERROR] %VERDIR%\%SETUP_FILE% not found - run build.bat + build-project.bat first
    exit /b 1
)
if not exist "%VERDIR%\%UPDATE_FILE%" (
    echo [ERROR] %VERDIR%\%UPDATE_FILE% not found - run build.bat + build-project.bat first
    exit /b 1
)
if not exist "%BAT_DIR%CHANGELOG.md" (
    echo [ERROR] CHANGELOG.md not found
    exit /b 1
)

choice /c YN /m "  Upload v%VERSION% to the production server"
if errorlevel 2 (
    echo Cancelled.
    exit /b 0
)

REM === раздел ченджлога текущей версии ===
set "NOTES_TMP=%TEMP%\zpui_notes_%VERSION%.md"
powershell -NoProfile -ExecutionPolicy Bypass -File "%BAT_DIR%tools\changelog-section.ps1" -Version "%VERSION%" -InputPath "%BAT_DIR%CHANGELOG.md" -OutputPath "%NOTES_TMP%"
if errorlevel 1 (
    echo [ERROR] CHANGELOG.md has no section "## v%VERSION%" - release notes required
    exit /b 1
)

REM === sha256 + размер обновлятора (клиент качает именно его) ===
set "SHA="
for /f "usebackq delims=" %%h in (`powershell -NoProfile -Command "(Get-FileHash -LiteralPath '%VERDIR%\%UPDATE_FILE%' -Algorithm SHA256).Hash.ToLower()"`) do set "SHA=%%h"
set "SZ="
for /f "usebackq delims=" %%s in (`powershell -NoProfile -Command "(Get-Item -LiteralPath '%VERDIR%\%UPDATE_FILE%').Length"`) do set "SZ=%%s"
if not defined SHA ( echo [ERROR] sha256 failed & exit /b 1 )
if not defined SZ ( echo [ERROR] size failed & exit /b 1 )
echo   Update: %UPDATE_FILE%  %SZ% bytes
echo   SHA256: %SHA%

REM === SQL: запись app_updates (notes - раздел ченджлога, кавычки экранируются) ===
set "SQLTMP=%TEMP%\app_update_%VERSION%.sql"
powershell -NoProfile -Command "$notes = Get-Content -LiteralPath '%NOTES_TMP%' -Raw -Encoding UTF8; $notes = $notes.Trim().Replace([string][char]39, [string][char]39 + [string][char]39); $sql = \"DELETE FROM app_updates WHERE version = '%VERSION%';`nINSERT INTO app_updates (version, notes, sha256, force, is_test, enabled, filename, size) VALUES ('%VERSION%', '$notes', '%SHA%', FALSE, FALSE, TRUE, '%UPDATE_FILE%', %SZ%);\"; [IO.File]::WriteAllText('%SQLTMP%', $sql, (New-Object Text.UTF8Encoding $false))"
if errorlevel 1 (
    echo [ERROR] notes/SQL generation failed
    exit /b 1
)
if not exist "%SQLTMP%" (
    echo [ERROR] SQL file was not created
    exit /b 1
)

REM === загрузка файлов на сервер ===
echo [1/3] Uploading files...
ssh %SSH_HOST% "mkdir -p %V4_DIR%/%REMOTE_DIR%" || exit /b 1
scp -q "%VERDIR%\%SETUP_FILE%" "%VERDIR%\%UPDATE_FILE%" "%SQLTMP%" "%SSH_HOST%:%V4_DIR%/%REMOTE_DIR%/" || (echo [ERROR] scp failed & exit /b 1)
scp -q "%BAT_DIR%CHANGELOG.md" "%SSH_HOST%:%V4_DIR%/%REMOTE_DIR%/%CHANGELOG_FILE%" || (echo [ERROR] scp changelog failed & exit /b 1)

echo [2/3] Placing into uploads volume...
ssh %SSH_HOST% "cd %V4_DIR% && docker cp %REMOTE_DIR%/%SETUP_FILE% %CORE_CONTAINER%:/data/uploads/updates/ && docker cp %REMOTE_DIR%/%UPDATE_FILE% %CORE_CONTAINER%:/data/uploads/updates/ && docker cp %REMOTE_DIR%/%CHANGELOG_FILE% %CORE_CONTAINER%:/data/uploads/updates/%CHANGELOG_FILE%" || (echo [ERROR] docker cp failed & exit /b 1)

echo [3/3] Registering in app_updates...
REM SQL в контейнер через docker cp + psql -f: пайп «type | ssh» перекодирует
REM UTF-8 в OEM-кодировку консоли - notes в БД превратились бы в кракозябры.
ssh %SSH_HOST% "docker cp %V4_DIR%/%REMOTE_DIR%/app_update_%VERSION%.sql %DB_CONTAINER%:/tmp/app_update.sql && cd %V4_DIR% && docker compose exec -T db psql -U zpui -d zpui -f /tmp/app_update.sql && docker compose exec -T db rm -f /tmp/app_update.sql" || (echo [ERROR] psql failed & exit /b 1)

REM === уборка ===
del /q "%SQLTMP%" > nul 2>&1
del /q "%NOTES_TMP%" > nul 2>&1
ssh %SSH_HOST% "rm -rf %V4_DIR%/%REMOTE_DIR%" > nul 2>&1

echo.
echo   [OK] v%VERSION% uploaded and registered.
echo   Files on server: %SETUP_FILE%, %UPDATE_FILE%, %CHANGELOG_FILE%
echo   Manifest points to: %UPDATE_FILE% (sha256 %SHA%)

endlocal
exit /b 0
