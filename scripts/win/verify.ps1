# 验证 WeKnora Lite（Windows）打包产物：检查文件完整性并实际启动做冒烟测试
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts\win\verify.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\win\verify.ps1 -StageDir dist\WeKnora-lite_0.9.1_windows_amd64
param(
    [string]$StageDir = "",
    [switch]$SkipBuild,
    [int]$TimeoutSeconds = 120
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
Set-Location $repoRoot

function Find-LatestStage {
    $candidates = Get-ChildItem -Path "dist" -Directory -ErrorAction SilentlyContinue |
        Where-Object { $_.Name -like "WeKnora-lite_*_windows_*" } |
        Sort-Object LastWriteTime -Descending
    if ($candidates) { return $candidates[0].FullName }
    return ""
}

if (-not $StageDir) { $StageDir = Find-LatestStage }
if (-not $StageDir -or -not (Test-Path (Join-Path $StageDir "WeKnora-lite.exe"))) {
    if ($SkipBuild) { throw "未找到打包目录，请先执行 scripts\win\package.ps1" }
    & (Join-Path $PSScriptRoot "package.ps1") -SkipBuild
    if ($LASTEXITCODE -ne 0) { throw "打包失败" }
    $StageDir = Find-LatestStage
}
if (-not $StageDir) { throw "未找到打包目录" }
$StageDir = (Resolve-Path $StageDir).Path

foreach ($rel in @("WeKnora-lite.exe", "web\index.html", "config\config.yaml", ".env.lite.example", "README.md")) {
    if (-not (Test-Path (Join-Path $StageDir $rel))) {
        throw "打包目录缺少文件：$rel"
    }
}
Write-Host ">> 文件完整性检查通过：$StageDir"

# 分配一个空闲端口
$listener = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback, 0)
$listener.Start()
$port = $listener.LocalEndpoint.Port
$listener.Stop()

$tempData = Join-Path ([System.IO.Path]::GetTempPath()) ("weknora-lite-verify-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $tempData | Out-Null
$logOut = Join-Path $tempData "stdout.log"
$logErr = Join-Path $tempData "stderr.log"

# 清理可能干扰 Lite 默认值的外部环境变量
foreach ($name in @("ENV_FILE", "REDIS_ADDR", "JWT_SECRET", "SYSTEM_AES_KEY")) {
    Remove-Item "Env:$name" -ErrorAction SilentlyContinue
}
$env:GIN_MODE = "release"
$env:LOG_LEVEL = "info"
$env:SERVER_HOST = "127.0.0.1"
$env:SERVER_PORT = "$port"
$env:DB_PATH = Join-Path $tempData "weknora.db"
$env:LOCAL_STORAGE_BASE_DIR = Join-Path $tempData "files"
$env:NO_PROXY = "127.0.0.1,localhost"
$env:no_proxy = "127.0.0.1,localhost"

$exePath = Join-Path $StageDir "WeKnora-lite.exe"
$process = Start-Process -FilePath $exePath -WorkingDirectory $StageDir -PassThru `
    -RedirectStandardOutput $logOut -RedirectStandardError $logErr

$baseUrl = "http://127.0.0.1:$port"
$healthy = $false
try {
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    while ((Get-Date) -lt $deadline) {
        if ($process.HasExited) { break }
        try {
            $resp = Invoke-WebRequest -Uri "$baseUrl/health" -UseBasicParsing -TimeoutSec 3
            if ($resp.StatusCode -eq 200) { $healthy = $true; break }
        } catch {
            Start-Sleep -Milliseconds 500
        }
    }
    if (-not $healthy) {
        throw "服务未在 ${TimeoutSeconds} 秒内就绪"
    }

    $index = Invoke-WebRequest -Uri "$baseUrl/" -UseBasicParsing -TimeoutSec 5
    if ($index.StatusCode -ne 200 -or $index.Content -notmatch "<html") {
        throw "首页静态资源返回异常"
    }

    $email = "verify-" + [Guid]::NewGuid().ToString("N").Substring(0, 8) + "@example.com"
    $registerBody = @{ username = "verify-admin"; email = $email; password = "VerifyPass!2026" } | ConvertTo-Json
    $null = Invoke-RestMethod -Uri "$baseUrl/api/v1/auth/register" -Method Post -ContentType "application/json" -Body $registerBody
    $login = Invoke-RestMethod -Uri "$baseUrl/api/v1/auth/login" -Method Post -ContentType "application/json" `
        -Body (@{ email = $email; password = "VerifyPass!2026" } | ConvertTo-Json)
    if (-not $login.token) { throw "登录未返回令牌" }
    $info = Invoke-RestMethod -Uri "$baseUrl/api/v1/system/info" -Headers @{ Authorization = "Bearer $($login.token)" }
    if ($info.data.edition -ne "lite") {
        throw "版本标识错误：期望 lite，实际 $($info.data.edition)"
    }
    if (-not (Test-Path (Join-Path $tempData ".lite-secrets"))) {
        throw "未在数据库目录生成 .lite-secrets"
    }

    $sizeMB = [math]::Round((Get-Item $exePath).Length / 1MB, 2)
    Write-Host ">> 冒烟测试通过：健康检查、首页、注册登录、system/info.edition=lite、密钥持久化（exe ${sizeMB} MB）"
} catch {
    Write-Host "!! 验证失败：$($_.Exception.Message)"
    if (Test-Path $logOut) {
        Write-Host "---- stdout ----"
        Get-Content $logOut -Tail 80 | ForEach-Object { Write-Host $_ }
    }
    if (Test-Path $logErr) {
        Write-Host "---- stderr ----"
        Get-Content $logErr -Tail 80 | ForEach-Object { Write-Host $_ }
    }
    exit 1
} finally {
    if ($process -and -not $process.HasExited) {
        Stop-Process -Id $process.Id -Force -ErrorAction SilentlyContinue
        Start-Sleep -Milliseconds 500
    }
}
