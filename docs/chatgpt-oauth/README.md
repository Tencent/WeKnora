# 在「添加模型」中使用 OAuth 登录

当前内置服务商为 OpenAI · ChatGPT，适用于本人控制的本地部署。前后端均需从本分支构建。默认关闭，不需要运行独立授权服务。支持一个后端进程，授权状态按 WeKnora 用户和当前空间隔离。

[查看 01–08 图文演示](./demo.md)

## 启用

1. 按仓库的部署指南准备本地环境和 `.env`。配置稳定的 32 字节 `SYSTEM_AES_KEY`。已有密钥请保留，新部署可用 `openssl rand -hex 32` 生成。不要将密钥、授权目录或回调参数提交到 Git。
2. 使用支持 `!override` 的 Docker Compose。在仓库根目录叠加示例配置。先检查原有 Compose 服务、容器名、端口和数据卷，避免覆盖已有部署。

```sh
docker compose -f docker-compose.yml -f docs/chatgpt-oauth/compose.example.yaml config --quiet
docker compose -f docker-compose.yml -f docs/chatgpt-oauth/compose.example.yaml up -d --build frontend
```

3. 使用 [本机模型设置](http://127.0.0.1:18082/platform/settings?section=models)。如果修改 `CHATGPT_PLAN_PORT`，浏览器访问端口必须一致。保持主机名为 `127.0.0.1`。自定义部署需同时设置后端的 `WEKNORA_MODEL_OAUTH_ORIGIN` 和 `WEKNORA_CHATGPT_PLAN_DIR`，目录必须可写、持久化且位于公开文件目录之外。未设置通用来源时兼容原有的 `WEKNORA_CHATGPT_PLAN_ORIGIN`。显式将通用来源置空即可关闭 OAuth 登录。可选的 `WEKNORA_CHATGPT_PLAN_PROXY` 只作用于此集成。
4. 智能体仍需有可用的空间对话模型。新建时可沿用自动选中的默认模型。保留本地的嵌入模型和文档处理模型。
5. 在「设置 → 模型管理 → 添加模型」选择「对话 → OAuth 登录」。在「授权服务商」下拉框选中「OpenAI · ChatGPT」，点击「使用 ChatGPT 登录」。用同一浏览器完成 [OpenAI 授权](https://developers.openai.com/siwc/token-sharing-open-source/sign-in)。返回后选择账号可用的模型，点击「测试连接」。测试只发送固定测试文本，消耗少量套餐额度。通过后在五分钟内点击「保存并关闭」。保存不会再次调用模型。切换模型、暂停、断开或重新授权后都需要重新测试。实际模型和额度由账号、工作区及 [OpenAI 支持范围](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations) 决定。
6. 在「智能体」中打开快速问答、智能推理、已有自建智能体，或新建智能体。在「模型配置 → 模型」中选择标有「仅自己可用」的 ChatGPT 并保存。当前浏览器会按用户、空间和智能体分别记住选择。新建时会在创建成功后才保存个人偏好。共享配置仍使用空间模型，其他成员不会获得你的授权。
7. 在聊天输入框临时切换模型不会更新个人偏好。要取消某个智能体的个人选择，在该智能体中选回原空间模型并保存。要暂停或断开授权，在模型管理中打开个人模型卡片。断开会尝试撤销刷新令牌并清除本地令牌，保留应用注册信息供重新登录使用。

## 数据和权限

- 登录和调用均在 WeKnora 后端完成。使用 PKCE、一次性 state、nonce、浏览器绑定与身份令牌签名验证。回调页清理地址参数，Nginx 关闭该路径的访问日志，后端对授权路由仅记录元数据。采用其他反向代理时也必须关闭回调查询参数和请求体日志。
- 本地凭据使用 AES-256-GCM 加密，与用户及空间绑定。应用使用者无法从空间模型列表或调试接口获取令牌。主机管理员仍可访问运行环境，应保护主机、密钥和备份。部署仅支持单进程，重启后需重新发起尚未完成的登录。
- 显式选择后，问题、所需对话上下文、检索片段、工具定义与工具结果会发往 OpenAI，消耗个人套餐额度。请求使用 `store=false`。不要发送未经允许出境或上传的内容。个人调用不计入空间模型的统一路由、预算或故障转移。
- 每个用户在每个空间可为每个服务商分别启用一个模型。跨空间代调、API 密钥、嵌入式聊天及后台文档任务无法使用个人套餐。服务端重新检查每次显式请求，拒绝已失效的模型标识。重新加载列表后，失效的个人选项会被移除。
- 智能体的本地函数工具仍由 WeKnora 执行和校验权限。适配器不提供 OpenAI 托管工具。请检查所选模型的能力和工具访问范围。

## 扩展其他服务商

1. 在 `internal/personalplan` 实现 `Provider` 和 `Connection`，并注册到 `Default`。服务商 ID 只使用小写字母、数字和下划线，以字母开头。配置展示名称、授权站点的 HTTPS 来源、上下文窗口和可选的用量链接。浏览器只接收白名单字段，不能指定服务地址。
2. 按服务商、空间、用户分开存放加密授权和待完成的登录。实现各平台的授权、身份校验、令牌轮换、撤销及模型发现，并按平台要求处理回调。共享回调路径为 `/auth/callback`，只适用于支持本机回调的服务商。不要复用其他平台的授权参数和令牌。
3. 在 `Manage` 处理 `connect`、`finish`、`models`、`test`、`save`、`pause` 和 `logout`。测试成功返回 `tested`，不改变已启用模型。保存时在服务端核对当前账号、模型和测试有效期，成功返回 `enabled`。通过 `ModelID(providerID, digest)` 生成模型 ID，摘要应绑定账号、空间、用户和模型，且总长不超过 64 个字符。
4. 实现 `Chat`，在每次实际发送前检查模型和授权仍然有效。仅在有明确选择的交互式问答中使用，不应把用户凭据存入空间模型配置。添加权限、刷新、撤销及真实协议适配测试。
5. 前端通过 `GET /api/v1/model-oauth/providers` 获取可用服务商及自己的状态，使用 `POST /api/v1/model-oauth/providers/:provider` 管理连接。测试代码中的第二个服务商只用于验证分发和隔离。

## 验证

```sh
go test -race ./internal/chatgptplan ./internal/personalplan
go test ./internal/application/service -run TestResolveChatModelID
go test ./internal/handler ./internal/handler/session ./internal/middleware ./internal/router ./internal/types -run 'Test.*(OAuth|Personal|ChatGPT)'
cd frontend
npm ci
npm run type-check
npm test
npm run build
```

自动化测试使用模拟授权和模型响应。真实验收请使用自己的账号，验证授权回跳、测试和保存、快速问答、带本地工具的智能推理、已有与新建智能体的独立选择、切换空间不可见、暂停后失效及断开连接。
