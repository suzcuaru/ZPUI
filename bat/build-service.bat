@echo off
REM Компонент service: ZPUI-Service.exe (dist\components\service\<ver>).
call "%~dp0..\build.bat" service
exit /b %errorlevel%
