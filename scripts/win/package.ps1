# 打包 WeKnora Lite（Windows）发行包
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts\win\package.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\win\package.ps1 -SkipFrontend
#   powershell -ExecutionPolicy Bypass -File scripts\win\package.ps1 -SkipBuild -SkipFrontend
param(
    [switch]$SkipBuild,
    [switch]$SkipFrontend,
    [string]$Version = ""
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
Set-Location $repoRoot

if (-not $SkipBuild) {
    & (Join-Path $PSScriptRoot "build.ps1") -SkipFrontend:$SkipFrontend -Version $Version
    if ($LASTEXITCODE -ne 0) { throw "构建失败" }
}

if (-not $Version) {
    if (Test-Path "VERSION") {
        $Version = (Get-Content "VERSION" -Raw).Trim()
    } else {
        $Version = "dev"
    }
}

$arch = "amd64"
if (-not [Environment]::Is64BitOperatingSystem) { $arch = "386" }
$name = "WeKnora-lite_${Version}_windows_${arch}"
$stageDir = Join-Path $repoRoot "dist\$name"

if (-not (Test-Path "dist\win\WeKnora-lite.exe")) {
    throw "未找到 dist\win\WeKnora-lite.exe，请先执行 build.ps1"
}
if (-not (Test-Path "web\index.html")) {
    throw "未找到 web\index.html，请先构建前端（去掉 -SkipFrontend）"
}

if (Test-Path $stageDir) { Remove-Item $stageDir -Recurse -Force }
New-Item -ItemType Directory -Force -Path $stageDir | Out-Null

Copy-Item "dist\win\WeKnora-lite.exe" $stageDir
Copy-Item "web" (Join-Path $stageDir "web") -Recurse
Copy-Item "config" (Join-Path $stageDir "config") -Recurse
Copy-Item ".env.lite.example" $stageDir
if (Test-Path "licenses") {
    Copy-Item "licenses" (Join-Path $stageDir "licenses") -Recurse
}
if (Test-Path "docs\LITE.md") {
    Copy-Item "docs\LITE.md" (Join-Path $stageDir "README.md")
} elseif (Test-Path "README.md") {
    Copy-Item "README.md" (Join-Path $stageDir "README.md")
}
if (Test-Path "scripts\win\start.bat") {
    Copy-Item "scripts\win\start.bat" $stageDir
}

$zipPath = Join-Path $repoRoot "dist\$name.zip"
if (Test-Path $zipPath) { Remove-Item $zipPath -Force }
Compress-Archive -Path $stageDir -DestinationPath $zipPath -CompressionLevel Optimal
if ($LASTEXITCODE -ne 0 -and $LASTEXITCODE -ne $null) { throw "压缩失败" }

$hash = (Get-FileHash -Path $zipPath -Algorithm SHA256).Hash.ToLower()
"$hash  $name.zip" | Set-Content -Path "$zipPath.sha256" -Encoding ASCII
$sizeMB = [math]::Round((Get-Item $zipPath).Length / 1MB, 2)

Write-Host "打包完成：$zipPath（$sizeMB MB）"
Write-Host "校验文件：$zipPath.sha256"
