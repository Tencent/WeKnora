# v0.10.0 发布核对记录

## 比较范围

上一正式版为 2026-11-24 发布的 [v0.9.1](https://github.com/Tencent/WeKnora/releases/tag/v0.9.1)，对应 `71c32af9273482e0dad013d0e3bea2f4d719516c`。本版以 2026-12-25 的上游 main `64b61564d115d6f8a14c9aca7bdfe844ac64da5e` 为核对基线。[固定范围对比](https://github.com/Tencent/WeKnora/compare/v0.9.1...64b61564d115d6f8a14c9aca7bdfe844ac64da5e)

基线包含 523 个提交和 1,603 个变化路径，新增 452 个、修改 1,140 个、删除 11 个。[提交清单](release-v0.10.0-commits.tsv)按 Git 提交者日期记录，包含此次合并、但原始提交日期早于 v0.9.1 的分支提交。[文件清单](release-v0.10.0-files.tsv)列出两棵源码树的差异。两份清单都不包含本次发布准备提交。

## 发布材料

- [双语公告与升级须知](release-v0.10.0-announcement.md)使用仓库内的截图和文档。官网部署独立进行，四种语言的 README 在官网切换前即可阅读本版说明。
- [官网版本页](../website-docs/07-releases/v0.10.0.md)提供模型用量、Wiki 恢复、来源说明和重解析的界面示例。[首页](../website-docs/homepage/app/page.tsx)使用相同的四张图。语音输入、凭据和搜索图文作为常设内容保留，历史视频沿用 v0.9.0 标识。
- [英文变更记录](../CHANGELOG.md)列出兼容性变化。[数据库指南](../website-docs/06-development/02-database-schema.md)覆盖 PostgreSQL 和 SQLite 的版本号与各次增量迁移。
- [官网部署指南](../website-docs/README.md)说明如何通过 `npm run package:site` 生成 `weknora-site-v0.10.0.tar.gz`。静态包和 Nginx 配置单独交付。

## 变更依据

| 范围 | 已合入的变化与对应限制 |
| --- | --- |
| [模型用量](https://github.com/Tencent/WeKnora/pull/6998) | 升级后计量。预算拦截和故障切换默认关闭。对话已经开始输出后不会重放。 |
| [智能体工具调用](https://github.com/Tencent/WeKnora/pull/7036) | 反复失败或没有新证据时停止工具循环，尝试利用已有结果作答。浏览器接管与后台任务另有等待条件。 |
| [索引切换](https://github.com/Tencent/WeKnora/pull/6968)、[向量重建](https://github.com/Tencent/WeKnora/pull/6257) | 原地重解析在新索引就绪后切换。`reembed` 复用已完成解析的分块与问题，按批次更新索引。OpenSearch 旧条目需要主动重建。 |
| [MiniMax M4](https://github.com/Tencent/WeKnora/pull/6559)、[多副本](https://github.com/Tencent/WeKnora/pull/6848) | 兼容 OpenAI、Anthropic 的两种接口都支持 M4 推理。配置 Redis 后默认共享流状态，显式内存模式保留。 |
| [Wiki 重试](https://github.com/Tencent/WeKnora/pull/6597)、[长文档提取](https://github.com/Tencent/WeKnora/pull/7034)、[来源说明](https://github.com/Tencent/WeKnora/pull/7038) | 恢复时复用已保存的计划。大型实体页与概念页可按来源更新，正文回滚不会恢复已撤回的来源。 |
| [重解析](https://github.com/Tencent/WeKnora/pull/7039)、[WPS](https://github.com/Tencent/WeKnora/pull/6278)、[DOCX 预览](https://github.com/Tencent/WeKnora/commit/3d8a814284a4622f48c9353df37044d3c8265142) | 文档显式设置优先，历史完整快照有单独的兼容规则。WPS 导入与 DOCX 网页预览使用不同的处理路径。 |
| [企业微信微盘](https://github.com/Tencent/WeKnora/pull/6976)、[空间选择](https://github.com/Tencent/WeKnora/pull/6992) | 从授权可见空间选择同步范围。导入内容按目标知识库权限管理。 |
| [会话密钥](https://github.com/Tencent/WeKnora/pull/6935)、[映射编辑](https://github.com/Tencent/WeKnora/pull/6974)、[内置值](https://github.com/Tencent/WeKnora/pull/7206) | MCP 动态请求头在工具调用时发送。调用者信息不能代替接收端的授权检查。 |
| [表格查询](https://github.com/Tencent/WeKnora/commit/406dec26f02c9ea1b2c3f1a50e93db7e5a95ec77)、[移除数据库工具](https://github.com/Tencent/WeKnora/pull/7260) | `data_analysis` 的已保存选择映射到 `query_table`，参数需要调整。`database_query` 移除后不自动替换。 |
| [解析服务认证](https://github.com/Tencent/WeKnora/pull/6621)、[嵌入授权](https://github.com/Tencent/WeKnora/pull/6623)、[沙箱端点](https://github.com/Tencent/WeKnora/pull/6612)、[密钥检查](https://github.com/Tencent/WeKnora/pull/5146) | 升级须核对服务间令牌、签名密钥、私网端点配置和原加密密钥。 |
| [数据库](https://github.com/Tencent/WeKnora/pull/6895) | SQL 迁移随应用编译。SQLite 时间戳采用 UTC 表示，应用与迁移脚本均支持 PostgreSQL TLS 模式。 |

## 本地核对

| 项目 | 结果 |
| --- | --- |
| 升级与重复启动 | 用 v0.9.1 标签中的迁移文件建立隔离的 PostgreSQL 17（ParadeDB）和 SQLite 库。写入文档、会话、消息、MCP 服务、Wiki 待办和页面，使用候选版内嵌迁移连续执行两次。版本分别由 137 升至 147、由 53 升至 61，均为 `dirty=false`。两轮检查均保留六类样本，带偏移的消息时间戳保留原时刻。数据库测试和双库结构对照通过。 |
| Go 服务 | 覆盖模型治理、微盘连接器、工具、智能体、MCP、处理器、沙箱、聊天流程与内置产品文档。附件过期与沙箱回收测试此前绕过 UTC 写入，在上海时区复现失败。修正测试数据写入后，两项用例在上海、UTC 和洛杉矶时区通过，服务包在上海时区通过。 |
| 关键功能 | 40 项专项用例通过，覆盖工具循环、重解析和任务恢复、索引重建、OpenSearch、MiniMax M4 适配、Redis 流管理和跨副本调度。 |
| 补充检查 | 增量 Go lint 报告 0 项。全仓 lint 与基线报告相同。服务包额外竞态检查中，6 个用例的测试数据竞态均可在未修改基线复现。改动的两个用例在三个时区各自独立运行 3 次竞态检测通过。同一进程重复执行附件用例时仍会复用同名 SQLite 内存库，导致主键重复，基线亦如此。 |
| 前端 | Node 24.24.0 下 3,264 项通过，1 项需显式提供浏览器路径的测试跳过。类型检查和生产构建通过。 |
| 部署元数据 | Helm 3.19.0 lint、15 项 chart 测试、默认和覆盖标签检查通过。主 Compose 的 full 配置渲染出 app、ui、docreader 和 sandbox 的 `v0.10.0` 镜像。 |
| 官网包 | 85 篇文档的 453 个站内链接、60 个 Mermaid 图、88 个静态页面和 467 个本地路由或资源检查通过。解压包与构建目录逐文件一致，使用仓库 Nginx 运行层检查 63 项资源、端口、压缩和错误页，并核对 v0.10.0、v0.9.1、v0.9.0 页面及本版四张图。 |

## 发布核验

使用合入后的最终提交打 `v0.10.0` 标签。核对[镜像工作流](../.github/workflows/docker-image.yml)的 app、ui、docreader 和四种 sandbox 镜像是否同时提供 Linux amd64 与 arm64。正式版本及提交以 [GitHub Release](https://github.com/Tencent/WeKnora/releases/tag/v0.10.0) 为准。Lite 安装包使用独立的手动工作流。

本轮本地检查使用隔离数据库和测试数据，未连接真实企业微信租户或付费模型服务。使用这些集成的部署在恢复流量前应以自己的授权和配置验证。
