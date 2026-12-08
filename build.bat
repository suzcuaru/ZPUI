@echo off
setlocal enabledelayedexpansion

set "BAT_DIR=%~dp0"
cd /d "%BAT_DIR%"

set "VERSION="
set "VER_TGPROXY="
set "VER_SERVICE="
set "VER_EXT="
set "SERVER_URL="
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
    if "!key!"=="tgproxy" set "VER_TGPROXY=!val!"
    if "!key!"=="service" set "VER_SERVICE=!val!"
    if "!key!"=="extension" set "VER_EXT=!val!"
    if "!key!"=="server" set "SERVER_URL=!val!"
)
if not defined VERSION (
    echo [ERROR] zpui version not found in versions.txt
    exit /b 1
)
if not defined VER_SERVICE set "VER_SERVICE=1.0.0"
if not defined VER_EXT set "VER_EXT=1.0.0"

REM tgproxy version from upstream source when available
if exist "%BAT_DIR%..\ZPUI-TgProxy\tg-ws-proxy\proxy\__init__.py" (
    for /f "usebackq delims=" %%V in (`python "%BAT_DIR%..\ZPUI-TgProxy\integration\upstream_version.py" 2^>nul`) do set "VER_TGPROXY=%%V"
)
if not defined VER_TGPROXY set "VER_TGPROXY=0.0.0"

set "DIST=%BAT_DIR%dist"
set "VERDIR=%DIST%\%VERSION%"
set "BUILDLOG=%DIST%\build-%VERSION%.log"
if not exist "%DIST%" mkdir "%DIST%"

echo ========================================
echo   ZPUI App Build v%VERSION% (x86 + x64)
echo ========================================
echo ================================================ > "%BUILDLOG%"
echo   ZPUI App Build Log  v%VERSION%                  >> "%BUILDLOG%"
echo   %DATE% %TIME%                                    >> "%BUILDLOG%"
echo ================================================ >> "%BUILDLOG%"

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
if errorlevel 1 (popd & echo [ERROR] frontend build failed - see %BUILDLOG% & exit /b 1)
popd

REM Tray panel is part of the app: its bundle is embedded into the exe
REM (internal\traypanel\assets), so it is rebuilt together with the frontend.
if exist "%BAT_DIR%..\ZPUI-Tray\build.bat" (
    pushd "%BAT_DIR%..\ZPUI-Tray"
    call build.bat >> "%BUILDLOG%" 2>&1
    set "TRAY_ERR=!errorlevel!"
    popd
    if not "!TRAY_ERR!"=="0" (echo [ERROR] tray panel build failed - see %BUILDLOG% & exit /b 1)
) else (
    echo [WARN] ZPUI-Tray not found - panel embed left as is
)

echo [2/4] Wails CLI...
set "WAILS="
for /f "delims=" %%A in ('where wails 2^>nul') do if not defined WAILS set "WAILS=%%A"
if not defined WAILS if exist "%USERPROFILE%\go\bin\wails.exe" set "WAILS=%USERPROFILE%\go\bin\wails.exe"
if not defined WAILS (
    echo [ERROR] wails CLI not found
    exit /b 1
)
set "GOVI="
for /f "delims=" %%A in ('where goversioninfo 2^>nul') do if not defined GOVI set "GOVI=%%A"
if not defined GOVI if exist "%USERPROFILE%\go\bin\goversioninfo.exe" set "GOVI=%USERPROFILE%\go\bin\goversioninfo.exe"

echo [3/4] ZPUI.exe x86 + x64...
for /f "tokens=1-3 delims=." %%a in ("%VERSION%") do (
    set "PROD_MAJ=%%a"
    set "PROD_MIN=%%b"
    set "PROD_PAT=%%c"
)
if not defined PROD_MAJ set "PROD_MAJ=0"
if not defined PROD_MIN set "PROD_MIN=0"
if not defined PROD_PAT set "PROD_PAT=0"
if not defined GOVI (
    echo [ERROR] goversioninfo not found. Install: go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest
    exit /b 1
)
(
echo {
echo   "FixedFileInfo": {
echo     "FileVersion": {"Major": %PROD_MAJ%, "Minor": %PROD_MIN%, "Patch": %PROD_PAT%, "Build": 0},
echo     "ProductVersion": {"Major": %PROD_MAJ%, "Minor": %PROD_MIN%, "Patch": %PROD_PAT%, "Build": 0}
echo   },
echo   "StringFileInfo": {
echo     "FileDescription": "ZPUI - Zapret DPI bypass controller",
echo     "OriginalFilename": "ZPUI.exe",
echo     "ProductName": "ZPUI",
echo     "CompanyName": "SuzucaRU",
echo     "LegalCopyright": "Copyright (c) 2026 SuzucaRU. All rights reserved."
echo   },
echo   "IconPath": "build\\windows\\icon.ico",
echo   "ManifestPath": "installer\\app-manifest.xml"
echo }
) > versioninfo.json
"%GOVI%" -platform-specific versioninfo.json >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] versioninfo/resources generation failed - see %BUILDLOG%
    exit /b 1
)
if not exist "resource_windows_386.syso" (
    echo [ERROR] resource_windows_386.syso not generated - ZPUI.exe would ship without icon/version/manifest
    exit /b 1
)
if not exist "%VERDIR%\x86" mkdir "%VERDIR%\x86"
if not exist "%VERDIR%\x64" mkdir "%VERDIR%\x64"

