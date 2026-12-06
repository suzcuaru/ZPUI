@echo off
REM Живой стенд панели трея: dev-сервер панели (vite :3005) + окно ZPUI-Tray
REM поверх него с загрузкой стенда (-panel-url). Ключ MCP вводить НЕ нужно:
REM trayapp сам добавит mcpPort+mcpToken (ключ компонентов) в redirect.
REM Требования: работает ПЕРЕСОБРАННЫЙ ZPUI (CORS-фикс 06.12), node и go на PATH.
setlocal
set "ROOT=%~dp0.."

echo [1/2] Dev-сервер панели ZPUI-Tray (http://127.0.0.1:3005)...
start "ZPUI-Tray stand" /d "%ROOT%\..\ZPUI-Tray" cmd /c "npm run dev"
timeout /t 4 /nobreak >nul

echo [2/2] Окно ZPUI-Tray поверх стенда (закрой его окно, чтобы завершить)...
cd /d "%ROOT%"
go run ./cmd/trayapp -panel-url http://127.0.0.1:3005

echo Стенд остановлен.
