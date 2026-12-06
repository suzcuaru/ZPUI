@echo off
setlocal enabledelayedexpansion

set "BAT_DIR=%~dp0"
cd /d "%BAT_DIR%"

REM === Read ALL versions from versions.txt (NO auto-increment) ===
set "VERSION="
set "VER_TGPROXY="
set "VER_SERVICE="
set "VER_EXT="
set "VER_TRAY="
set "VER_SMARTTUNE="

if not exist "%BAT_DIR%versions.txt" (
    echo [ERROR] versions.txt not found
    timeout /t 10 > nul
    exit /b 1
)

for /f "usebackq tokens=1,* delims==" %%a in ("%BAT_DIR%versions.txt") do (
    set "key=%%a"
    set "val=%%b"
    set "key=!key: =!"
    set "val=!val: =!"
    if "!key!"=="zpui" set "VERSION=!val!"
    if "!key!"=="tgproxy" set "VER_TGPROXY=!val!"
    if "!key!"=="service" set "VER_SERVICE=!val!"
    if "!key!"=="extension" set "VER_EXT=!val!"
    if "!key!"=="tray" set "VER_TRAY=!val!"
    if "!key!"=="smarttune" set "VER_SMARTTUNE=!val!"
    if "!key!"=="server" set "SERVER_URL=!val!"
)

if not defined VERSION (
    echo [ERROR] zpui version not found in versions.txt
    timeout /t 10 > nul
    exit /b 1
)

if not defined VER_SERVICE set "VER_SERVICE=1.1.0"
if not defined VER_EXT set "VER_EXT=1.0.0"
if not defined VER_TRAY set "VER_TRAY=1.0.0"
if not defined VER_SMARTTUNE set "VER_SMARTTUNE=0.0.0"

REM === Мьютекс сборки: две одновременные сборки (параллельные сессии) молча
REM === ломают dist и payload — вторая должна валиться сразу.
set "BUILDLOCK=%BAT_DIR%.buildlock"
if exist "%BUILDLOCK%" (
    powershell -NoProfile -Command "if((Get-Date) - (Get-Item '%BUILDLOCK%').LastWriteTime -gt [TimeSpan]::FromMinutes(20)){ exit 0 } else { exit 1 }" > nul 2>nul
    if not errorlevel 1 (
        echo [INFO] stale build lock found - stealing
        rmdir /s /q "%BUILDLOCK%" 2>nul
    )
)
mkdir "%BUILDLOCK%" 2>nul
if errorlevel 1 (
    echo [ERROR] another ZPUI build is already running - wait for it or delete %BUILDLOCK%
    exit /b 1
)
echo building %RANDOM% > "%BUILDLOCK%\build.info"

REM --- Версия TgProxy — из родной кодовой базы компонента
REM     (..\ZPUI-TgProxy\tg-ws-proxy\proxy\__init__.py, __version__).
set "TGPROXY_SRC=%BAT_DIR%..\ZPUI-TgProxy\tg-ws-proxy"
set "VER_TGPROXY="
if exist "%TGPROXY_SRC%\proxy\__init__.py" (
    for /f "usebackq delims=" %%V in (`python "%BAT_DIR%..\ZPUI-TgProxy\integration\upstream_version.py"`) do set "VER_TGPROXY=%%V"
)
if not defined VER_TGPROXY (
    echo [WARN] tg-ws-proxy not found or version unreadable - TgProxy component will be skipped
    set "VER_TGPROXY=0.0.0"
)

echo [INFO] Versions from versions.txt / component sources:
echo   ZPUI:       %VERSION%
echo   TgProxy:    %VER_TGPROXY% (tg-ws-proxy upstream)
echo   Service:    %VER_SERVICE%
echo   Extension:  %VER_EXT%
echo   Tray:       %VER_TRAY%
echo   SmartTune:  %VER_SMARTTUNE%

REM === Build target: build.bat [full|app|project|repack|tray|tgproxy|service|extension|smarttune] ===
REM     Компоненты собираются батниками В ИХ ПАПКАХ (владелец 07.12):
REM       ZPUI-Tray\build.bat / ZPUI-TgProxy\build.bat / ZPUI-Extension\build.bat
REM     — build.bat <id> зовёт их и кладёт канал-копию в dist\components\<id>\<ver>.
REM     app — ТОЛЬКО приложение (обе битности -> dist\<ver>), без инсталляторов.
REM     project — собирает dist\<ver> из ГОТОВОГО приложения и готовых
REM     компонентов (по их папкам) + zapret/списки/ченджлог + Setup/Update.
REM     repack — то же, но компоненты уже разложены в dist\<ver> (без их
REM     перекладывания).
set "TARGET=%~1"
set "FULL_MODE=%~2"
if not defined TARGET set "TARGET=full"
if /i "%TARGET%"=="all" set "TARGET=full"
set "TARGET_OK=0"
for %%t in (full app project repack tray tgproxy extension smarttune) do if /i "%TARGET%"=="%%t" set "TARGET_OK=1"
if "%TARGET_OK%"=="0" (
    echo [ERROR] unknown build target "%TARGET%"
    echo         targets: full ^(default^), app, project, repack, tray, tgproxy, extension, smarttune
    echo         full fresh - rebuild components ignoring dist\components cache
    rmdir /s /q "%BUILDLOCK%" 2>nul
    exit /b 1
)
REM Компонентные цели не поднимают BUILDLOG (он создаётся в full-ветке):
REM echo >> пустой путь = «Системе не удается найти указанный путь».
if not defined BUILDLOG set "BUILDLOG=nul"
if /i "%TARGET%"=="tray" goto :comp_tray
if /i "%TARGET%"=="tgproxy" goto :comp_tgproxy
if /i "%TARGET%"=="extension" goto :comp_extension
if /i "%TARGET%"=="smarttune" goto :comp_smarttune
:comp_tray
REM Сборка — батником компонента в его папке (ZPUI-Tray\build.bat);
REM сюда кладётся только канал-копия для zip обновлений компонентов.
set "CDIST=%BAT_DIR%dist\components\tray\%VER_TRAY%"
taskkill /IM ZPUI-Tray.exe /F > nul 2>&1
if exist "%CDIST%" del /f /q "%CDIST%\*" > nul 2>&1
mkdir "%CDIST%" 2>nul
call "%BAT_DIR%..\ZPUI-Tray\build.bat"
if errorlevel 1 goto comp_error
if not exist "%BAT_DIR%..\ZPUI-Tray\build\%VER_TRAY%\ZPUI-Tray.exe" (
    echo [ERROR] ZPUI-Tray\build\%VER_TRAY%\ZPUI-Tray.exe not produced
    goto comp_error
)
copy /y "%BAT_DIR%..\ZPUI-Tray\build\%VER_TRAY%\ZPUI-Tray.exe" "%CDIST%\ZPUI-Tray.exe" > nul
copy /y "%BAT_DIR%..\ZPUI-Tray\build\%VER_TRAY%\index.html" "%CDIST%\index.html" > nul
call :comp_manifest tray "%VER_TRAY%"
echo   [OK] tray v%VER_TRAY% -> %CDIST%
goto comp_finish