"%WAILS%" build -platform windows/386 -s -o ZPUI.exe -nopackage -ldflags "-s -w -H windowsgui -X main.version=%VERSION% -X zpui/internal/app.BuildNum=%BUILDNUM% -X zpui/internal/tgproxy.Version=%VER_TGPROXY% -X zpui/internal/app.ServerURL=%SERVER_URL% -X zpui/internal/zsvc.BundleVersion=%VER_SERVICE%" -trimpath >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] Wails x86 build failed - see %BUILDLOG%
    del /f /q "resource_windows_386.syso" "resource_windows_amd64.syso" "resource_windows_arm.syso" "resource_windows_arm64.syso" "versioninfo.json" 2>nul
    exit /b 1
)
copy /y "build\bin\ZPUI.exe" "%VERDIR%\x86\ZPUI.exe" > nul

"%WAILS%" build -platform windows/amd64 -s -o ZPUI.exe -nopackage -ldflags "-s -w -H windowsgui -X main.version=%VERSION% -X zpui/internal/app.BuildNum=%BUILDNUM% -X zpui/internal/tgproxy.Version=%VER_TGPROXY% -X zpui/internal/app.ServerURL=%SERVER_URL% -X zpui/internal/zsvc.BundleVersion=%VER_SERVICE%" -trimpath >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] Wails x64 build failed - see %BUILDLOG%
    del /f /q "resource_windows_386.syso" "resource_windows_amd64.syso" "resource_windows_arm.syso" "resource_windows_arm64.syso" "versioninfo.json" 2>nul
    exit /b 1
)
copy /y "build\bin\ZPUI.exe" "%VERDIR%\x64\ZPUI.exe" > nul

REM ZPUI-Service (bundled 32-bit, copied to both arches)
set "GOOS=windows"
set "GOARCH=386"
if not exist "%VERDIR%\x86\components\service" mkdir "%VERDIR%\x86\components\service" 2>nul
if not exist "%VERDIR%\x64\components\service" mkdir "%VERDIR%\x64\components\service" 2>nul
go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=%VER_SERVICE%" -o "%VERDIR%\x86\components\service\ZPUI-Service.exe" .\cmd\service >> "%BUILDLOG%" 2>&1
set "GOARCH="
if errorlevel 1 (
    echo [WARN] ZPUI-Service.exe build failed - see %BUILDLOG%
) else (
    copy /y "%VERDIR%\x86\components\service\ZPUI-Service.exe" "%VERDIR%\x64\components\service\ZPUI-Service.exe" > nul
)
echo %VER_SERVICE%> "%VERDIR%\x86\components\service\version.txt"
echo %VER_SERVICE%> "%VERDIR%\x64\components\service\version.txt"

del /f /q "resource_windows_386.syso" "resource_windows_amd64.syso" "resource_windows_arm.syso" "resource_windows_arm64.syso" "versioninfo.json" 2>nul
copy /y "%VERDIR%\x64\ZPUI.exe" "%VERDIR%\ZPUI.exe" > nul
copy /y "%VERDIR%\x86\ZPUI.exe" "%VERDIR%\ZPUI-x86.exe" > nul

echo [4/4] versions.json...
powershell -NoProfile -Command "$j=[ordered]@{zpui='%VERSION%';build='%BUILDNUM%';tgproxy='%VER_TGPROXY%';service='%VER_SERVICE%';extension='%VER_EXT%'}|ConvertTo-Json; foreach($p in @('%VERDIR%\versions.json','%VERDIR%\x86\versions.json','%VERDIR%\x64\versions.json')){[IO.File]::WriteAllText($p,$j,(New-Object Text.UTF8Encoding $false))}" >> "%BUILDLOG%" 2>&1

echo ========================================
echo   App OK: dist\%VERSION%\ZPUI.exe + ZPUI-x86.exe (build #%BUILDNUM%)
echo   Next: build-project.bat
echo ========================================
echo   App build completed: %DATE% %TIME% >> "%BUILDLOG%"
exit /b 0

