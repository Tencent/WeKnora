# 模型配置

WeKnora Lite 通过模型配置调用大语言模型（对话）、向量模型（Embedding）以及可选的重排模型（Rerank）。页面路径为「设置 → 模型」。

## 本地 Ollama

1. 安装并启动 Ollama。
2. 拉取所需的对话模型与向量模型，例如：

```powershell
ollama pull qwen2.5:7b
ollama pull nomic-embed-text
```

3. 在模型配置中选择 Ollama，地址默认为 `http://127.0.0.1:11434`（可通过 `OLLAMA_BASE_URL` 修改）。

## OpenAI 兼容服务

任何兼容 OpenAI API 的服务都可以接入，例如阿里云 DashScope、DeepSeek、vLLM 等。通常需要填写：

- **Base URL**：服务地址，例如 `https://dashscope.aliyuncs.com/compatible-mode/v1`
- **API Key**：服务访问密钥（保存时使用本机 `SYSTEM_AES_KEY` 加密）
- **模型名称**：对话模型或向量模型的实际名称

## 模型类型说明

| 类型 | 用途 | 是否必需 |
| --- | --- | --- |
| 对话模型（KnowledgeQA） | 理解问题并生成回答 | 必需 |
| 向量模型（Embedding） | 将文档与问题转换为向量，用于语义检索 | 必需 |
| 重排模型（Rerank） | 对检索候选结果重新排序 | 可选 |
| 语音识别 / 视觉模型 | 语音输入、图片理解等扩展能力 | 可选 |

## 注意事项

- 更换向量模型后，已有文档的向量维度可能不兼容，建议重新解析知识库。
- API Key 依赖 `SYSTEM_AES_KEY` 加密；迁移数据时需同时保留数据库与 `.lite-secrets`。
- 可在智能体配置中为不同智能体指定不同的对话模型。
