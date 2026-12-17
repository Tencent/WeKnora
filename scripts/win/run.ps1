# 在仓库目录直接运行 WeKnora Lite（开发 / 本地试用）
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts\win\run.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\win\run.ps1 -SkipBuild -SkipFrontend
param(
    [switch]$SkipBuild,
    [switch]$SkipFrontend,
    [string]$Port = "",
    [string]$HostAddress = "127.0.0.1"
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
Set-Location $repoRoot

if (-not $SkipBuild) {
    & (Join-Path $PSScriptRoot "build.ps1") -SkipFrontend:$SkipFrontend
    if ($LASTEXITCODE -ne 0) { throw "构建失败" }
}

$exePath = Join-Path $repoRoot "dist\win\WeKnora-lite.exe"
if (-not (Test-Path $exePath)) {
    throw "未找到 $exePath，请先执行 build.ps1"
}
if (-not (Test-Path "config\config.yaml")) {
    throw "未找到 config\config.yaml，请在仓库根目录运行"
}

if ($Port) {
    $env:SERVER_PORT = $Port
}
$env:SERVER_HOST = $HostAddress
if (-not $env:GIN_MODE) { $env:GIN_MODE = "release" }

$listenPort = 8080
if ($env:SERVER_PORT) { $listenPort = $env:SERVER_PORT }
Write-Host ">> 启动 WeKnora Lite：http://${HostAddress}:${listenPort}（Ctrl+C 退出）"
& $exePath
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
