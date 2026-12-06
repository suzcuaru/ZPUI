@echo off
REM Компонент extension: zpui-extension.crx (dist\components\extension\<ver>).
call "%~dp0..\build.bat" extension
exit /b %errorlevel%
