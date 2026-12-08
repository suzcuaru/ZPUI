@echo off
setlocal enabledelayedexpansion

REM ============================================================
REM release-github.bat - релиз на GitHub: коммит + тег + push.
REM
REM Использование:
REM   release-github.bat [версия] [/y]
REM     версия - без аргумента берётся из versions.txt (zpui=...)
REM     /y     - без вопросов, всё автоматически
REM
REM Проверяет dist\<ver>\, показывает сводку и задаёт ОДИН вопрос,
REM затем коммитит изменения, ставит тег v<ver> и пушит ветку + тег.
REM GitHub Actions (.github/workflows/release.yml) по тегу собирает
REM и публикует GitHub Release.
REM ============================================================

set "BAT_DIR=%~dp0"
cd /d "%BAT_DIR%"

where git > nul 2>&1
if errorlevel 1 (
    echo [ERROR] git not found on PATH
    exit /b 1
)
git rev-parse --is-inside-work-tree > nul 2>&1
if errorlevel 1 (
    echo [ERROR] not a git repository: %BAT_DIR%
    exit /b 1
)

set "VERSION=%~1"
set "AUTO="
if /i "%VERSION%"=="/y" (
    set "VERSION="
    set "AUTO=1"
)
if /i "%~2"=="/y" set "AUTO=1"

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
    echo [ERROR] zpui version not found in versions.txt
    exit /b 1
)

echo ========================================
echo   ZPUI GitHub Release v%VERSION%
echo ========================================
echo.

echo [1/4] Checking build files...
set "VERDIR=%BAT_DIR%dist\%VERSION%"
if not exist "%VERDIR%\ZPUI.exe" (
    echo [ERROR] dist\%VERSION%\ZPUI.exe not found - run build.bat first
    exit /b 1
)
if not exist "%VERDIR%\versions.json" (
    echo [ERROR] dist\%VERSION%\versions.json not found - build is incomplete
    exit /b 1
)
if not exist "%VERDIR%\ZPUI-Setup-%VERSION%.exe" (
    echo [ERROR] dist\%VERSION%\ZPUI-Setup-%VERSION%.exe not found - run build-project.bat first
    exit /b 1
)
if not exist "%VERDIR%\ZPUI-Update-%VERSION%.exe" (
    echo [ERROR] dist\%VERSION%\ZPUI-Update-%VERSION%.exe not found - run build-project.bat first
    exit /b 1
)
if not exist "%BAT_DIR%CHANGELOG.md" (
    echo [ERROR] CHANGELOG.md not found
    exit /b 1
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%BAT_DIR%tools\changelog-section.ps1" -Version "%VERSION%" > nul
if errorlevel 1 (
    echo [ERROR] CHANGELOG.md has no section "## v%VERSION%"
    exit /b 1
)
echo   OK.
echo.

echo [2/4] Preparing...
set "BRANCH="
for /f "delims=" %%b in ('git branch --show-current') do set "BRANCH=%%b"
if not defined BRANCH (
    echo [ERROR] detached HEAD - checkout a branch first
    exit /b 1
)
if /i not "%BRANCH%"=="main" (
    echo [ERROR] Release runs only from 'main' - current branch: %BRANCH%
    echo         Switch first: git checkout main
    exit /b 1
)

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

echo.
echo   Version : v%VERSION%
echo   Branch  : %BRANCH%
echo   Commit  : %CHANGES_DESC%
echo   Tag     : v%VERSION% - %TAG_DESC%
echo   Push    : origin %BRANCH% + v%VERSION%
echo.

if not defined AUTO (
    choice /c YN /m "  Proceed"
    if errorlevel 2 (
        echo Cancelled. Nothing was committed or pushed.
        exit /b 0
    )
)

echo [3/4] Commit and tag...
if defined HAS_CHANGES (
    git commit -m "v%VERSION%"
    if errorlevel 1 (
        echo [ERROR] commit failed
        exit /b 1
    )
) else (
    echo   No changes - commit skipped.
)
git tag -f "v%VERSION%"
if errorlevel 1 (
    echo [ERROR] tag creation failed
    exit /b 1
)
echo   OK.
echo.

echo [4/4] Push...
git push origin "%BRANCH%"
if errorlevel 1 (
    echo [ERROR] push of %BRANCH% failed. Tag was NOT pushed.
    exit /b 1
)
git push origin "refs/tags/v%VERSION%" --force
if errorlevel 1 (
    echo [ERROR] tag push failed
    exit /b 1
)
echo   OK.
echo.

set "REPO_URL="
for /f "delims=" %%u in ('git remote get-url origin 2^>nul') do set "REPO_URL=%%u"
set "REPO_URL=!REPO_URL:.git=!"
set "REPO_URL=!REPO_URL:git@github.com:=https://github.com/!"
if /i not "!REPO_URL:~0,8!"=="https://" set "REPO_URL="

echo ========================================
echo   Release v%VERSION% pushed.
echo   GitHub Actions (release.yml) will test,
echo   build and publish the GitHub Release.
if defined REPO_URL (
    echo     %REPO_URL%/actions
    echo     %REPO_URL%/releases
)
echo ========================================
echo.

if not defined AUTO (
    echo   Press any key to close...
    pause > nul
)
endlocal
exit /b 0
