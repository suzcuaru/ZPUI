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
set "BUILDLOG=%DIST%\project-%VERSION%.log"
if not exist "%DIST%" mkdir "%DIST%"

if not exist "%VERDIR%\x86\ZPUI.exe" (
    echo [ERROR] dist\%VERSION%\x86\ZPUI.exe not found
    echo         Run build.bat first.
    exit /b 1
)
if not exist "%VERDIR%\x64\ZPUI.exe" (
    echo [ERROR] dist\%VERSION%\x64\ZPUI.exe not found
    echo         Run build.bat first.
    exit /b 1
)

echo ========================================
echo   ZPUI Project Assembly v%VERSION%
echo ========================================
echo ================================================ > "%BUILDLOG%"
echo   ZPUI Project Assembly Log  v%VERSION%           >> "%BUILDLOG%"
echo   %DATE% %TIME%                                    >> "%BUILDLOG%"
echo ================================================ >> "%BUILDLOG%"

echo [1/5] Components...
for %%a in (x86 x64) do (
    mkdir "%VERDIR%\%%a\components\service" 2>nul
    mkdir "%VERDIR%\%%a\components\tgproxy" 2>nul
    mkdir "%VERDIR%\%%a\components\extension" 2>nul
)

REM --- service (built by build.bat app; pick up if missing)
if not exist "%VERDIR%\x86\components\service\ZPUI-Service.exe" (
    echo   [WARN] ZPUI-Service.exe missing in dist - run build.bat first
)
echo %VER_SERVICE%> "%VERDIR%\x86\components\service\version.txt"
echo %VER_SERVICE%> "%VERDIR%\x64\components\service\version.txt"

REM --- tgproxy
set "TG_SRC=%BAT_DIR%..\ZPUI-TgProxy\build\%VER_TGPROXY%"
if exist "%TG_SRC%\ZPUI-TgProxy.exe" (
    copy /y "%TG_SRC%\ZPUI-TgProxy.exe" "%VERDIR%\x64\components\tgproxy\ZPUI-TgProxy.exe" > nul
    if exist "%TG_SRC%\x86\ZPUI-TgProxy.exe" (
        copy /y "%TG_SRC%\x86\ZPUI-TgProxy.exe" "%VERDIR%\x86\components\tgproxy\ZPUI-TgProxy.exe" > nul
    ) else (
        copy /y "%TG_SRC%\ZPUI-TgProxy.exe" "%VERDIR%\x86\components\tgproxy\ZPUI-TgProxy.exe" > nul
        echo   [WARN] tgproxy x86 missing - amd64 exe placed into x86 tree
    )
    echo %VER_TGPROXY%> "%VERDIR%\x86\components\tgproxy\version.txt"
    echo %VER_TGPROXY%> "%VERDIR%\x64\components\tgproxy\version.txt"
    echo   [OK] tgproxy v%VER_TGPROXY%
) else (
    echo   [WARN] tgproxy not found at %TG_SRC% - skipped
)

REM --- extension
set "EXT_SRC=%BAT_DIR%..\ZPUI-Extension\build\%VER_EXT%\zpui-extension.crx"
if exist "%EXT_SRC%" (
    copy /y "%EXT_SRC%" "%VERDIR%\x64\components\extension\zpui-extension.crx" > nul
    copy /y "%EXT_SRC%" "%VERDIR%\x86\components\extension\zpui-extension.crx" > nul
    echo   [OK] extension v%VER_EXT%
) else (
    echo   [WARN] extension not found - skipped
)

echo [2/5] Project files (changelog, lists, zapret)...
if exist "%BAT_DIR%CHANGELOG.md" copy /y "%BAT_DIR%CHANGELOG.md" "%VERDIR%\CHANGELOG.md" > nul
if exist "%BAT_DIR%.agents\skills\zpui-mcp\SKILL.md" (
    for %%a in (x86 x64) do (
        mkdir "%VERDIR%\%%a\skills\zpui-mcp" 2>nul
        copy /y "%BAT_DIR%.agents\skills\zpui-mcp\SKILL.md" "%VERDIR%\%%a\skills\zpui-mcp\SKILL.md" > nul
    )
)

