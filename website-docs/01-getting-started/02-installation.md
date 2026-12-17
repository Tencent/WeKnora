# Windows 安装部署

## 系统要求

- Windows 10 / Windows 11（64 位）
- 至少 4 GB 可用磁盘空间（用于程序、数据与模型）
- 如需本地模型，请另行安装 Ollama

## 方式一：绿色版压缩包（推荐）

1. 下载并解压 `WeKnora-lite_<版本>_windows_amd64.zip` 到任意可写目录，例如 `D:\WeKnoraLite`。
2. 双击目录中的 `start.bat`，或在命令行中运行：

```powershell
.\WeKnora-lite.exe
```

3. 浏览器访问 `http://127.0.0.1:8080`。

程序会自动读取同目录下的 `config\config.yaml`、`web\` 前端页面和 `.env.lite` 配置，并在 `data\` 目录保存 SQLite 数据库、上传文件与密钥。

## 方式二：Windows 桌面版

安装包 `WeKnora Lite-amd64-installer.exe` 会安装原生桌面应用：

1. 运行安装程序并完成安装。
2. 双击桌面快捷方式启动。
3. 首次启动会自动创建本地数据目录与密钥；数据库保存在 `%APPDATA%\WeKnora Lite\data\weknora.db`，上传文件保存在 `%USERPROFILE%\.weknora\data\files`。

## 目录结构

绿色版解压后的主要文件：

```text
WeKnora-lite.exe        主程序
start.bat               启动脚本
web\                    前端静态页面
config\                 服务与提示词配置
migrations\sqlite\      数据库迁移脚本
licenses\               第三方许可
.env.lite.example       配置模板
README.md               使用说明
```

## 卸载与重置

- 绿色版：直接删除整个程序目录即可。
- 桌面版：通过 Windows「设置 → 应用」卸载；如需彻底清理数据，再删除 `%APPDATA%\WeKnora Lite` 与 `%USERPROFILE%\.weknora`。
- 重置数据前请先停止程序，并备份 `data\` 目录。
