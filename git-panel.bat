@echo off
setlocal enabledelayedexpansion

REM ============================================================
REM git-panel.bat - панель работы с GitHub-репозиторием ZPUI.
REM
REM Интерактивное меню (без аргументов):
REM   git-panel.bat
REM Неинтерактивно (для агентов/скриптов):
REM   git-panel.bat status
REM   git-panel.bat commit-test "сообщение"   - commit+push в test
REM   git-panel.bat merge-main                - test -> main + push
REM   git-panel.bat tag <имя> [на main]       - тег на текущем коммите + push
REM   git-panel.bat push                      - push текущей ветки и тегов
REM Теги компонентных релизов: v<X.Y.Z> (приложение, main),
REM   ext-<X.Y.Z> (плагин), service-<X.Y.Z> (служба), tgproxy-<X.Y.Z> (мост).
REM ============================================================

cd /d "%~dp0"

if not "%~1"=="" goto :arg

:menu
cls
echo ========================================
echo   ZPUI Git Panel
echo ========================================
for /f "delims=" %%b in ('git branch --show-current') do set "BRANCH=%%b"
echo   Branch: !BRANCH!
echo ----------------------------------------
echo   [1] Status / last commits
echo   [2] Commit + push to test
echo   [3] Merge test -^> main and push
echo   [4] Create tag and push
echo   [5] Switch branch (test / main)
echo   [6] Push current branch + tags
echo   [0] Exit
echo ========================================
choice /c 1234560 /n /m "  Select: "
if errorlevel 7 exit /b 0
if errorlevel 6 goto :pushall
if errorlevel 5 goto :switch
if errorlevel 4 goto :tagmenu
if errorlevel 3 goto :merge
if errorlevel 2 goto :commit
if errorlevel 1 goto :status

:status
echo.
git status -sb
echo ---
git log --oneline -10
echo.
pause
goto :menu

:commit
echo.
set "MSG="
set /p MSG="  Commit message: "
if "!MSG!"=="" (
    echo [ERROR] empty message
    pause
    goto :menu
)
for /f "delims=" %%b in ('git branch --show-current') do set "BRANCH=%%b"
if not "!BRANCH!"=="test" (
    choice /c YN /n /m "  You are on '!BRANCH!', not test. Switch to test first? [Y/N] "
    if not errorlevel 1 (
        echo [SKIP] stay on !BRANCH!
        pause
        goto :menu
    )
    git checkout test || (pause & goto :menu)
)
git add -A
git commit -m "!MSG!"
if errorlevel 1 (
    echo [INFO] nothing to commit or commit failed
    pause
    goto :menu
)
git push origin test
echo.
pause
goto :menu

:merge
echo.
echo   [INFO] merging test -^> main...
git fetch origin
git checkout main || (pause & goto :menu)
git merge --no-ff test -m "merge: test -> main"
if errorlevel 1 (
    echo [ERROR] merge conflict - resolve manually, then: git merge --continue ^& git push
    pause
    goto :menu
)
git push origin main
echo.
pause
goto :menu

:tagmenu
echo.
echo   Tag prefixes:
echo     v<X.Y.Z>          - ZPUI release (tag on MAIN)
echo     ext-<X.Y.Z>       - browser extension
echo     service-<X.Y.Z>   - ZPUI-Service
echo     tgproxy-<X.Y.Z>   - Telegram bridge
echo     <custom>          - any name
set "TAG="
set /p TAG="  Tag name (empty = cancel): "
if "!TAG!"=="" goto :menu
for /f "delims=" %%b in ('git branch --show-current') do set "BRANCH=%%b"
echo !TAG! | findstr /b /c:"v" > nul && if not "!BRANCH!"=="main" (
    echo   [INFO] release tag: switching to main first
    git checkout main || (pause & goto :menu)
)
git tag -a "!TAG!" -m "!TAG!"
if errorlevel 1 (
    echo [ERROR] tag exists or failed
    pause
    goto :menu
)
git push origin "!TAG!"
echo.
pause
goto :menu

:switch
echo.
echo   [1] test   [2] main
choice /c 12 /n /m "  To: "
if errorlevel 2 (git checkout main) else (git checkout test)
pause
goto :menu

:pushall
echo.
git push origin "!BRANCH!" --tags
echo.
pause
goto :menu

:arg
set "CMD=%~1"
if /i "!CMD!"=="status" (
    git status -sb
    git log --oneline -5
    exit /b 0
)
if /i "!CMD!"=="commit-test" (
    if "%~2"=="" ( echo [ERROR] usage: git-panel.bat commit-test "message" & exit /b 1 )
    git checkout test || exit /b 1
    git add -A
    git commit -m "%~2" || exit /b 1
    git push origin test || exit /b 1
    echo [OK] committed and pushed to test
    exit /b 0
)
if /i "!CMD!"=="merge-main" (
    git fetch origin || exit /b 1
    git checkout main || exit /b 1
    git merge --no-ff test -m "merge: test -> main" || exit /b 1
    git push origin main || exit /b 1
    echo [OK] test merged into main and pushed
    exit /b 0
)
if /i "!CMD!"=="tag" (
    if "%~2"=="" ( echo [ERROR] usage: git-panel.bat tag <name> & exit /b 1 )
    git tag -a "%~2" -m "%~2" || exit /b 1
    git push origin "%~2" || exit /b 1
    echo [OK] tag %~2 pushed
    exit /b 0
)
if /i "!CMD!"=="push" (
    for /f "delims=" %%b in ('git branch --show-current') do set "BRANCH=%%b"
    git push origin "!BRANCH!" --tags || exit /b 1
    echo [OK] pushed !BRANCH! + tags
    exit /b 0
)
echo [ERROR] unknown command: !CMD!
echo usage: git-panel.bat status ^| commit-test "msg" ^| merge-main ^| tag ^<name^> ^| push
exit /b 1
