@echo off
setlocal enabledelayedexpansion

REM ============================================================
REM release-github.bat - локальный релиз ZPUI на GitHub.
REM
REM Использование:
REM   release-github.bat [версия] [/y]
REM     версия - без аргумента берётся из versions.txt (zpui=...)
REM     /y     - без вопросов, всё автоматически
REM
REM Берёт уже собранный проект из dist\<ver>\, упаковывает
REM портативную версию, коммитит код в main, ставит тег v<ver>,
REM пушит их и публикует GitHub Release локально через gh.
REM GitHub Actions в проекте не используется.
REM ============================================================

set "BAT_DIR=%~dp0"
cd /d "%BAT_DIR%"

where git > nul 2>&1
if errorlevel 1 goto nogit
git rev-parse --is-inside-work-tree > nul 2>&1
if errorlevel 1 goto notrepo

set "VERSION=%~1"
set "AUTO="
if /i "%VERSION%"=="/y" (
    set "VERSION="
    set "AUTO=1"
)
if /i "%~2"=="/y" set "AUTO=1"

if not defined VERSION (
    if not exist "%BAT_DIR%versions.txt" goto noverfile
    for /f "usebackq tokens=1,* delims==" %%a in ("%BAT_DIR%versions.txt") do (
        set "key=%%a"
        set "val=%%b"
        set "key=!key: =!"
        set "val=!val: =!"
        if "!key!"=="zpui" set "VERSION=!val!"
    )
)
if not defined VERSION goto nover

echo ========================================
echo   ZPUI GitHub Release v%VERSION%
echo ========================================
echo.

echo [1/5] Checking build files...
set "VERDIR=%BAT_DIR%dist\%VERSION%"
if not exist "%VERDIR%\ZPUI.exe" goto noexe
if not exist "%VERDIR%\versions.json" goto noverjson
if not exist "%VERDIR%\ZPUI-Setup-%VERSION%.exe" goto nosetup
if not exist "%VERDIR%\ZPUI-Update-%VERSION%.exe" goto noupdate
if not exist "%VERDIR%\checksums.sha256" goto nochecksums
if not exist "%BAT_DIR%CHANGELOG.md" goto nochangelog
powershell -NoProfile -ExecutionPolicy Bypass -File "%BAT_DIR%tools\changelog-section.ps1" -Version "%VERSION%" > nul
if errorlevel 1 goto nochangelogsection
where gh > nul 2>&1
if errorlevel 1 goto nogh
gh auth status > nul 2>&1
if errorlevel 1 goto noauth
echo   OK.
echo.

echo [2/5] Preparing...
set "BRANCH="
for /f "delims=" %%b in ('git branch --show-current') do set "BRANCH=%%b"
if not defined BRANCH goto detached
if /i not "%BRANCH%"=="main" goto wrongbranch

git add -A
set "HAS_CHANGES="
git diff --cached --quiet
if errorlevel 1 set "HAS_CHANGES=1"
set "CHANGES_DESC=no changes"
if defined HAS_CHANGES (
    for /f "tokens=*" %%s in ('git diff --cached --shortstat') do set "CHANGES_DESC=%%s"
)

set "TAG_EXISTS=0"
git rev-parse -q --verify "refs/tags/v%VERSION%" > nul 2>&1
if not errorlevel 1 set "TAG_EXISTS=1"
set "REMOTE_TAG="
for /f "delims=" %%i in ('git ls-remote --tags origin "refs/tags/v%VERSION%" 2^>nul') do set "REMOTE_TAG=%%i"
if defined REMOTE_TAG set "TAG_EXISTS=1"
set "TAG_DESC=create"
if "%TAG_EXISTS%"=="1" set "TAG_DESC=move to the new commit and force-push"

set "RELEASE_EXISTS="
gh release view "v%VERSION%" > nul 2>&1
if not errorlevel 1 set "RELEASE_EXISTS=1"
set "PUBLISH_DESC=create GitHub Release"
if defined RELEASE_EXISTS set "PUBLISH_DESC=update existing GitHub Release"

echo.
echo   Version : v%VERSION%
echo   Branch  : %BRANCH%
echo   Commit  : %CHANGES_DESC%
echo   Tag     : v%VERSION% - %TAG_DESC%
echo   Publish : %PUBLISH_DESC%
echo   Assets  : checksums.sha256, portable zip, Setup, Update
echo.

if not defined AUTO (
    choice /c YN /m "  Proceed"
    if errorlevel 2 goto cancelled
)

echo [3/5] Packaging portable zip...
powershell -NoProfile -Command "$d = '%VERDIR%'; $items = @('x64','x86','CHANGELOG.md','checksums.sha256','versions.json','ZPUI.exe','ZPUI-x86.exe') | ForEach-Object { Join-Path $d $_ }; Compress-Archive -LiteralPath $items -DestinationPath '%VERDIR%\ZPUI-%VERSION%-portable.zip' -Force"
if errorlevel 1 goto zipfailed
echo   OK.
echo.