set "ZAPRET_ENGINE="
if exist "%BAT_DIR%build\zapret\bin\winws.exe" set "ZAPRET_ENGINE=winws.exe"
if exist "%BAT_DIR%build\zapret\bin\winws2.exe" set "ZAPRET_ENGINE=winws2.exe"
if defined ZAPRET_ENGINE (
    for %%a in (x86 x64) do xcopy /e /i /y /q "%BAT_DIR%build\zapret" "%VERDIR%\%%a\zapret" > nul
    echo   [OK] zapret copied from build/zapret/ - engine: !ZAPRET_ENGINE!
) else (
    echo   [WARN] build\zapret engine not found - installer ships without engine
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

set "ZAPRET_OUT="
if exist "%VERDIR%\x86\zapret\bin\winws.exe" set "ZAPRET_OUT=winws.exe"
if exist "%VERDIR%\x86\zapret\bin\winws2.exe" set "ZAPRET_OUT=winws2.exe"
if defined ZAPRET_OUT (
    for %%a in (x86 x64) do powershell -NoProfile -Command "$h=(Get-FileHash '%VERDIR%\%%a\zapret\bin\!ZAPRET_OUT!' -Algorithm SHA256).Hash.ToLower(); [IO.File]::WriteAllText('%VERDIR%\%%a\zapret\checksum.sha256',$h,(New-Object Text.UTF8Encoding $false))"
    echo   [OK] zapret checksums
)

echo [3/5] Checksums...
powershell -NoProfile -Command "$d='%VERDIR%'; $sb=''; foreach($f in 'ZPUI.exe','ZPUI-x86.exe'){ $p=Join-Path $d $f; if(Test-Path $p){ $h=(Get-FileHash $p -Algorithm SHA256).Hash.ToLower(); $sz=(Get-Item $p).Length; $sb+=\"$h  $f ($sz bytes)`r`n\" } }; [IO.File]::WriteAllText((Join-Path $d 'checksums.sha256'),$sb,(New-Object Text.UTF8Encoding $false))"
powershell -NoProfile -Command "$d='%VERDIR%'; foreach($a in 'x86','x64'){ foreach($rel in @('components\service\ZPUI-Service.exe','components\tgproxy\ZPUI-TgProxy.exe')){ $p=Join-Path $d ($a+'\'+$rel); if(Test-Path $p){ $h=(Get-FileHash $p -Algorithm SHA256).Hash.ToLower(); [IO.File]::WriteAllText((Join-Path $d ($a+'\'+(Split-Path $rel -Parent)+'\checksum.sha256')),$h,(New-Object Text.UTF8Encoding $false)) } } }" >> "%BUILDLOG%" 2>&1
echo   [OK] checksums

echo [4/5] Installers (Setup + Update)...
call :do_installers
if errorlevel 1 (
    echo [ERROR] installer build failed - see %BUILDLOG%
    exit /b 1
)

echo [5/5] Done.
echo ========================================
echo   Project OK: dist\%VERSION%\
echo   Setup:  %VERDIR%\ZPUI-Setup-%VERSION%.exe
echo   Update: %VERDIR%\ZPUI-Update-%VERSION%.exe
echo ========================================
echo   Project assembly completed: %DATE% %TIME% >> "%BUILDLOG%"
exit /b 0

:do_installers
set "GOVI="
for /f "delims=" %%A in ('where goversioninfo 2^>nul') do if not defined GOVI set "GOVI=%%A"
if not defined GOVI if exist "%USERPROFILE%\go\bin\goversioninfo.exe" set "GOVI=%USERPROFILE%\go\bin\goversioninfo.exe"
if not defined GOVI (
    echo [ERROR] goversioninfo not found. Install: go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest
    echo [ERROR] goversioninfo not found >> "%BUILDLOG%"
    exit /b 1
)

set "INSTPACK=%BAT_DIR%build\instpack"
if exist "%INSTPACK%" rmdir /s /q "%INSTPACK%"
mkdir "%INSTPACK%" 2>nul

REM uninstall.exe (32-bit, runs on any Windows)
set "GOOS=windows"
set "GOARCH=386"
go build -trimpath -tags desktop,production -ldflags "-s -w -H windowsgui -X main.version=%VERSION%" -o "%INSTPACK%\uninstall.exe" .\cmd\uninstall >> "%BUILDLOG%" 2>&1
set "GOARCH="
if errorlevel 1 (
    echo [ERROR] uninstall.exe build failed >> "%BUILDLOG%"
    echo [ERROR] uninstall.exe build failed
    exit /b 1
) else (
    echo   [OK] uninstall.exe
    echo   [OK] uninstall.exe >> "%BUILDLOG%"
)

mkdir "%INSTPACK%\x86" 2>nul
mkdir "%INSTPACK%\x64" 2>nul
xcopy /e /i /y "%VERDIR%\x86" "%INSTPACK%\x86\" > nul 2>nul
xcopy /e /i /y "%VERDIR%\x64" "%INSTPACK%\x64\" > nul 2>nul
copy /y "%BAT_DIR%README.md" "%INSTPACK%\" > nul 2>nul
copy /y "%BAT_DIR%LICENSE" "%INSTPACK%\" > nul 2>nul
copy /y "%BAT_DIR%LICENSE" "%BAT_DIR%cmd\setup\license.txt" > nul 2>nul
REM Встроенный ченджлог = только раздел текущей версии (не весь журнал).
powershell -NoProfile -ExecutionPolicy Bypass -File "%BAT_DIR%tools\changelog-section.ps1" -Version "%VERSION%" -InputPath "%BAT_DIR%CHANGELOG.md" -OutputPath "%BAT_DIR%cmd\updater\changelog.txt" >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] changelog section v%VERSION% not found in CHANGELOG.md
    echo [ERROR] changelog section v%VERSION% not found >> "%BUILDLOG%"
    exit /b 1
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%BAT_DIR%tools\changelog-section.ps1" -Version "%VERSION%" -InputPath "%BAT_DIR%CHANGELOG.md" -OutputPath "%BAT_DIR%cmd\setup\changelog.txt" >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] changelog section v%VERSION% not found in CHANGELOG.md
    echo [ERROR] changelog section v%VERSION% not found >> "%BUILDLOG%"
    exit /b 1
)

