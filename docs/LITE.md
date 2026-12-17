# WeKnora Lite（Windows）使用手册

WeKnora Lite 是可在单台 Windows 电脑上离线运行的个人知识库问答工具：本地 SQLite 存储、本地文件存储、进程内任务队列，无需 Docker、Redis 或 PostgreSQL，下载解压即可运行。

## 一、安装与启动

### 绿色版（压缩包）

1. 解压 `WeKnora-lite_<版本>_windows_amd64.zip` 到可写目录，例如 `D:\WeKnoraLite`。
2. 双击 `start.bat` 或运行 `WeKnora-lite.exe`。
3. 浏览器访问 `http://127.0.0.1:8080`。

程序会自动读取同目录下的 `config\config.yaml`、`web\` 页面与 `.env.lite`，数据默认保存在 `data\` 目录。

### Windows 桌面版

运行 `WeKnora Lite-amd64-installer.exe` 安装后，双击桌面快捷方式启动。数据库保存在 `%APPDATA%\WeKnora Lite\data\weknora.db`，上传文件保存在 `%USERPROFILE%\.weknora\data\files`。

## 二、配置

无需配置文件即可启动，程序内置 Lite 默认配置。需要自定义时，将 `.env.lite.example` 复制为 `.env.lite`（与程序同目录）后修改。

### 内置默认值

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `DB_DRIVER` | `sqlite` | SQLite 数据库 |
| `DB_PATH` | `./data/weknora.db` | 数据库文件路径 |
| `RETRIEVE_DRIVER` | `sqlite` | FTS5 + sqlite-vec 检索 |
| `STORAGE_TYPE` | `local` | 本地文件存储 |
| `LOCAL_STORAGE_BASE_DIR` | `./data/files` | 上传文件目录 |
| `STREAM_MANAGER_TYPE` | `memory` | 内存队列 |
| `NEO4J_ENABLE` / `ENABLE_GRAPH_RAG` | `false` | 关闭图数据库与 GraphRAG |
| `WEKNORA_SANDBOX_MODE` | `disabled` | 关闭代码沙箱 |
| `OLLAMA_BASE_URL` | `http://127.0.0.1:11434` | 本地 Ollama 地址 |

### 常用配置项

- `GIN_MODE=release`：生产模式，关闭调试信息。
- `LOG_LEVEL=info`：日志级别；`LOG_PATH` 可指定日志文件。
- `SERVER_HOST` / `SERVER_PORT`：监听地址与端口，默认 `0.0.0.0:8080`；仅本机使用建议设为 `127.0.0.1`。
- `CONCURRENCY_POOL_SIZE=3`：并发处理数。

配置文件加载优先级：进程环境变量 > `ENV_FILE` 指定文件 > 程序目录 `.env.lite` > 当前目录 `.env.lite`。程序不会读取 `.env`。

### 安全密钥

`JWT_SECRET` 与 `SYSTEM_AES_KEY` 留空时，首次启动会在数据库同目录自动生成 `.lite-secrets` 并持久化。请勿删除该文件，否则登录态会失效、已加密的模型密钥无法解密；迁移数据时请同时迁移数据库、`data\files` 与 `.lite-secrets`。

## 三、快速上手

1. **准备模型**：安装 Ollama 并拉取对话模型与向量模型（如 `qwen2.5:7b`、`nomic-embed-text`），或准备 OpenAI 兼容接口（如阿里云 DashScope）的 Base URL、API Key 与模型名称。
2. **配置模型**：打开页面「设置 → 模型」，添加对话模型与向量模型。
3. **创建知识库**：新建知识库并上传 PDF、Word、PPT、Excel、Markdown、TXT 等文档，等待解析完成。
4. **开始问答**：进入对话页面选择知识库提问，回答会附带引用来源。
5. **整理 Wiki（可选）**：在知识库设置中开启 Wiki，自动生成可浏览、可编辑的 Wiki 页面。

## 四、核心功能

- **知识库**：文档、FAQ、Wiki 三类知识库；支持分块编辑、标签、重新解析与删除。
- **混合检索**：关键词全文检索 + 向量检索，回答带原文引用。
- **智能体**：配置系统提示词、模型与可访问知识库，完成多步问答任务；Lite 版不启用代码沙箱。
- **模型接入**：本地 Ollama 与 OpenAI 兼容服务（阿里云 DashScope、DeepSeek 等）。
- **API**：REST API 基础路径 `/api/v1`；`GIN_MODE=debug` 时可访问 `/swagger/index.html` 查看完整接口。

## 五、开发与构建（源码方式）

需要 Windows 10/11 64 位、Go 1.26+、Node.js 22+、MinGW-w64（CGO 编译 SQLite 所需，确保 `gcc` 在 PATH 中）。

```powershell
# 构建前端与可执行文件（输出 dist\win\WeKnora-lite.exe）
powershell -ExecutionPolicy Bypass -File scripts\win\build.ps1

# 跳过前端，仅重新编译 Go 程序
powershell -ExecutionPolicy Bypass -File scripts\win\build.ps1 -SkipFrontend

# 本地运行
powershell -ExecutionPolicy Bypass -File scripts\win\run.ps1 -SkipBuild

# 打包 zip 与 SHA256
powershell -ExecutionPolicy Bypass -File scripts\win\package.ps1

# 启动冒烟验证
powershell -ExecutionPolicy Bypass -File scripts\win\verify.ps1 -SkipBuild
```

桌面版使用 Wails 构建：在 `cmd\desktop` 目录执行 `wails build -tags "desktop,sqlite_fts5,production" -platform windows/amd64 -nsis`。

## 六、常见问题（FAQ）

**页面打不开？** 确认程序仍在运行；默认访问 `http://127.0.0.1:8080`；检查端口是否被占用、Windows 防火墙是否放行。

**启动失败？** 查看控制台或 `LOG_PATH` 日志；确认程序目录可写、`web\` 与 `config\` 与 exe 同目录；若提示 `SYSTEM_AES_KEY` 无效，请修正或删除 `.env.lite` 中的错误配置。

**模型调用失败？** 本地模型确认 Ollama 已启动且模型已拉取；远程模型检查 Base URL、API Key 与模型名称；更换向量模型后建议重新解析文档。

**数据如何备份与重置？** 停止程序后备份或删除 `data\` 目录即可。

**与标准版的区别？** Lite 版仅支持 Windows、单空间、本地 SQLite 与 Simple 解析引擎；标准版支持多平台部署、多空间协作和更多解析引擎。