:comp_tgproxy
if not exist "%BAT_DIR%..\ZPUI-TgProxy\integration\build.bat" (
    echo [ERROR] ZPUI-TgProxy component sources not found
    goto comp_error
)
set "CDIST=%BAT_DIR%dist\components\tgproxy\%VER_TGPROXY%"
taskkill /IM ZPUI-TgProxy.exe /F > nul 2>&1
if exist "%CDIST%" del /f /q "%CDIST%\*" > nul 2>&1
mkdir "%CDIST%" 2>nul
call "%BAT_DIR%..\ZPUI-TgProxy\build.bat"
if errorlevel 1 goto comp_error
if not exist "%BAT_DIR%..\ZPUI-TgProxy\build\%VER_TGPROXY%\ZPUI-TgProxy.exe" (
    echo [ERROR] ZPUI-TgProxy\build\%VER_TGPROXY%\ZPUI-TgProxy.exe not produced
    goto comp_error
)
copy /y "%BAT_DIR%..\ZPUI-TgProxy\build\%VER_TGPROXY%\ZPUI-TgProxy.exe" "%CDIST%\ZPUI-TgProxy.exe" > nul
call :comp_manifest tgproxy "%VER_TGPROXY%"
echo   [OK] tgproxy v%VER_TGPROXY% -> %CDIST%
goto comp_finish

:comp_extension
REM Сборка — батником компонента в его папке (ZPUI-Extension\uild.bat:
REM синк manifest.version + mkcrx). Сюда кладётся только канал-копия.
set "CDIST=%BAT_DIR%dist\components\extension\%VER_EXT%"
if exist "%CDIST%" del /f /q "%CDIST%\*" > nul 2>&1
mkdir "%CDIST%" 2>nul
call "%BAT_DIR%..\ZPUI-Extension\build.bat"
if errorlevel 1 goto comp_error
if not exist "%BAT_DIR%..\ZPUI-Extension\build\%VER_EXT%\zpui-extension.crx" (
    echo [ERROR] ZPUI-Extension\build\%VER_EXT%\zpui-extension.crx not produced
    goto comp_error
)
copy /y "%BAT_DIR%..\ZPUI-Extension\build\%VER_EXT%\zpui-extension.crx" "%CDIST%\zpui-extension.crx" > nul
call :comp_manifest extension "%VER_EXT%"
echo   [OK] extension v%VER_EXT% -> %CDIST%
goto comp_finish

:comp_smarttune
REM Сборка — батником компонента в его папке (ZPUI-SmartTuneuild.bat);
REM канал-копия: exe (модуль авто-режима) + rules.json (движку приложения)
REM + auto.json (правила авто-режима) — спека 2026-12-07-smarttune-auto-module.
set "CDIST=%BAT_DIR%dist\components\smarttune\%VER_SMARTTUNE%"
taskkill /IM ZPUI-SmartTune.exe /F > nul 2>&1
if exist "%CDIST%" del /f /q "%CDIST%\*" > nul 2>&1
mkdir "%CDIST%" 2>nul
call "%BAT_DIR%..\ZPUI-SmartTune\build.bat"
if errorlevel 1 goto comp_error
if not exist "%BAT_DIR%..\ZPUI-SmartTune\build\%VER_SMARTTUNE%\ZPUI-SmartTune.exe" (
    echo [ERROR] ZPUI-SmartTune\build\%VER_SMARTTUNE%\ZPUI-SmartTune.exe not produced
    goto comp_error
)
copy /y "%BAT_DIR%..\ZPUI-SmartTune\build\%VER_SMARTTUNE%\ZPUI-SmartTune.exe" "%CDIST%\ZPUI-SmartTune.exe" > nul
copy /y "%BAT_DIR%..\ZPUI-SmartTune\build\%VER_SMARTTUNE%\auto.json" "%CDIST%\auto.json" > nul
if not exist "%BAT_DIR%internal\smarttune\rules.json" (
    echo [ERROR] internal\smarttune\rules.json not found
    goto comp_error
)
copy /y "%BAT_DIR%internal\smarttune\rules.json" "%CDIST%\rules.json" > nul
call :comp_manifest smarttune "%VER_SMARTTUNE%"
powershell -NoProfile -Command "Compress-Archive -Path (Get-ChildItem -File '%CDIST%' | Where-Object { $_.Name -ne 'smarttune.zip' }).FullName -DestinationPath '%CDIST%\smarttune.zip' -Force" > nul 2>nul
if not exist "%CDIST%\smarttune.zip" (
    echo [WARN] smarttune.zip packing failed - release will repack
)
echo   [OK] smarttune v%VER_SMARTTUNE% -> %CDIST%
goto comp_finish

goto comp_finish

