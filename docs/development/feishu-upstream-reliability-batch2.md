# 第二批：应用 Token 恢复与编辑会话

初始基于 KnowHub `819a6f4`，收尾重放到最新main `13d4ebc828e81a6904a35979ae630cecbd4494aa`，不依赖第一批并保留新main的Wiki修复。参考 [Tencent #5859](https://github.com/Tencent/WeKnora/pull/5859) 与尚未合并的 [#6487](https://github.com/Tencent/WeKnora/pull/6487)，按本地结构重写最小补丁。

## 原始缺陷与实现

`core/client.go` 只对个人 OAuth 提供被动刷新；共享应用 Token 被拒绝时会一直沿用缓存。本次在同一个 `doRequestBytesLoop` 中增加一次身份恢复预算，JSON 与二进制共用。处理 HTTP 401、99991663；真实只读测试进一步发现人为无效的缓存返回 HTTP400/99991668，因此也将该明确 Token 拒绝码纳入同一次身份恢复预算，仍明确排除 403。对缓存加锁并比较被拒 Token，防止旧响应清掉新 Token；重新获取仍走现有限流器，恢复不占用 transient 重试预算。个人 OAuth 的持久化刷新、实时身份检查和 fail-closed 分支保留。

`DataSourceEditorDialog.vue` 原保存流程在凭证 await 后重新读取 `tempDsId`、`form`、`props.kbId`，旧保存可写到新数据源。现在提前深拷贝完整请求、凭证、模式、目标 ID 和编辑状态；每个 await 后校验 drawerSession。同步 watcher 对关闭、重开、目标/知识库切换使旧会话失效；卸载及凭证模式切换也失效。临时草稿带创建会话归属；保存中的草稿不由关闭清理，成功提交后不会因为后续 triggerSync 未返回而被删除。

## 验证与局限

- 新增 HTTP 200/401/403 × JSON/下载组合测试，含零 transient 重试预算、仅一次恢复、过期响应不删除新缓存。
- 前端现有运行时组件测试继续覆盖系统/自定义应用切换；新增延迟凭证更新时切换目标、延迟保存返回时重开编辑器。
- 本批不写 Knowledge、Chunk 或向量，未改变个人单篇导入语义、发布检查点和 02:00 排程。相关真实 API、权限失效及端到端历史知识不变性需单独验收；不能把 mock 测试视为真实飞书通过。
- CI：`upstream-feishu-token-editor.yml`，实际状态以 PR 检查为准。
- 显式启用的 `TestTenantTokenRecoveryLiveReadOnly` 使用DPAPI测试机应用凭证（只在进程内存传递），通过真实Feishu API拒绝人为无效的本地缓存、重新获取Token并成功完成JSON请求。测试关闭transient重试，保留共享限流2RPS/burst2。没有输出应用凭证或原始响应，没有启用应用、触发同步或修改资源。此项为真实JSON Token恢复PASS；不能推及真实文件下载、真实Token自然过期、资源正文权限或完整接入验收。

## 回滚

回滚本批代码即可；无迁移、无新存储结构、无生产数据操作。回滚会恢复旧 Token 失效及编辑竞态风险。