echo [4/5] Commit and tag...
if defined HAS_CHANGES (
    git commit -m "v%VERSION%"
    if errorlevel 1 goto commitfailed
) else (
    echo   No changes - commit skipped.
)
git tag -f "v%VERSION%"
if errorlevel 1 goto tagfailed
echo   OK.
echo.

echo [5/5] Push and publish...
git push origin "%BRANCH%"
if errorlevel 1 goto pushfailed
git push origin "refs/tags/v%VERSION%" --force
if errorlevel 1 goto tagpushfailed

set "NOTES=%TEMP%\zpui-release-notes-%VERSION%.md"
powershell -NoProfile -ExecutionPolicy Bypass -File "%BAT_DIR%tools\changelog-section.ps1" -Version "%VERSION%" -InputPath "%BAT_DIR%CHANGELOG.md" -OutputPath "%NOTES%"
if errorlevel 1 goto notesfailed

if defined RELEASE_EXISTS (
    gh release edit "v%VERSION%" --title "ZPUI v%VERSION%" --notes-file "%NOTES%"
    if errorlevel 1 goto publishfailed
    gh release upload "v%VERSION%" "%VERDIR%\checksums.sha256" "%VERDIR%\ZPUI-%VERSION%-portable.zip" "%VERDIR%\ZPUI-Setup-%VERSION%.exe" "%VERDIR%\ZPUI-Update-%VERSION%.exe" --clobber
    if errorlevel 1 goto publishfailed
) else (
    gh release create "v%VERSION%" --verify-tag --title "ZPUI v%VERSION%" --notes-file "%NOTES%" "%VERDIR%\checksums.sha256" "%VERDIR%\ZPUI-%VERSION%-portable.zip" "%VERDIR%\ZPUI-Setup-%VERSION%.exe" "%VERDIR%\ZPUI-Update-%VERSION%.exe"
    if errorlevel 1 goto publishfailed
)
echo   OK.
echo.

set "REPO_URL="
for /f "delims=" %%u in ('git remote get-url origin 2^>nul') do set "REPO_URL=%%u"
set "REPO_URL=!REPO_URL:.git=!"
set "REPO_URL=!REPO_URL:git@github.com:=https://github.com/!"
if /i not "!REPO_URL:~0,8!"=="https://" set "REPO_URL="

echo ========================================
echo   Release v%VERSION% published locally.
if defined REPO_URL (
    echo     %REPO_URL%/releases/tag/v%VERSION%
)
echo ========================================
echo.

if not defined AUTO (
    echo   Press any key to close...
    pause > nul
)
endlocal
exit /b 0

:nogit
echo [ERROR] git not found on PATH
exit /b 1
:notrepo
echo [ERROR] not a git repository: %BAT_DIR%
exit /b 1
:noverfile
echo [ERROR] versions.txt not found
exit /b 1
:nover
echo [ERROR] zpui version not found in versions.txt
exit /b 1
:noexe
echo [ERROR] dist\%VERSION%\ZPUI.exe not found - run build.bat first
exit /b 1
:noverjson
echo [ERROR] dist\%VERSION%\versions.json not found - build is incomplete
exit /b 1
:nosetup
echo [ERROR] dist\%VERSION%\ZPUI-Setup-%VERSION%.exe not found - run build-project.bat first
exit /b 1
:noupdate
echo [ERROR] dist\%VERSION%\ZPUI-Update-%VERSION%.exe not found - run build-project.bat first
exit /b 1
:nochecksums
echo [ERROR] dist\%VERSION%\checksums.sha256 not found - run build-project.bat first
exit /b 1
:nochangelog
echo [ERROR] CHANGELOG.md not found
exit /b 1
:nochangelogsection
echo [ERROR] CHANGELOG.md has no section "## v%VERSION%"
exit /b 1
:nogh
echo [ERROR] gh CLI not found - install GitHub CLI and run gh auth login
exit /b 1
:noauth
echo [ERROR] gh is not authenticated - run gh auth login first
exit /b 1
:detached
echo [ERROR] detached HEAD - checkout a branch first
exit /b 1
:wrongbranch
echo [ERROR] Release runs only from 'main' - current branch: %BRANCH%
echo         Switch first: git checkout main
exit /b 1
:cancelled
echo Cancelled. Nothing was committed, pushed or published.
endlocal
exit /b 0
:zipfailed
echo [ERROR] portable zip packaging failed
exit /b 1
:commitfailed
echo [ERROR] commit failed
exit /b 1
:tagfailed
echo [ERROR] tag creation failed
exit /b 1
:pushfailed
echo [ERROR] push of %BRANCH% failed. Tag was NOT pushed.
exit /b 1
:tagpushfailed
echo [ERROR] tag push failed
exit /b 1
:notesfailed
echo [ERROR] failed to extract release notes from CHANGELOG.md
exit /b 1
:publishfailed
echo [ERROR] GitHub Release publish failed
exit /b 1
