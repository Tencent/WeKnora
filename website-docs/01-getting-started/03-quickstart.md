# 快速上手

本指南帮助你在 Windows 上完成首次启动、模型配置与知识库问答。

## 1. 启动服务

解压绿色版后双击 `start.bat`，看到服务启动提示后访问 `http://127.0.0.1:8080`。

桌面版直接双击桌面图标即可。Lite 版默认仅本机可访问；如需局域网内其他电脑访问，可在 `.env.lite` 中设置 `SERVER_HOST=0.0.0.0` 并放行 Windows 防火墙端口。

## 2. 准备模型

Lite 版需要两类模型：**对话模型（LLM）** 与 **向量模型（Embedding）**。任选一种方式：

### 方式 A：本地 Ollama

1. 安装并启动 [Ollama](https://ollama.com/)。
2. 拉取模型（命令行为例）：

```powershell
ollama pull qwen2.5:7b
ollama pull nomic-embed-text
```

3. 登录后进入「设置 → 模型」，添加本地 Ollama 模型，地址默认 `http://127.0.0.1:11434`。

### 方式 B：OpenAI 兼容接口

在「设置 → 模型」中添加远程模型，填写服务地址、API Key 与模型名称。例如阿里云 DashScope：

```text
Base URL: https://dashscope.aliyuncs.com/compatible-mode/v1
模型示例: qwen-plus（对话）、text-embedding-v3（向量）
```

## 3. 创建知识库并上传文档

1. 打开「知识库」页面，点击新建知识库。
2. 上传本地文件（PDF、Word、PPT、Excel、Markdown、TXT 等）或粘贴文本。
3. 等待解析与向量化完成。Lite 版使用内置 Simple 解析引擎，Office 文档在程序内解析。

## 4. 开始问答

1. 进入对话页面，选择刚创建的知识库。
2. 输入问题，系统会检索知识库并给出带引用来源的回答。
3. 可在知识库设置中启用「Wiki」自动整理知识页面。

更多配置见[配置说明](./04-configuration.md)，遇到问题请查看[常见问题排查](./05-troubleshooting.md)。
