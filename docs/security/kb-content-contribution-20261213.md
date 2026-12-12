# KnowHub 编辑角色知识贡献权限修复

状态：源码修复与验收进行中。未通过全部验收前不应作为生产发布证明。

## 生产只读诊断

2026-12-13 北京时间观察：APP/Frontend 为 `a02392fb7a6f946d13bc28d20f0b0fa23c3b1638`；DocReader 为 `0f70d32892921bede84b69eb14df189ab5a6d91b`；MCP 为 `84c99adc87447d6abdc6e004b47a6dcbb98d396b`。本次开始时 origin/main 为 `b872c0d3968d0bdb724143d9a22b64b2d9af56c3`。生产与 main 并非同一版本；两版文件上传、URL、manual 路由都组合了 `OwnedKBOrAdmin` 和 `KBAccessWrite`。

在只读事务中查询实际生产 `audit_logs`、`users`、`tenant_members`、`knowledge_bases`、`kb_shares`：

- sunxiaohua 的用户 ID 为 `0492e181-16aa-42d3-b563-a192c14e88cb`，有效账号。
- 目标库 `c0996d8e-d6b9-4589-ae39-bba2f34985ac` 属于空间 10009（开发-嵌软），创建者为 `0d66f686-9336-45c9-8452-fbe9d5758470`，非该上传用户，类型 document。
- 北京时间 **2026-12-11 16:12:50.861874**、**16:15:00.717097**：`rbac.access_denied`，actor_role=`contributor`，tenant_id=`10009`，method=`POST`，request_path=`/api/v1/knowledge-bases/:id/knowledge/file`，details.raw_path 为实际目标 KB 路径，details.required_role=`admin`。
- 当前成员关系已是 admin，更新时间为当天 16:54:37.794702。用户确认这是临时解决上传的人工升权。本次不更改其角色。
- 当天 17:08:05.845741 记录 admin 身份 `knowledge.created`、outcome=`accepted`，标题为所报 PDF。这证明升权后的接受，不证明 contributor 问题已修复。
- 目标库仅查到一条已于 11 月 30 日删除的 viewer 共享记录。

APP 当前容器始于 12 月 12 日，保留容器列表只有当前 APP；当前 Docker 日志在故障时间范围内没有匹配记录。未取得截图 Request ID，不能虚构原始 APP `have/need/creator` 日志。审计已独立记录原请求空间、角色、路径、拒绝要求；源码对应错误文字由 `RequireOwnershipOrRole` 唯一发出，路由中对应 `OwnedKBOrAdmin`。私有绑定事实仍需单独查询确认。

## 修改前后矩阵

| 访问身份 | 原普通贡献权限 | 修复后普通贡献权限 | 管理/删除策略 |
|---|---|---|---|
| 同空间 contributor，非创建者 | 所有权守卫拒绝 | 目标库 Editor 写授权通过即可贡献 | 保留现有策略 |
| 同空间 contributor，创建者 | 允许 | 允许 | 保留现有策略 |
| viewer，含降权后的创建者 | 拒绝 | 拒绝 | 保留现有组织资产删除策略；不将“所有删除均拒绝”作为新规则 |
| 未共享的跨空间用户 | 拒绝 | 拒绝 | 不变 |
| 跨空间共享 editor，且角色满足 contributor | 可能被创建者守卫误拒 | 按实际共享范围允许 | 不授予 KB 管理权限 |
| 共享 viewer / 仅智能体可见 | 拒绝 | 拒绝 | 不变 |
| 他人私人库，即使本空间 admin | 拒绝 | 拒绝 | 不变 |
| Scoped API Key | capability + KB 范围 | 保留 ingest 和 KB 范围约束 | 不变 |
| 8443 / Go Personal MCP | 独立入口约束 | 保留入口约束 | 不变 |

普通贡献范围：文件/URL/manual 创建、目录创建/重命名、文档更新、摘要重生成、manual 更新、重新解析/取消、图片信息、文档标签修改、目录内移动、已有同空间跨库移动。跨空间文档移动仍被原规则拒绝。FAQ、Chunk 删除、Wiki 管理、KB 模型配置、成员管理不在本次放宽范围内。

## 上游

拉取 Tencent/WeKnora main 为 `ff44a4e2e8ac912443ee30cb196edb16863e30a3`，仍保留上传 `OwnedKBOrAdmin`，没有直接解决本次企业协作要求的已集成补丁。本次复用现有 Contributor、KBAccessWrite、操作授权 grant、共享 cap 和 API-key gate，定制调整普通贡献路由及 body 型操作的重复所有权检查；不全局更改所有权策略。

- [#5295](https://github.com/Tencent/WeKnora/issues/5295)：同空间细粒度 KB ACL 提案，仍 open；不是可直接应用的上传修复，也不在本次增加数据库 ACL 的范围。
- [#3098](https://github.com/Tencent/WeKnora/issues/3098)：共享只读 UI 与实际权限问题；保留共享授权优先原则。
- [#2991](https://github.com/Tencent/WeKnora/issues/2991)：编辑角色加载管理员配置依赖失败；不借此放开核心模型/基础设施配置。
- [#4741](https://github.com/Tencent/WeKnora/issues/4741)：共享上传使用错误空间模型；保持目标库执行空间和原始调用者身份分离。

## 验证和发布

本地前端权限/队列测试 28/28 通过，包含新增的 403 停止同库排队、无自动重试、其他库独立处理测试。

Windows 原生 Go 初次链接失败：pg_query_go 的 `__stack_chk_fail`。追加 MinGW 外部链接 `-lssp` 后，access/middleware/handler/router 的选定回归通过；access 在该正则下无匹配测试，不能记为完整 access 回归。新增 HTTP 路由矩阵使用真实路由、中间件与 handler，持久化/解析为 stub，因此文件扩展名矩阵不是实际 PDF/DOCX/XLSX 解析验收。

专用 CI 为 `.github/workflows/kb-content-write.yml`。完整 CI、真实角色浏览器、真实解析/Chunk/向量/Wiki、测试统一部署、PR/main SHA 和生产部署版本将在实际执行后更新。未执行项不得以历史验收或管理员成功上传替代。
