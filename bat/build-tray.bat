@echo off
REM Компонент tray: ZPUI-Tray.exe + index.html (dist\components\tray\<ver>).
call "%~dp0..\build.bat" tray
exit /b %errorlevel%
