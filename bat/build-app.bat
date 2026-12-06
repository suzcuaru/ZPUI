@echo off
REM Только приложение: фронтенд + ZPUI.exe (dist\components\app\<ver>).
call "%~dp0..\build.bat" app
exit /b %errorlevel%
