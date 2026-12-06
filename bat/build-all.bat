@echo off
REM Полная сборка ZPUI: приложение + все компоненты (dist\<ver>).
call "%~dp0..\build.bat" full
exit /b %errorlevel%