REM Setup payload includes zapret
powershell -NoProfile -Command "Compress-Archive -Path '%INSTPACK%\*' -DestinationPath '%BAT_DIR%cmd\setup\payload.zip' -Force" >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] setup payload.zip packing failed
    echo [ERROR] setup payload.zip packing failed >> "%BUILDLOG%"
    exit /b 1
)

REM Updater payload MUST NOT include zapret
if exist "%INSTPACK%\x86\zapret" rmdir /s /q "%INSTPACK%\x86\zapret"
if exist "%INSTPACK%\x64\zapret" rmdir /s /q "%INSTPACK%\x64\zapret"
powershell -NoProfile -Command "Compress-Archive -Path '%INSTPACK%\*' -DestinationPath '%BAT_DIR%cmd\updater\payload.zip' -Force" >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] updater payload.zip packing failed
    echo [ERROR] updater payload.zip packing failed >> "%BUILDLOG%"
    exit /b 1
)

REM Verify: updater has no zapret
powershell -NoProfile -Command "Add-Type -AssemblyName System.IO.Compression.FileSystem; $z=[IO.Compression.ZipFile]::OpenRead('%BAT_DIR%cmd\updater\payload.zip'); $hit=@($z.Entries | Where-Object { $_.FullName -match 'zapret' }); $z.Dispose(); if($hit.Count -gt 0){ Write-Output ('[ERROR] updater payload contains zapret: ' + $hit[0].FullName); exit 1 }" > nul 2>nul
if errorlevel 1 (
    echo [ERROR] updater payload.zip contains zapret - updater must NEVER ship zapret
    echo [ERROR] updater payload.zip contains zapret >> "%BUILDLOG%"
    exit /b 1
)
echo   [OK] updater payload verified: no zapret
echo   [OK] updater payload verified: no zapret >> "%BUILDLOG%"

