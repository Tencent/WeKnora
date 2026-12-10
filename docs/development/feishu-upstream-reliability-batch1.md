# 飞书上游可靠性：第一批

基线于 2026-12-10 重新 fetch：KnowHub `819a6f41145f285ffebe488c6c678c167775b378`；Tencent `22f68558b4f8d68fad06de61532d12bad5cee77e`。分叉 2603 / 1276。逐项实现最小修复，没有 merge 或 cherry-pick 上游。

收尾再次获取后KnowHub main推进至`13d4ebc828e81a6904a35979ae630cecbd4494aa`，本批已重放到该最新基线（2611 / 1276），完整保留新增Wiki页面保留和任务重新入队修复。Tencent main未变；本轮没有修改或合并生产main。

## 缺陷与设计

- [Tencent #6343](https://github.com/Tencent/WeKnora/pull/6343)：`routes_auth_tenant.go` 原本把进程全局 DocReader reconnect 放在租户 API Key 组内，使用 `g.Admin()`；Handler 无独立检查。现在路由独立注册，明确拒绝 API Key 并要求 SystemAdmin；Handler 再检查系统身份及两种 API Key 上下文。成功记录 tenant_id=0 的系统审计，不记录地址或凭证。保留现有 SSRF 校验。
- [Tencent #6040](https://github.com/Tencent/WeKnora/pull/6040)：`PauseDataSource` / `ResumeDataSource` 原调用 `dsRepo.Update(ctx, ds)`，会写回旧游标及结果。现在调用 `UpdateStatus`，仅修改 status、updated_at。额外发现 Worker `UpdateSyncState` 会覆盖暂停：用 SQL CASE 保留数据库中的 paused，关闭相反方向的竞态。

## 验证范围

新增路由测试覆盖 RBAC 开/关、Viewer/Admin/Owner、租户与平台 Key；Handler 测试覆盖直接调用拒绝、SystemAdmin 成功、SSRF 拒绝、系统审计。Repository 测试覆盖 Worker 在暂停前/后完成，重复十轮暂停恢复，检查游标、时间、结果、错误、配置、每日 02:00 排程及删除策略不变。现有排程生命周期和失败回滚测试继续纳入。

本批不修改 Knowledge、Chunk、向量、个人 OAuth、凭证选择、检查点发布与资源权限代码。数据库测试使用隔离内存 SQLite；没有连接或修改生产数据。未提供真实飞书访问凭据，本批没有宣称真实 API 验收通过。CI 由 `upstream-feishu-reliability.yml` 运行原生组件和 race；结果以 PR 上的实际运行状态为准。

## 回滚

回滚本批提交即可，无数据库迁移或数据格式变更。回滚会重新引入已修复权限与游标覆盖漏洞，因此应先停止暴露 reconnect 接口并暂停受影响同步。禁止直接在生产 main 上执行。