:comp_app
REM === Приложение: ТОЛЬКО ZPUI.exe (обе битности -> dist\<ver>),
REM     без компонентов/инсталляторов/файлов проекта (владелец 07.12).
REM     Далее bat\build-project.bat (build.bat project) собирает из
REM     этого + готовых компонентов полный dist\<ver> + Setup/Update.
set "DIST=%BAT_DIR%dist"
set "VERDIR=%DIST%\%VERSION%"
set "BUILDLOG=%DIST%\build-%VERSION%.log"
echo ========================================
echo   ZPUI App Build v%VERSION% (x86 + x64)
echo ========================================
echo ================================================ > "%BUILDLOG%"
echo   ZPUI App Build Log  v%VERSION%                  >> "%BUILDLOG%"
echo ================================================ >> "%BUILDLOG%"
REM Номер сборки вшивается в exe — инкрементим здесь.
set "BUILDNUM_FILE=%BAT_DIR%build\buildnumber.txt"
set BUILDNUM=0
if exist "%BUILDNUM_FILE%" set /p BUILDNUM=<"%BUILDNUM_FILE%"
set /a BUILDNUM+=1
> "%BUILDNUM_FILE%" echo %BUILDNUM%
powershell -NoProfile -Command "& {$p='%BAT_DIR%wails.json'; $c=Get-Content $p -Raw | ConvertFrom-Json; $c.info.productVersion='%VERSION%'; $enc=New-Object System.Text.UTF8Encoding $false; [System.IO.File]::WriteAllText($p, ($c | ConvertTo-Json -Depth 10), $enc)}" > nul 2>&1
echo [1/4] Frontend...
pushd web
call npm install --silent 2>nul
call npm run build >> "%BUILDLOG%" 2>&1
if errorlevel 1 (popd & echo [ERROR] frontend build failed & goto app_error)
popd
echo [2/4] Wails CLI...
call :find_wails
if not defined WAILS (
    echo [ERROR] wails CLI not found
    goto app_error
)
if not defined GOVI if exist "%USERPROFILE%\go\bin\goversioninfo.exe" set "GOVI=%USERPROFILE%\go\bin\goversioninfo.exe"
echo [3/4] ZPUI.exe x86 + x64...
for /f "tokens=1-3 delims=." %%a in ("%VERSION%") do (
    set "PROD_MAJ=%%a"
    set "PROD_MIN=%%b"
    set "PROD_PAT=%%c"
)
if defined GOVI (
    (
echo {
echo   "FixedFileInfo": {
echo     "FileVersion": {"Major": %PROD_MAJ%, "Minor": %PROD_MIN%, "Patch": %PROD_PAT%, "Build": 0},
echo     "ProductVersion": {"Major": %PROD_MAJ%, "Minor": %PROD_MIN%, "Patch": %PROD_PAT%, "Build": 0}
echo   },
echo   "StringFileInfo": {
echo     "FileDescription": "ZPUI — Zapret DPI bypass controller",
echo     "OriginalFilename": "ZPUI.exe",
echo     "ProductName": "ZPUI",
echo     "CompanyName": "SuzucaRU",
echo     "LegalCopyright": "Copyright (c) 2026 SuzucaRU. All rights reserved."
echo   },
echo   "IconPath": "build\windows\icon.ico",
echo   "ManifestPath": "installer\app-manifest.xml"
echo }
    ) > versioninfo.json
    "%GOVI%" -platform-specific versioninfo.json >> "%BUILDLOG%" 2>&1
)
if not exist "%VERDIR%\x86" mkdir "%VERDIR%\x86"
if not exist "%VERDIR%\x64" mkdir "%VERDIR%\x64"
"%WAILS%" build -platform windows/386 -s -o ZPUI.exe -nopackage -ldflags "-s -w -H windowsgui -X main.version=%VERSION% -X zpui/internal/app.BuildNum=%BUILDNUM% -X zpui/internal/tgproxy.Version=%VER_TGPROXY% -X zpui/internal/app.ServerURL=%SERVER_URL% -X zpui/internal/zsvc.BundleVersion=%VER_SERVICE%" -trimpath >> "%BUILDLOG%" 2>&1
if errorlevel 1 (echo [ERROR] Wails x86 build failed & goto app_error)
copy /y "build\bin\ZPUI.exe" "%VERDIR%\x86\ZPUI.exe" > nul
"%WAILS%" build -platform windows/amd64 -s -o ZPUI.exe -nopackage -ldflags "-s -w -H windowsgui -X main.version=%VERSION% -X zpui/internal/app.BuildNum=%BUILDNUM% -X zpui/internal/tgproxy.Version=%VER_TGPROXY% -X zpui/internal/app.ServerURL=%SERVER_URL% -X zpui/internal/zsvc.BundleVersion=%VER_SERVICE%" -trimpath >> "%BUILDLOG%" 2>&1
if errorlevel 1 (echo [ERROR] Wails x64 build failed & goto app_error)
copy /y "build\bin\ZPUI.exe" "%VERDIR%\x64\ZPUI.exe" > nul
REM Служба — часть приложения (не компонент обновлений): 32-битный exe
REM в components\service обоих деревьев.
set "GOARCH=386"
if not exist "%VERDIR%\x86\components\service" mkdir "%VERDIR%\x86\components\service" 2>nul
if not exist "%VERDIR%\x64\components\service" mkdir "%VERDIR%\x64\components\service" 2>nul
go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=%VER_SERVICE%" -o "%VERDIR%\x86\components\service\ZPUI-Service.exe" .\cmd\service >> "%BUILDLOG%" 2>&1
set "GOARCH="
if errorlevel 1 (
    echo [WARN] ZPUI-Service.exe build failed >> "%BUILDLOG%"
    echo [WARN] ZPUI-Service.exe build failed
) else copy /y "%VERDIR%\x86\components\service\ZPUI-Service.exe" "%VERDIR%\x64\components\service\ZPUI-Service.exe" > nul
echo %VER_SERVICE% > "%VERDIR%\x86\components\service\version.txt"
echo %VER_SERVICE% > "%VERDIR%\x64\components\service\version.txt"
del /f /q "resource_windows_386.syso" "resource_windows_amd64.syso" "resource_windows_arm.syso" "resource_windows_arm64.syso" "versioninfo.json" 2>nul
copy /y "%VERDIR%\x64\ZPUI.exe" "%VERDIR%\ZPUI.exe" > nul
copy /y "%VERDIR%\x86\ZPUI.exe" "%VERDIR%\ZPUI-x86.exe" > nul
echo [4/4] versions.json...
powershell -NoProfile -Command "$j=[ordered]@{zpui='%VERSION%';build='%BUILDNUM%';tgproxy='%VER_TGPROXY%';service='%VER_SERVICE%';extension='%VER_EXT%';tray='%VER_TRAY%';smarttune='%VER_SMARTTUNE%'}|ConvertTo-Json; foreach($p in @('%VERDIR%\versions.json','%VERDIR%\x86\versions.json','%VERDIR%\x64\versions.json')){[IO.File]::WriteAllText($p,$j,(New-Object Text.UTF8Encoding $false))}" >> "%BUILDLOG%" 2>&1
echo ========================================
echo   App OK: dist\%VERSION%\ZPUI.exe + ZPUI-x86.exe (build #%BUILDNUM%)
echo   Next: bat\build-project.bat - full dist + Setup/Update
echo ========================================
echo   App build completed: %DATE% %TIME% >> "%BUILDLOG%"
timeout /t 3 /nobreak > nul
rmdir /s /q "%BUILDLOCK%" 2>nul
exit /b 0
:app_error
echo [ERROR] app build failed - see %BUILDLOG%
del /f /q "resource_windows_386.syso" "resource_windows_amd64.syso" "resource_windows_arm.syso" "resource_windows_arm64.syso" "versioninfo.json" 2>nul
rmdir /s /q "%BUILDLOCK%" 2>nul
exit /b 1

REM === project: полный дистрибутив dist\<ver> из ГОТОВОГО приложения
REM     (build.bat app) и готовых компонентов (батники в их папках) —
REM     плюс zapret/списки/ченджлог и Setup+Update. Не собирает ничего.
:project_entry
set "DIST=%BAT_DIR%dist"
set "VERDIR=%DIST%\%VERSION%"
set "BUILDLOG=%DIST%\project-%VERSION%.log"
if not exist "%VERDIR%\x86\ZPUI.exe" goto project_noapp
if not exist "%VERDIR%\x64\ZPUI.exe" goto project_noapp
echo ========================================
echo   ZPUI Project Assembly v%VERSION%
echo ========================================
echo ================================================ > "%BUILDLOG%"
echo   ZPUI Project Assembly Log  v%VERSION%           >> "%BUILDLOG%"
echo ================================================ >> "%BUILDLOG%"

echo [1/6] Components from their build folders...
for %%a in (x86 x64) do (
    mkdir "%VERDIR%\%%a\components\service" 2>nul
    mkdir "%VERDIR%\%%a\components\tray" 2>nul
    mkdir "%VERDIR%\%%a\components\tgproxy" 2>nul
    mkdir "%VERDIR%\%%a\components\extension" 2>nul
    mkdir "%VERDIR%\%%a\components\smarttune" 2>nul
)
REM --- service уже в деревьях (build.bat app собирает её вместе с приложением)
if not exist "%VERDIR%\x86\components\service\ZPUI-Service.exe" echo   [WARN] ZPUI-Service.exe missing - run "build.bat app"
echo %VER_SERVICE% > "%VERDIR%\x86\components\service\version.txt" 2>nul
echo %VER_SERVICE% > "%VERDIR%\x64\components\service\version.txt" 2>nul
REM --- tray (ZPUI-Tray\build\<ver>: amd64 в корне + ZPUI-Tray-x86.exe)
set "TRAY_SRC=%BAT_DIR%..\ZPUI-Tray\build\%VER_TRAY%"
if exist "%TRAY_SRC%\ZPUI-Tray.exe" (
    copy /y "%TRAY_SRC%\ZPUI-Tray.exe" "%VERDIR%\x64\components\tray\ZPUI-Tray.exe" > nul
    if exist "%TRAY_SRC%\ZPUI-Tray-x86.exe" (
        copy /y "%TRAY_SRC%\ZPUI-Tray-x86.exe" "%VERDIR%\x86\components\tray\ZPUI-Tray.exe" > nul
    ) else echo   [WARN] ZPUI-Tray-x86.exe missing - x86 tree has no tray
    if exist "%TRAY_SRC%\index.html" (
        copy /y "%TRAY_SRC%\index.html" "%VERDIR%\x86\components\tray\index.html" > nul
        copy /y "%TRAY_SRC%\index.html" "%VERDIR%\x64\components\tray\index.html" > nul
    )
    echo %VER_TRAY% > "%VERDIR%\x86\components\tray\version.txt"
    echo %VER_TRAY% > "%VERDIR%\x64\components\tray\version.txt"
    echo   [OK] tray v%VER_TRAY%
) else echo   [WARN] tray not built - run ZPUI-Tray\build.bat
REM --- tgproxy (ZPUI-TgProxy\build\<ver>: amd64 в корне + x86\)
set "TG_SRC=%BAT_DIR%..\ZPUI-TgProxy\build\%VER_TGPROXY%"
if exist "%TG_SRC%\ZPUI-TgProxy.exe" (
    copy /y "%TG_SRC%\ZPUI-TgProxy.exe" "%VERDIR%\x64\components\tgproxy\ZPUI-TgProxy.exe" > nul
    if exist "%TG_SRC%\x86\ZPUI-TgProxy.exe" (
        copy /y "%TG_SRC%\x86\ZPUI-TgProxy.exe" "%VERDIR%\x86\components\tgproxy\ZPUI-TgProxy.exe" > nul
    ) else (
        copy /y "%TG_SRC%\ZPUI-TgProxy.exe" "%VERDIR%\x86\components\tgproxy\ZPUI-TgProxy.exe" > nul
        echo   [WARN] tgproxy x86 missing - amd64 exe placed into x86 tree
    )
    echo %VER_TGPROXY% > "%VERDIR%\x86\components\tgproxy\version.txt" 2>nul
    echo %VER_TGPROXY% > "%VERDIR%\x64\components\tgproxy\version.txt" 2>nul
    echo   [OK] tgproxy v%VER_TGPROXY%
) else echo   [WARN] tgproxy not built - run ZPUI-TgProxy\build.bat
REM --- extension (ZPUI-Extension\build\<ver>)
set "EXT_SRC=%BAT_DIR%..\ZPUI-Extension\build\%VER_EXT%\zpui-extension.crx"
if exist "%EXT_SRC%" (
    copy /y "%EXT_SRC%" "%VERDIR%\x64\components\extension\zpui-extension.crx" > nul
    copy /y "%EXT_SRC%" "%VERDIR%\x86\components\extension\zpui-extension.crx" > nul
    echo   [OK] extension v%VER_EXT%
) else echo   [WARN] extension not built - run ZPUI-Extension\build.bat
REM --- smarttune (данные, ZPUI-SmartTune\build\<ver>)
set "ST_SRC=%BAT_DIR%..\ZPUI-SmartTune\build\%VER_SMARTTUNE%"
if exist "%ST_SRC%\ZPUI-SmartTune.exe" (
    for %%a in (x86 x64) do (
        mkdir "%VERDIR%\%%a\components\smarttune" 2>nul
        copy /y "%ST_SRC%\ZPUI-SmartTune.exe" "%VERDIR%\%%a\components\smarttune\ZPUI-SmartTune.exe" > nul
        if exist "%ST_SRC%\auto.json" copy /y "%ST_SRC%\auto.json" "%VERDIR%\%%a\components\smarttune\auto.json" > nul
        if exist "%BAT_DIR%internal\smarttune\rules.json" copy /y "%BAT_DIR%internal\smarttune\rules.json" "%VERDIR%\%%a\components\smarttune\rules.json" > nul
        echo %VER_SMARTTUNE% > "%VERDIR%\%%a\components\smarttune\version.txt"
    )
    echo   [OK] smarttune v%VER_SMARTTUNE%
) else echo   [WARN] smarttune not built - run ZPUI-SmartTuneuild.bat

echo [2/6] wintun driver...
if exist "components\wintun\wintun_386.dll" (
    for %%a in (x86 x64) do (
        mkdir "%VERDIR%\%%a\components\wintun" 2>nul
        copy /y "components\wintun\wintun_*.dll" "%VERDIR%\%%a\components\wintun\" > nul
    )
    echo   [OK] wintun copied
) else echo   [WARN] components\wintun DLLs not found - VPN unavailable

echo [3/6] Project files (changelog, lists, zapret)...
if exist "%BAT_DIR%CHANGELOG.md" copy /y "%BAT_DIR%CHANGELOG.md" "%VERDIR%\CHANGELOG.md" > nul
if exist "%BAT_DIR%.agents\skills\zpui-mcp\SKILL.md" (
    for %%a in (x86 x64) do (
        mkdir "%VERDIR%\%%a\skills\zpui-mcp" 2>nul
        copy /y "%BAT_DIR%.agents\skills\zpui-mcp\SKILL.md" "%VERDIR%\%%a\skills\zpui-mcp\SKILL.md" > nul
    )
)
if exist "%BAT_DIR%build\zapret\bin\winws.exe" (
    for %%a in (x86 x64) do xcopy /e /i /y /q "%BAT_DIR%build\zapret" "%VERDIR%\%%a\zapret" > nul
    echo   [OK] zapret copied from build/zapret/
) else (
    echo   [WARN] build\zapret not found - installer ships without engine
    for %%a in (x86 x64) do if not exist "%VERDIR%\%%a\zapret\bin" mkdir "%VERDIR%\%%a\zapret\bin"
)
if exist "%BAT_DIR%build\zapret\version.txt" for %%a in (x86 x64) do copy /y "%BAT_DIR%build\zapret\version.txt" "%VERDIR%\%%a\zapret\version.txt" > nul 2>nul
if exist "%BAT_DIR%telegram_links.txt" for %%a in (x86 x64) do copy /y "%BAT_DIR%telegram_links.txt" "%VERDIR%\%%a\telegram_links.txt" > nul
if exist "%BAT_DIR%build\domains.txt" for %%a in (x86 x64) do copy /y "%BAT_DIR%build\domains.txt" "%VERDIR%\%%a\domains.txt" > nul
powershell -NoProfile -ExecutionPolicy Bypass -File "%BAT_DIR%tools\update-lists.ps1" >> "%BUILDLOG%" 2>&1
if exist "%BAT_DIR%skip-resources-system.txt" for %%a in (x86 x64) do copy /y "%BAT_DIR%skip-resources-system.txt" "%VERDIR%\%%a\skip-resources-system.txt" > nul
for %%f in (dns-providers.json autoselect.json) do (
    if exist "%BAT_DIR%build\lists\%%f" for %%a in (x86 x64) do copy /y "%BAT_DIR%build\lists\%%f" "%VERDIR%\%%a\%%f" > nul
)
if exist "%BAT_DIR%build\adguard_filter.txt" for %%a in (x86 x64) do copy /y "%BAT_DIR%build\adguard_filter.txt" "%VERDIR%\%%a\adguard_filter.txt" > nul
if exist "%VERDIR%\x86\zapret\bin\winws.exe" (
    for %%a in (x86 x64) do powershell -NoProfile -Command "$h=(Get-FileHash '%VERDIR%\%%a\zapret\bin\winws.exe' -Algorithm SHA256).Hash.ToLower(); [IO.File]::WriteAllText('%VERDIR%\%%a\zapret\checksum.sha256',$h,(New-Object Text.UTF8Encoding $false))"
    echo   [OK] zapret checksums
)
REM Корневой checksums.sha256 (Яндекс-фолбэк): хеши обоих exe приложения.
powershell -NoProfile -Command "$d='%VERDIR%'; $sb=''; foreach($f in 'ZPUI.exe','ZPUI-x86.exe'){ $p=Join-Path $d $f; if(Test-Path $p){ $h=(Get-FileHash $p -Algorithm SHA256).Hash.ToLower(); $sz=(Get-Item $p).Length; $sb+=\"$h  $f ($sz bytes)`r`n\" } }; [IO.File]::WriteAllText((Join-Path $d 'checksums.sha256'),$sb,(New-Object Text.UTF8Encoding $false))"

echo [4/6] Component checksums...
powershell -NoProfile -Command "$d='%VERDIR%'; foreach($a in 'x86','x64'){ foreach($rel in @('components\service\ZPUI-Service.exe','components\tgproxy\ZPUI-TgProxy.exe')){ $p=Join-Path $d ($a+'\'+$rel); if(Test-Path $p){ $h=(Get-FileHash $p -Algorithm SHA256).Hash.ToLower(); [IO.File]::WriteAllText((Join-Path $d ($a+'\'+(Split-Path $rel -Parent)+'\checksum.sha256')),$h,(New-Object Text.UTF8Encoding $false)) } } }" >> "%BUILDLOG%" 2>&1
echo   [OK] component checksums

echo [5/6] Installers (Setup + Update)...
call :do_installers
if errorlevel 1 (
    rmdir /s /q "%BUILDLOCK%" 2>nul
    exit /b 1
)
echo [6/6] Done.
echo ========================================
echo   Project OK: dist\%VERSION%\ (Setup + Update + payload)
echo ========================================
echo   Project assembly completed: %DATE% %TIME% >> "%BUILDLOG%"
timeout /t 3 /nobreak > nul
rmdir /s /q "%BUILDLOCK%" 2>nul
exit /b 0

:project_noapp
echo [ERROR] dist\%VERSION%\x86\ZPUI.exe / x64\ZPUI.exe not found
echo         Build the app first: build.bat app  (or bat\build-app.bat)
rmdir /s /q "%BUILDLOCK%" 2>nul
exit /b 1

REM === repack: пересборка ТОЛЬКО Setup/Update из уже собранного dist\<ver> ===
REM     Сценарий владельца (06.12): поменяли компонент -> build.bat <id> ->
REM     repack. Приложение (Wails/фронтенд) НЕ пересобирается — берётся
REM     ZPUI.exe прошлой полной сборки. Быстро: go build трёх мелких exe +
REM     упаковка payload.
:repack_entry
set "DIST=%BAT_DIR%dist"
set "VERDIR=%DIST%\%VERSION%"
set "BUILDLOG=%DIST%\repack-%VERSION%.log"
if not exist "%VERDIR%\x86\ZPUI.exe" goto repack_noapp
if not exist "%VERDIR%\x64\ZPUI.exe" goto repack_noapp
if not exist "%VERDIR%\x64\components\tgproxy\ZPUI-TgProxy.exe" (
    echo [WARN] tgproxy component not in dist\%VERSION% - installer will ship without Telegram bridge >> "%BUILDLOG%"
    echo [WARN] tgproxy component not in dist\%VERSION% - installer will ship without Telegram bridge
)
set "GOVI="
where goversioninfo > nul 2>&1 && for /f "delims=" %%A in ('where goversioninfo') do (set "GOVI=%%A")
if not defined GOVI if exist "%USERPROFILE%\go\bin\goversioninfo.exe" set "GOVI=%USERPROFILE%\go\bin\goversioninfo.exe"
if not defined GOVI (
    echo [ERROR] goversioninfo not found - install with: go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest
    rmdir /s /q "%BUILDLOCK%" 2>nul
    exit /b 1
)
echo ========================================
echo   ZPUI Repack Installers v%VERSION%
echo   %DATE% %TIME% - app exe reused, no Wails rebuild
echo ========================================
echo ================================================ > "%BUILDLOG%"
echo   ZPUI Repack Log  v%VERSION%                    >> "%BUILDLOG%"
echo   %DATE% %TIME%                                   >> "%BUILDLOG%"
echo ================================================ >> "%BUILDLOG%"
call :do_installers
if errorlevel 1 (
    rmdir /s /q "%BUILDLOCK%" 2>nul
    exit /b 1
)
echo ========================================
echo   Repack OK: dist\%VERSION%\ZPUI-Setup-%VERSION%.exe + ZPUI-Update-%VERSION%.exe
echo ========================================
echo   Repack completed: %DATE% %TIME% >> "%BUILDLOG%"
timeout /t 3 /nobreak > nul
rmdir /s /q "%BUILDLOCK%" 2>nul
exit /b 0

:repack_noapp
echo [ERROR] dist\%VERSION%\x86\ZPUI.exe / x64\ZPUI.exe not found - run "build.bat full" first
rmdir /s /q "%BUILDLOCK%" 2>nul
exit /b 1

:tray_front
REM --- Панель трея: React+Vite сборка из соседнего проекта ../ZPUI-Tray
REM     (самодостаточный dist/index.html). НЕ валит сборку: при ошибке
REM     остаётся предыдущая embed-копия.
if not exist "%BAT_DIR%..\ZPUI-Tray\package.json" (
    echo [WARN] ZPUI-Tray sources not found - panel embed stays as-is >> "%BUILDLOG%"
    echo [WARN] ZPUI-Tray sources not found - panel embed stays as-is
    goto :eof
)
echo   [..] Building ZPUI-Tray panel...
pushd "%BAT_DIR%..\ZPUI-Tray"
call npm install --silent 2>nul
call npm run build
set "TRAYFRONT_RC=!errorlevel!"
popd
if not "!TRAYFRONT_RC!"=="0" (
    echo [WARN] ZPUI-Tray panel build failed - panel embed stays as-is >> "%BUILDLOG%"
    echo [WARN] ZPUI-Tray panel build failed - panel embed stays as-is
    goto :eof
)
if exist "%BAT_DIR%..\ZPUI-Tray\dist\index.html" (
    copy /y "%BAT_DIR%..\ZPUI-Tray\dist\index.html" "%BAT_DIR%internal\tray\assets\index.html" > nul
    copy /y "%BAT_DIR%..\ZPUI-Tray\dist\index.html" "%BAT_DIR%cmd\trayapp\assets\index.html" > nul
    echo   [OK] ZPUI-Tray panel -^> internal\tray\assets + cmd\trayapp\assets >> "%BUILDLOG%"
    echo   [OK] ZPUI-Tray panel copied to internal\tray\assets + cmd\trayapp\assets
)
goto :eof

:comp_manifest
go run ./cmd/buildtool manifest --component %~1 --version %~2 --root "%BAT_DIR:~0,-1%"
if errorlevel 1 echo [WARN] component manifest/version.txt failed for %~1
goto :eof

:find_wails
set "WAILS="
for /f "delims=" %%A in ('where wails 2^>nul') do if not defined WAILS set "WAILS=%%A"
if defined WAILS goto :eof
if exist "%USERPROFILE%\go\bin\wails.exe" set "WAILS=%USERPROFILE%\go\bin\wails.exe"
goto :eof

:comp_error
echo [ERROR] component build failed
rmdir /s /q "%BUILDLOCK%" 2>nul
exit /b 1

:comp_finish
echo.
echo   Component output: %CDIST%
echo.
rmdir /s /q "%BUILDLOCK%" 2>nul
exit /b 0

REM === Subroutine: generate version info syso ===
:gen_syso
set "MOD_NAME=%~1"
set "MOD_VER=%~2"
set "MOD_DESC=%~3"
for /f "tokens=1-3 delims=." %%a in ("%MOD_VER%") do (
    set "MOD_MAJ=%%a"
    set "MOD_MIN=%%b"
    set "MOD_PAT=%%c"
)
if not defined MOD_MAJ set "MOD_MAJ=0"
if not defined MOD_MIN set "MOD_MIN=0"
if not defined MOD_PAT set "MOD_PAT=0"
pushd "cmd\%MOD_NAME%"
(
echo {
echo   "FixedFileInfo": {
echo     "FileVersion": {"Major": %MOD_MAJ%, "Minor": %MOD_MIN%, "Patch": %MOD_PAT%, "Build": 0},
echo     "ProductVersion": {"Major": %PROD_MAJ%, "Minor": %PROD_MIN%, "Patch": %PROD_PAT%, "Build": 0}
echo   },
echo   "StringFileInfo": {
echo     "FileDescription": "%MOD_DESC%",
echo     "OriginalFilename": "ZPUI-%MOD_NAME%.exe",
echo     "ProductName": "ZPUI",
echo     "CompanyName": "SuzucaRU",
echo     "LegalCopyright": "Copyright (c) 2026 SuzucaRU. All rights reserved."
echo   },
echo   "IconPath": "..\\..\\build\\windows\\icon.ico"
echo }
) > versioninfo.json
"%GOVI%" -platform-specific versioninfo.json 2>nul
popd
if exist "cmd\%MOD_NAME%\resource_windows_386.syso" (
    echo   [OK] %MOD_NAME% syso ^(v%MOD_VER%^)
) else (
    echo   [WARN] %MOD_NAME% syso generation failed
)
goto :eof
REM === Subroutine: installers (payload + Setup/Update) — общий код full и repack.
REM     Требует готовые %VERDIR%\x86\ZPUI.exe и x64\ZPUI.exe, %VERSION%, %BUILDLOG%.
REM     Любой сбой — exit /b 1: вызывающий (full/repack) видит errorlevel и умирает.
:do_installers
echo [10/10] Wails installers >> "%BUILDLOG%"
set "INSTPACK=%BAT_DIR%build\instpack"
if exist "%INSTPACK%" rmdir /s /q "%INSTPACK%"
mkdir "%INSTPACK%" 2>nul
REM --- uninstall.exe: 32-битный, запускается на любой Windows; в корень пакета
set GOOS=windows
set GOARCH=386
if not exist "%INSTPACK%" mkdir "%INSTPACK%"
go build -trimpath -tags desktop,production -ldflags "-s -w -H windowsgui -X main.version=%VERSION%" -o "%INSTPACK%\uninstall.exe" .\cmd\uninstall >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] uninstall.exe build failed >> "%BUILDLOG%"
    echo [ERROR] uninstall.exe build failed
) else (
    echo   [OK] uninstall.exe
    echo   [OK] uninstall.exe >> "%BUILDLOG%"
)