REM Verify: setup has zapret
powershell -NoProfile -Command "Add-Type -AssemblyName System.IO.Compression.FileSystem; $z=[IO.Compression.ZipFile]::OpenRead('%BAT_DIR%cmd\setup\payload.zip'); $hit=@($z.Entries | Where-Object { $_.FullName -match 'zapret[\\/]bin[\\/]winws\.exe$' }); $z.Dispose(); if($hit.Count -eq 0){ Write-Output '[ERROR] setup payload has no zapret/bin/winws.exe'; exit 1 }" > nul 2>nul
if errorlevel 1 (
    echo [ERROR] setup payload.zip contains no zapret
    echo [ERROR] setup payload.zip contains no zapret >> "%BUILDLOG%"
    exit /b 1
)
echo   [OK] setup payload verified: zapret inside
echo   [OK] setup payload verified: zapret inside >> "%BUILDLOG%"

REM Version info / icon resources for installer exes
for /f "tokens=1-3 delims=." %%a in ("%VERSION%") do (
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
    if not exist "resource_windows_386.syso" (
        echo [ERROR] %%m syso generation failed
        echo [ERROR] %%m syso generation failed >> "%BUILDLOG%"
        popd
        exit /b 1
    )
    popd
)

set "GOOS=windows"
set "GOARCH=386"
go build -trimpath -tags desktop,production -ldflags "-s -w -H windowsgui -X main.version=%VERSION%" -o "%VERDIR%\ZPUI-Setup-%VERSION%.exe" .\cmd\setup >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] ZPUI-Setup build failed
    echo [ERROR] ZPUI-Setup build failed >> "%BUILDLOG%"
    exit /b 1
)
echo   [OK] ZPUI-Setup-%VERSION%.exe
echo   [OK] ZPUI-Setup-%VERSION%.exe >> "%BUILDLOG%"
powershell -NoProfile -Command "$p='%VERDIR%\ZPUI-Setup-%VERSION%.exe'; $c='%VERDIR%\checksums.sha256'; $h=(Get-FileHash $p -Algorithm SHA256).Hash.ToLower(); $sz=(Get-Item $p).Length; Add-Content -Path $c -Value ($h+'  ZPUI-Setup-%VERSION%.exe ('+$sz+' bytes)')"

go build -trimpath -tags desktop,production -ldflags "-s -w -H windowsgui -X main.version=%VERSION%" -o "%VERDIR%\ZPUI-Update-%VERSION%.exe" .\cmd\updater >> "%BUILDLOG%" 2>&1
if errorlevel 1 (
    echo [ERROR] ZPUI-Update build failed
    echo [ERROR] ZPUI-Update build failed >> "%BUILDLOG%"
    exit /b 1
)
echo   [OK] ZPUI-Update-%VERSION%.exe
echo   [OK] ZPUI-Update-%VERSION%.exe >> "%BUILDLOG%"
powershell -NoProfile -Command "$p='%VERDIR%\ZPUI-Update-%VERSION%.exe'; $c='%VERDIR%\checksums.sha256'; $h=(Get-FileHash $p -Algorithm SHA256).Hash.ToLower(); $sz=(Get-Item $p).Length; Add-Content -Path $c -Value ($h+'  ZPUI-Update-%VERSION%.exe ('+$sz+' bytes)')"

del /f /q "cmd\setup\resource_windows_386.syso" "cmd\setup\resource_windows_amd64.syso" "cmd\setup\resource_windows_arm.syso" "cmd\setup\resource_windows_arm64.syso" "cmd\setup\versioninfo.json" 2>nul
del /f /q "cmd\updater\resource_windows_386.syso" "cmd\updater\resource_windows_amd64.syso" "cmd\updater\resource_windows_arm.syso" "cmd\updater\resource_windows_arm64.syso" "cmd\updater\versioninfo.json" 2>nul
del /f /q "cmd\uninstall\resource_windows_386.syso" "cmd\uninstall\resource_windows_amd64.syso" "cmd\uninstall\resource_windows_arm.syso" "cmd\uninstall\resource_windows_arm64.syso" "cmd\uninstall\versioninfo.json" 2>nul
set "GOARCH="
set "GOOS="

if exist "%INSTPACK%" rmdir /s /q "%INSTPACK%"
exit /b 0
