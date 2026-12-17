@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"

if exist "%~dp0WeKnora-lite.exe" (
    echo 正在启动 WeKnora Lite，浏览器访问 http://127.0.0.1:8080
    echo 按 Ctrl+C 可停止服务
    "%~dp0WeKnora-lite.exe"
    goto :end
)

powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0run.ps1" %*
if errorlevel 1 (
    echo 启动失败，请查看上方错误信息
    pause
)

:end
endlocal