REM --- payload.zip: два пакета. Полный, с запретом — установщику; обновлятору
REM     --- без zapret: запрет ставится/обновляется только приложением,
REM     обновлятор его не содержит и не трогает.
mkdir "%INSTPACK%\x86" 2>nul
mkdir "%INSTPACK%\x64" 2>nul
xcopy /e /i /y "%VERDIR%\x86" "%INSTPACK%\x86\" > nul 2>nul
xcopy /e /i /y "%VERDIR%\x64" "%INSTPACK%\x64\" > nul 2>nul
copy /y "%BAT_DIR%README.md" "%INSTPACK%\" > nul 2>nul
copy /y "%BAT_DIR%LICENSE" "%BAT_DIR%cmd\setup\license.txt" > nul 2>nul
copy /y "%BAT_DIR%CHANGELOG.md" "%BAT_DIR%cmd\updater\changelog.txt" > nul 2>nul
copy /y "%BAT_DIR%CHANGELOG.md" "%BAT_DIR%cmd\setup\changelog.txt" > nul 2>nul
copy /y "%BAT_DIR%LICENSE" "%INSTPACK%\" > nul 2>nul
powershell -NoProfile -Command "Compress-Archive -Path '%INSTPACK%\*' -DestinationPath '%BAT_DIR%cmd\setup\payload.zip' -Force" >> "%BUILDLOG%" 2>&1
REM --- Setup несёт запрет (zapret1 Flowseal); для пакета обновлятора запрет
REM --- вырезается ниже перед упаковкой.
if exist "%INSTPACK%\x86\zapret" rmdir /s /q "%INSTPACK%\x86\zapret"
if exist "%INSTPACK%\x64\zapret" rmdir /s /q "%INSTPACK%\x64\zapret"
powershell -NoProfile -Command "Compress-Archive -Path '%INSTPACK%\*' -DestinationPath '%BAT_DIR%cmd\updater\payload.zip' -Force" >> "%BUILDLOG%" 2>&1

