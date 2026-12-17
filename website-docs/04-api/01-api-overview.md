# API 参考

WeKnora Lite 后端提供 REST API，基础路径为 `/api/v1`。完整接口定义可查看后端内置的 Swagger 文档（仅 `GIN_MODE=debug` 时可访问 `http://127.0.0.1:8080/swagger/index.html`）。

## 认证

除健康检查与注册/登录接口外，大部分接口需要在请求头携带登录令牌：

```http
Authorization: Bearer <token>
```

也可以通过 API Key 认证（在系统设置中创建）。

## 基础约定

- 请求与响应通常为 JSON，文件上传使用 `multipart/form-data`。
- 成功响应示例：

```json
{
  "success": true,
  "data": {}
}
```

- 失败响应包含 `success: false` 与错误信息。

## 常用接口

| 接口 | 方法 | 说明 |
| --- | --- | --- |
| `/health` | GET | 健康检查 |
| `/api/v1/auth/register` | POST | 注册账号 |
| `/api/v1/auth/login` | POST | 登录并获取令牌 |
| `/api/v1/system/info` | GET | 获取系统版本与 Lite 版信息 |
| `/api/v1/knowledgebases` | GET / POST | 知识库列表与创建 |
| `/api/v1/knowledgebases/:id/knowledge/file` | POST | 上传文档 |
| `/api/v1/knowledge-search` | POST | 检索知识库 |
| `/api/v1/chat` | POST | 发起问答（支持流式） |

具体字段与更多接口以 Swagger 文档和源码路由为准。

## 示例：登录

```powershell
$body = @{ email = "admin@example.com"; password = "your-password" } | ConvertTo-Json
Invoke-RestMethod -Uri "http://127.0.0.1:8080/api/v1/auth/login" -Method Post `
  -ContentType "application/json" -Body $body
```
