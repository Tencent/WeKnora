# Windows 开发指南

## 开发环境

- Windows 10 / 11（64 位）
- Go 1.26+
- Node.js 22+（构建前端）
- MinGW-w64（CGO 编译 SQLite 与 sqlite-vec 所需，确保 `gcc` 在 PATH 中）

## 目录结构

| 目录 | 说明 |
| --- | --- |
| `cmd/server` | 服务端主程序 |
| `cmd/desktop` | Wails Windows 桌面版 |
| `internal/` | 后端业务代码 |
| `frontend/` | 前端页面（Vue 3 + Vite） |
| `config/` | 服务配置与提示词模板 |
| `migrations/` | 数据库迁移脚本（内嵌到二进制） |
| `scripts/win/` | Windows 构建、打包、运行与验证脚本 |
| `website-docs/` | 内嵌的中文使用手册 |

## 常用脚本

在仓库根目录执行：

```powershell
# 构建前端与可执行文件，输出 dist\win\WeKnora-lite.exe
powershell -ExecutionPolicy Bypass -File scripts\win\build.ps1

# 跳过前端，仅重新编译 Go 程序
powershell -ExecutionPolicy Bypass -File scripts\win\build.ps1 -SkipFrontend

# 本地运行
powershell -ExecutionPolicy Bypass -File scripts\win\run.ps1 -SkipBuild

# 打包 zip 与 SHA256 校验文件
powershell -ExecutionPolicy Bypass -File scripts\win\package.ps1

# 对打包产物做启动冒烟验证
powershell -ExecutionPolicy Bypass -File scripts\win\verify.ps1 -SkipBuild
```

## 运行测试

```powershell
# 后端单元测试（示例）
go test ./internal/envfile/... ./internal/productdocs/... -count=1

# 前端国际化与单元测试
cd frontend
npm test
```

Lite 端到端冒烟测试位于 `tests/lite_smoke`，使用 `go test ./tests/lite_smoke -count=1` 运行（需要可用的 CGO 编译环境）。

## 桌面版构建

安装 Wails CLI 与 NSIS 后，在 `cmd/desktop` 目录运行：

```powershell
wails build -tags "desktop,sqlite_fts5,production" -platform windows/amd64 -nsis
```

## 提交约定

- Go 代码需通过 `gofmt` 格式化。
- 前端使用 2 个空格缩进并遵循 ESLint / Prettier 规范。
- 所有回复与代码注释使用中文。