REM --- ГАРД: в пакете обновлятора запрета быть не должно никогда (запрет
REM --- ставится только установщиком). rmdir мог молча не сработать на
REM --- залоченном файле — тогда сборка обязана упасть здесь.
powershell -NoProfile -Command "Add-Type -AssemblyName System.IO.Compression.FileSystem; $z=[IO.Compression.ZipFile]::OpenRead('%BAT_DIR%cmd\updater\payload.zip'); $hit=@($z.Entries | Where-Object { $_.FullName -match 'zapret' }); $z.Dispose(); if($hit.Count -gt 0){ Write-Output ('[ERROR] updater payload contains zapret: ' + $hit[0].FullName); exit 1 }" > nul 2>nul
if errorlevel 1 (
    echo   [ERROR] updater payload.zip contains zapret - updater must NEVER ship zapret
    echo [ERROR] updater payload.zip contains zapret >> "%BUILDLOG%"
    if exist "%INSTPACK%" rmdir /s /q "%INSTPACK%"
    exit /b 1
)
echo   [OK] updater payload verified: no zapret inside
echo   [OK] updater payload verified: no zapret inside >> "%BUILDLOG%"

REM --- ГАРД (инверсия): в пакете установщика запрет ОБЯЗАН быть — приложение
REM --- стартует без скачивания только при наличии движка на диске.
REM --- ПРИМЕЧАНИЕ: Compress-Archive пишет пути с обратными слешами — регулярка
REM --- принимает оба разделителя, иначе гард ложно падает.
powershell -NoProfile -Command "Add-Type -AssemblyName System.IO.Compression.FileSystem; $z=[IO.Compression.ZipFile]::OpenRead('%BAT_DIR%cmd\setup\payload.zip'); $hit=@($z.Entries | Where-Object { $_.FullName -match 'zapret[\\/]bin[\\/]winws\.exe$' }); $z.Dispose(); if($hit.Count -eq 0){ Write-Output '[ERROR] setup payload has no zapret/bin/winws.exe'; exit 1 }" > nul 2>nul
if errorlevel 1 (
    echo   [ERROR] setup payload.zip contains no zapret - installer must ship zapret
    echo [ERROR] setup payload.zip contains no zapret >> "%BUILDLOG%"
    if exist "%INSTPACK%" rmdir /s /q "%INSTPACK%"
    exit /b 1
)
echo   [OK] setup payload verified: zapret inside
echo   [OK] setup payload verified: zapret inside >> "%BUILDLOG%"
if exist "%BAT_DIR%cmd\setup\payload.zip" (
    echo   [OK] payload.zip packed - setup with zapret, updater without
    echo   [OK] payload.zip packed - setup with zapret, updater without >> "%BUILDLOG%"
)

