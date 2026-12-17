# 配置说明

WeKnora Lite 无需任何配置文件即可启动。程序内置了 Lite 默认配置，只有在需要自定义时才创建 `.env.lite`。

## 配置文件加载顺序

1. 进程环境变量（优先级最高）。
2. `ENV_FILE` 指定的配置文件（如已设置）。
3. 程序所在目录的 `.env.lite`，其次是当前工作目录的 `.env.lite`。

可以通过复制发行包中的 `.env.lite.example` 为 `.env.lite` 后进行修改。程序不会读取 `.env` 文件。

## Lite 内置默认值

以下配置在未设置时会自动生效：

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `DB_DRIVER` | `sqlite` | 使用本地 SQLite 数据库 |
| `DB_PATH` | `./data/weknora.db` | 数据库文件路径 |
| `RETRIEVE_DRIVER` | `sqlite` | FTS5 + sqlite-vec 本地检索 |
| `STORAGE_TYPE` | `local` | 本地文件存储 |
| `LOCAL_STORAGE_BASE_DIR` | `./data/files` | 上传文件保存目录 |
| `STREAM_MANAGER_TYPE` | `memory` | 进程内内存队列，无需 Redis |
| `NEO4J_ENABLE` | `false` | 关闭 Neo4j 知识图谱 |
| `ENABLE_GRAPH_RAG` | `false` | 关闭 GraphRAG |
| `WEKNORA_SANDBOX_MODE` | `disabled` | 关闭代码沙箱 |
| `OLLAMA_BASE_URL` | `http://127.0.0.1:11434` | 本地 Ollama 服务地址 |

## 常用环境变量

| 配置项 | 说明 | 示例 |
| --- | --- | --- |
| `GIN_MODE` | 运行模式，`release` 关闭调试信息 | `release` |
| `LOG_LEVEL` | 日志级别：`debug` / `info` / `warn` / `error` | `info` |
| `LOG_PATH` | 日志文件路径 | `./data/weknora-lite.log` |
| `SERVER_HOST` | 监听地址，仅本机使用建议 `127.0.0.1` | `127.0.0.1` |
| `SERVER_PORT` | 监听端口，默认 `8080` | `8080` |
| `CONCURRENCY_POOL_SIZE` | 并发处理数 | `3` |
| `DISABLE_REGISTRATION` | 是否关闭注册 | `false` |

## 安全密钥

- `SYSTEM_AES_KEY`：用于加密保存模型 API Key 等敏感数据，必须为 32 字节（64 位十六进制）。
- `JWT_SECRET`：用于签发登录令牌。

两者留空时，程序会在首次启动时自动生成并保存到数据库同目录的 `.lite-secrets` 文件。请勿删除该文件，否则已有登录状态会失效，已加密的模型密钥将无法解密。也可以通过环境变量手动指定这两个值。

## 模型与推理

模型既可以在页面「设置 → 模型」中配置，也可以通过以下方式预先指定本地 Ollama 地址：

```ini
OLLAMA_BASE_URL=http://127.0.0.1:11434
```

使用 OpenAI 兼容接口时，可在页面中填写服务地址与 API Key；如仅使用远程模型，无需启动 Ollama。向量模型与对话模型可以来自不同厂商，具体配置见[模型配置](../03-features/06-models.md)。
