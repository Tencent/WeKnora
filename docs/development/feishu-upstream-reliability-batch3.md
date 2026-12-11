# 第三批：Wiki 身份与文档完整性

选择性适配 Tencent/WeKnora #6727/#6744、#5862、#6274、#6114/#6420、#5353，不整体复制上游 PR。保留 KnowHub main 的 #578、#579、#580、#581、#585、#586、#587；每次合并前重新核对 main、PR HEAD 和 CI。

## 原始缺陷及实现

Wiki 按 obj_type + obj_token 在完整选中范围内确定身份，再发布各根目录。ListingOnly 保留枚举存在性及删除保护，不表示某修订已成功发布。部分目录失败不能排除可访问的快捷方式。

真实测试发现配置编辑会清空游标：先发布快捷方式，再把原文根放到前面，两轮均产生 4 条知识而非预期 3 条。首次同步后的状态还可能是 unmanaged，不能仅保护 active。Repository 现在仅在 Wiki 根增加或重排、其余配置与凭据不变、状态允许时保留事务中锁定的数据库游标；仍提升执行代际并取消旧执行。凭据变化、移除根和保护状态保留既有失效规则，不采用调用方游标。

游标缺失时，Repository 按租户、知识库、数据源读取已发布知识的四个身份元数据字段，不读正文、标题或凭据。服务只向 Wiki 连接器传递该服务端快照，Drive 和 ReferenceLinks 不进入此路径。本轮可访问对象与历史对象 token/type 一致才沿用旧 ExternalID；多个历史别名原位刷新，不自动删除重复知识。身份历史不是权限或修订确认；未知修订使用独立哨兵，不能匹配提供方编辑时间。现有部分失败、删除、检查点和原子发布保护继续生效。

XLSX 复制源 data_type，保留 =1+2、#N/A 等字面文本。Excel 使用 CSV 字段序列化，保留引号、逗号、换行、来源行号、上下文及父子块。Docx 支持人员/文档引用和公式，使用动态 Markdown fence。错误分类使用 errors.Is/As、APIError.Operation、Category 和 ProviderReason；UI 仅返回固定安全分类。

## 已执行验证

下列真实结果属于隔离候选版，不冒充最终 main 验收。原始失败和私有响应保存在测试主机任务目录。

| 版本及范围 | 实际结果 |
| --- | --- |
| 补丁前根扩展 | 两轮重现 4 条知识；重复记录全部保留 |
| 5f7bdc2b：快捷方式优先→增加原文根→重排 | 知识数 2→3→3；重排新增/更新/删除均为 0 |
| 同版原文 V2 | 仅更新一个稳定 Knowledge ID；无关 Chunk/向量哈希不变，无悬空向量；真实 REST/MCP 关键词、语义检索通过 |
| 331119583a2798c72ad87c2ff4d20a0d5374e348：历史别名 | 原有 4 个 ID 保留，两条别名更新 V2，新增/删除为 0；无关知识/Chunk/向量不变；两条别名均经真实 REST/MCP 确认 |
| 同版真实暂停/恢复 | 先确认 Worker SQL 执行权再暂停，游标保留，暂停未被覆盖；恢复成功，后续三轮切换业务快照不变 |
| 同版 Linux 原生 race | handler/router/repository/service/datasource/core/Drive/Wiki 全通过，SQLite/PostgreSQL 身份读取及状态测试实际执行 |
| 同版独立 loopback PostgreSQL/Redis | Wiki 子进程崩溃/重启/检查点测试通过，169 秒；HTTP 模型是本地 fixture，不是飞书真实 API |
| Parser | 锁定环境、真实脱敏 Docx Blocks 协议及合成边界 fixture；最新完整结果以对应 HEAD CI 为准 |

## 条件、失败及 NOT_RUN

- 跨空间原文失权、另一空间快捷方式仍可访问：NOT_RUN，用户明确暂缓至生产阶段专用资源验证，不撤销现有空间成员。HTTP fixture 不替代此项。
- 基础 race 未配置 Wiki 专用 DSN 的跳过，已通过独立 loopback PostgreSQL/Redis 补跑；直接启动的 subprocess helper 按设计跳过，由父测试实际启动。
- 一轮无变化同步开始前已有 Wiki 待处理任务，期间发生两次模型调用及一次结果不确定。保留失败，不计零调用通过；旧知识、Chunk、向量和 Wiki 快照不变。后续从无待处理任务状态重新计量。
- Embedding 缺少独立 HTTP 尝试计数器：NOT_RUN；没有新 staging attempt 不等于测得 HTTP 次数为零。
- 模型语义检索一次 embedding_timeout，一次相同查询的有界重试成功，初次失败保留。
- 默认 Wiki 刷新曾安全拒绝 source_version_changed。自建测试 KB 启用既有文档选择模式后，V2 正文和所有六个 Wiki 页可通过真实 MCP 读取，来源证明已变化；条件结果不替代默认路径验收。

0c38ef74d 的 23 个 workflow 为 22 成功、1 条件跳过。随后 main 新增 #587，分支保留修复并重新执行适用 CI，不能用旧 HEAD 成功替代。

## 回滚

排空受影响测试同步后回滚本批代码。没有数据库/游标格式迁移、全库重解析、向量重建或历史数据清理。升级前保留数据库、配置和镜像备份。最终 main 的统一构建、部署、回归及生产发布准备仍须完成。