REM --- ГАРД: если компонент tgproxy собирался, он обязан быть в payload.
REM --- Установщик без моста Telegram = молчаливый баг (случалось на гонке сборок).
if "%TGPROXY_BUILT%"=="1" (
    powershell -NoProfile -Command "Add-Type -AssemblyName System.IO.Compression.FileSystem; $z=[IO.Compression.ZipFile]::OpenRead('%BAT_DIR%cmd\setup\payload.zip'); $hit=@($z.Entries | Where-Object { $_.FullName -like '*tgproxy/ZPUI-TgProxy.exe' -or $_.FullName -like '*tgproxy\ZPUI-TgProxy.exe' }); $z.Dispose(); if($hit.Count -eq 0){ exit 1 }" > nul 2>nul
    if errorlevel 1 (
        echo [ERROR] setup payload has no ZPUI-TgProxy.exe - installer would ship without Telegram bridge
        echo [ERROR] setup payload has no ZPUI-TgProxy.exe >> "%BUILDLOG%"
        rmdir /s /q "%BUILDLOCK%" 2>nul
        exit /b 1
    )
    echo   [OK] setup payload contains tgproxy component
    echo   [OK] setup payload contains tgproxy component >> "%BUILDLOG%"
) else (
    echo [ERROR] payload.zip packing failed >> "%BUILDLOG%"
    echo [ERROR] payload.zip packing failed
)

