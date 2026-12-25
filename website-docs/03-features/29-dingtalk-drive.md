# 钉钉云盘团队文件接入

`dingtalk_drive` 将钉钉云盘「团队文件」中的上传文件同步到 WeKnora 知识库。可以选择整个团队空间、文件夹或单个文件，文件夹递归同步。钉钉知识库在线文档继续使用 `dingtalk` 数据源；通用同步配置见[数据源同步](10-datasource.md)。

## 应用和操作人权限

创建并发布钉钉企业内部应用，获取 Client ID 与 Client Secret。填写有权访问目标团队空间的用户 **Union ID**，不是 User ID。应用接口权限与操作人的文件访问权限均须满足；能取得 access token 并不代表能下载空间内的每个文件。

在开放平台申请下列只读权限，并发布应用版本：

| 权限 | 用途 |
| --- | --- |
| `Drive.Space.Read` | 列出操作人可访问的企业空间（`spaceType=org`） |
| `Storage.File.Read` | 读取空间中的文件夹、文件列表和文件详情 |
| `Storage.DownloadInfo.Read` | 获取文件的短期签名下载地址 |

团队空间发现使用 Drive API；文件列举和下载使用新版 Storage API。旧 `/drive/spaces/{spaceId}/files/.../downloadInfos` 接口不支持新增接入，不应为此功能申请旧版下载权限。此数据源无需 Wiki 或在线文档 Blocks 权限。

官方参考：[钉盘文件接入流程](https://open.dingtalk.com/document/development/dingpan-document)、[获取空间列表](https://open.dingtalk.com/document/development/queries-a-space-list)、[获取文件或文件夹列表](https://open.dingtalk.com/document/development/get-a-list-of-files-or-folders)、[获取文件下载信息](https://open.dingtalk.com/document/development/obtains-the-download-information-about-a-file)。

## 在知识库中配置

1. 知识库设置 → 数据源 → 新建，选择「钉钉云盘」。
2. 填写 Client ID、Client Secret 和操作人 Union ID，测试连接。此步骤只验证空间发现，不下载文件。
3. 展开团队空间，按需选择空间、文件夹或文件。不需要手工填写 spaceId 或文件夹 token。
4. 设置全量/增量同步、同步计划、冲突策略和同步删除，保存后先手动同步一个小目录。

同步状态绑定应用的 Client ID 和操作人的 Union ID。更换应用或操作人时，请新建数据源并重新选择同步范围。原应用的 Client Secret 轮换可直接更新凭证。

## 文件范围和同步行为

- 支持 WeKnora 可导入的上传文件格式，包括 PDF、Word、Excel、PowerPoint、Markdown、文本等。实际解析能力取决于知识库的解析器配置。钉钉原生在线文档及不支持的类型不会出现在文件选择列表。
- 单文件下载保护上限为 **512 MiB**，与飞书云盘一致；同时检查声明大小与实际传输字节数。这是连接器保护同步进程内存的限制，不代表钉钉平台的接口限额，也不读取上传大小配置 `MAX_FILE_SIZE_MB`。后续解析仍受解析服务配置限制。目录扫描完成后，超限或下载失败的文件会记录在部分成功的同步日志中，后续定时同步仍会重试这些文件。
- 保留来源文件路径中的目录层级。文件身份使用 `spaceId:fileId`。不同文件即使内容相同，也会分别导入。重叠的选择不会重复下载同一文件。
- 增量比较文件版本、修改时间、大小、名称、路径和扩展名。版本变化能检测到同一分钟内的编辑；移动和重命名也会触发重新同步。如果上游不返回版本和修改时间，每次同步重新读取该文件。
- 采用流式摄取，按页保存游标；较大页面另按每 50 个处理项保存一次。中断后重新列举目录，并跳过已经成功摄取且版本未变的文件。摄取失败的文件不记录成功版本。
- 全量同步保留旧游标作为删除对账基线，并支持中断恢复。只有所有选定目录完整列举成功后，才对源端消失的文件发出删除标记；任何目录访问或分页失败均不会据此推断删除。实际删除本地知识仍由「同步删除」开关控制。
- 该连接器只读取源文件，不修改或删除钉钉中的文件。短期签名地址仅用于下载，不保存为文档的来源链接。

## 常见问题

### 连接和目录浏览正常，但文件下载全部失败

启用 `SSRF_DNS_WHITELIST_ONLY=true` 时，仅放行 `api.dingtalk.com` 只能访问钉钉 API。
文件正文通过另一下载域名传输，例如 `zjk-dualstack.trans.dingtalk.com`，需要单独放行。
下载域名取决于文件的存储地域，请以服务端日志为准。

同步日志中的 `dingtalk_ssrf_blocked` 表示下载被出站策略拦截；服务端日志会保留被拦截的域名，
不会保存签名 URL。将可信下载域名追加到 `.env` 中现有的 `SSRF_WHITELIST_EXTRA` 列表，
保留原有条目及 `SSRF_DNS_WHITELIST_ONLY=true`。例如原列表只有 `api.dingtalk.com` 时：

```dotenv
SSRF_WHITELIST_EXTRA=api.dingtalk.com,zjk-dualstack.trans.dingtalk.com
```

执行 `docker compose up -d --no-deps --no-build --pull never app` 重新创建后端容器，
保留当前本地镜像并使环境变量生效，然后重试同步。
无需关闭 SSRF 防护，也不需要申请新的钉钉权限。策略拦截不会在本轮重复申请下载签名；
文件仍保留为待重试状态，调整配置后的下一次同步会重新下载。

### 其他问题

| 现象 | 排查方向 |
| --- | --- |
| 团队空间列表为空 | 检查应用是否发布、操作人 Union ID 是否正确，以及操作人是否有团队空间访问权限 |
| 测试连接成功，展开目录失败 | 检查 `Storage.File.Read` 和操作人对该目录的权限 |
| 目录可见但下载失败 | 检查 `Storage.DownloadInfo.Read`、文件下载限制及企业认证状态；`orgAuthLevelNotEnough` 表示企业认证等级不足 |
| `dingtalk_ssrf_blocked` | 将后端日志中的可信下载域名追加到 `SSRF_WHITELIST_EXTRA`，重建 app 容器后重试 |
| 部分文件没有导入 | 检查格式、512 MiB 下载保护上限、解析服务限制、下载权限和同步日志；原生在线文档不走此下载路径 |
| 删除的单独选择导致同步报错 | 检查权限或重新选择资源；不可访问的已选资源不会直接作为删除证据 |

## 开发验证

HTTP 模拟测试覆盖官方 API 路径、方法、分页、版本参数和签名刷新；连接器测试覆盖增量、失败重试、完整扫描后删除、全量断点恢复及跨空间身份隔离。真实企业联调需使用已开通上述权限的钉钉应用，验证团队文件列举、下载、修改、移动和删除后的同步结果。

实现位于 `internal/datasource/connector/dingtalk/drive_*.go`，共用现有钉钉客户端的认证、限流重试、下载大小限制和 SSRF 防护。
