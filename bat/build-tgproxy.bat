@echo off
REM Компонент tgproxy: ZPUI-TgProxy.exe (dist\components\tgproxy\<ver>).
call "%~dp0..\build.bat" tgproxy
exit /b %errorlevel%