REM --- ресурсы (иконка + версия + манифест админа) для трёх инсталляторов
for /f "tokens=1-4 delims=." %%a in ("%VERSION%") do (
    set "IV_MAJ=%%a"
    set "IV_MIN=%%b"
    set "IV_PAT=%%c"
)
if not defined IV_MAJ set "IV_MAJ=0"
if not defined IV_MIN set "IV_MIN=0"
if not defined IV_PAT set "IV_PAT=0"
for %%m in (setup updater uninstall) do (
    pushd "cmd\%%m"
    (
echo {
echo   "FixedFileInfo": {
echo     "FileVersion": {"Major": %IV_MAJ%, "Minor": %IV_MIN%, "Patch": %IV_PAT%, "Build": 0},
echo     "ProductVersion": {"Major": %IV_MAJ%, "Minor": %IV_MIN%, "Patch": %IV_PAT%, "Build": 0}
echo   },
echo   "StringFileInfo": {
echo     "FileDescription": "ZPUI %%m",
echo     "OriginalFilename": "ZPUI-%%m.exe",
echo     "ProductName": "ZPUI",
echo     "CompanyName": "SuzucaRU",
echo     "LegalCopyright": "Copyright (c) 2026 SuzucaRU. All rights reserved."
echo   },
echo   "IconPath": "..\\..\\build\\windows\\icon.ico",
echo   "ManifestPath": "..\\..\\installer\\manifest.xml"
echo }
    ) > versioninfo.json
    "%GOVI%" -platform-specific versioninfo.json >> "%BUILDLOG%" 2>&1
    if exist "resource_windows_386.syso" (
        echo   [OK] %%m syso resources
        echo   [OK] %%m syso resources >> "%BUILDLOG%"
    ) else (
        echo [ERROR] %%m syso generation failed - exe will have no icon >> "%BUILDLOG%"
        echo [ERROR] %%m syso generation failed - exe will have no icon
    )
    popd
)

