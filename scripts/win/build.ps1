# 构建 WeKnora Lite（Windows）
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts\win\build.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\win\build.ps1 -SkipFrontend
param(
    [switch]$SkipFrontend,
    [string]$Version = ""
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
Set-Location $repoRoot

if (-not $Version) {
    if (Test-Path "VERSION") {
        $Version = (Get-Content "VERSION" -Raw).Trim()
    } else {
        $Version = "dev"
    }
}

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "未找到 Go 工具链，请先安装 Go 1.26+ 并确保 go 在 PATH 中"
}

$commitId = "unknown"
if (Get-Command git -ErrorAction SilentlyContinue) {
    $shortCommit = git rev-parse --short HEAD 2>$null
    if ($LASTEXITCODE -eq 0 -and $shortCommit) {
        $commitId = $shortCommit.Trim()
    }
}
$buildTime = [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ssZ")
$goVersion = (& go env GOVERSION).Trim()

# 1. 构建前端并输出到 web 目录（服务端默认从 ./web 提供静态资源）
if (-not $SkipFrontend) {
    if (Test-Path "frontend\package.json") {
        Write-Host ">> 构建前端..."
        Push-Location "frontend"
        try {
            if (Test-Path "node_modules") {
                npm install --no-audit --no-fund
            } else {
                npm ci --no-audit --no-fund
            }
            if ($LASTEXITCODE -ne 0) { throw "前端依赖安装失败" }
            npm run build
            if ($LASTEXITCODE -ne 0) { throw "前端构建失败" }
        } finally {
            Pop-Location
        }
        if (Test-Path "web") { Remove-Item "web" -Recurse -Force }
        Copy-Item "frontend\dist" "web" -Recurse -Force
    } else {
        Write-Warning "未找到 frontend\package.json，跳过前端构建"
    }
}
if (-not (Test-Path "web\index.html")) {
    Write-Warning "web\index.html 不存在，打包结果将不包含前端页面（可稍后执行不带 -SkipFrontend 的构建）"
}

# 2. 构建 Go 可执行文件
$outDir = Join-Path $repoRoot "dist\win"
New-Item -ItemType Directory -Force -Path $outDir | Out-Null
$exePath = Join-Path $outDir "WeKnora-lite.exe"
$ldflags = "-w -s" +
    " -X github.com/Tencent/WeKnora/internal/handler.Version=$Version" +
    " -X github.com/Tencent/WeKnora/internal/handler.Edition=lite" +
    " -X github.com/Tencent/WeKnora/internal/handler.CommitID=$commitId" +
    " -X github.com/Tencent/WeKnora/internal/handler.BuildTime=$buildTime" +
    " -X github.com/Tencent/WeKnora/internal/handler.GoVersion=$goVersion" +
    " -X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=warn"

if (-not (Get-Command gcc -ErrorAction SilentlyContinue)) {
    throw "未找到 gcc，请安装 MinGW-w64 并确保 gcc 在 PATH 中"
}

# 3. 准备 CGO 头文件：sqlite-vec 需要 sqlite3.h，复用 go-sqlite3 自带的同版本头文件
Write-Host ">> 准备 CGO 编译辅助文件..."
$cgoDir = Join-Path $repoRoot "dist\.cgo"
New-Item -ItemType Directory -Force -Path $cgoDir | Out-Null
$sqliteHeader = Join-Path $cgoDir "sqlite3.h"
$sqliteMod = (& go list -m -f '{{.Dir}}' github.com/mattn/go-sqlite3 2>$null | Out-String).Trim()
if ($LASTEXITCODE -eq 0 -and $sqliteMod) {
    $bindingHeader = Join-Path $sqliteMod "sqlite3-binding.h"
    if (Test-Path $bindingHeader) {
        Copy-Item -LiteralPath $bindingHeader -Destination $sqliteHeader -Force
    }
}
if (-not (Test-Path $sqliteHeader)) {
    throw "未找到 sqlite3.h（go-sqlite3 模块未就绪，请先执行 go mod download）"
}
$cgoDirSlash = $cgoDir -replace '\\', '/'

Write-Host ">> 构建 WeKnora Lite 可执行文件..."
$env:CGO_ENABLED = "1"
$env:CGO_CFLAGS = "-Wno-deprecated-declarations -I$cgoDirSlash"
$env:CGO_CXXFLAGS = "-Wno-deprecated-declarations"
Remove-Item Env:CGO_LDFLAGS -ErrorAction SilentlyContinue
& go build -tags "sqlite_fts5" -ldflags $ldflags -o $exePath ./cmd/server
if ($LASTEXITCODE -ne 0) { throw "Go 构建失败" }

Write-Host "构建完成：$exePath（版本 $Version）"