REM --- сборка (32-битные exe — запускаются на любой Windows)
go build -trimpath -tags desktop,production -ldflags "-s -w -H windowsgui -X main.version=%VERSION%" -o "%VERDIR%\ZPUI-Setup-%VERSION%.exe" .\cmd\setup >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] ZPUI-Setup build failed >> "%BUILDLOG%"
    echo [ERROR] ZPUI-Setup build failed
) else (
    echo   [OK] ZPUI-Setup-%VERSION%.exe
    echo   [OK] ZPUI-Setup-%VERSION%.exe >> "%BUILDLOG%"
    powershell -NoProfile -Command "$p='%VERDIR%\ZPUI-Setup-%VERSION%.exe'; $c='%VERDIR%\checksums.sha256'; $h=(Get-FileHash $p -Algorithm SHA256).Hash.ToLower(); $sz=(Get-Item $p).Length; Add-Content -Path $c -Value ($h+'  ZPUI-Setup-%VERSION%.exe ('+$sz+' bytes)')"
    echo   [OK] installer checksum appended to checksums.sha256
    echo   [OK] installer checksum appended >> "%BUILDLOG%"
)

go build -trimpath -tags desktop,production -ldflags "-s -w -H windowsgui -X main.version=%VERSION%" -o "%VERDIR%\ZPUI-Update-%VERSION%.exe" .\cmd\updater >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] ZPUI-Update build failed >> "%BUILDLOG%"
    echo [ERROR] ZPUI-Update build failed
) else (
    echo   [OK] ZPUI-Update-%VERSION%.exe
    echo   [OK] ZPUI-Update-%VERSION%.exe >> "%BUILDLOG%"
    powershell -NoProfile -Command "$p='%VERDIR%\ZPUI-Update-%VERSION%.exe'; $c='%VERDIR%\checksums.sha256'; $h=(Get-FileHash $p -Algorithm SHA256).Hash.ToLower(); $sz=(Get-Item $p).Length; Add-Content -Path $c -Value ($h+'  ZPUI-Update-%VERSION%.exe ('+$sz+' bytes)')"
    echo   [OK] updater checksum appended to checksums.sha256
    echo   [OK] updater checksum appended >> "%BUILDLOG%"
)

REM syso больше не нужны
del /f /q "cmd\setup\resource_windows_386.syso" "cmd\setup\resource_windows_amd64.syso" "cmd\setup\resource_windows_arm.syso" "cmd\setup\resource_windows_arm64.syso" "cmd\setup\versioninfo.json" 2>nul
del /f /q "cmd\updater\resource_windows_386.syso" "cmd\updater\resource_windows_amd64.syso" "cmd\updater\resource_windows_arm.syso" "cmd\updater\resource_windows_arm64.syso" "cmd\updater\versioninfo.json" 2>nul
del /f /q "cmd\uninstall\resource_windows_386.syso" "cmd\uninstall\resource_windows_amd64.syso" "cmd\uninstall\resource_windows_arm.syso" "cmd\uninstall\resource_windows_arm64.syso" "cmd\uninstall\versioninfo.json" 2>nul
set "GOARCH="

REM NSIS-инсталляторы выведены из эксплуатации: ZPUI-Setup/ZPUI-Update
REM собираются выше как Wails-приложения (cmd/setup, cmd/updater).
echo.
goto :eof
