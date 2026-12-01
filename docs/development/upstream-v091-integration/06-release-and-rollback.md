# 发布与回滚

遵循已有 `docs/operations/production-release-provenance.md` 与 `scripts/ops/verify_release_provenance.py`。
第一批无数据库迁移、无全库重解析、无生产权限变更。

1. 每专项 PR 记录源基线、上游最终修复链、实际 diff、回归证据和已知 NOT_RUN/FAIL/BLOCKED。
2. 在隔离测试数据运行单元/集成与 PostgreSQL/ParadeDB 验证，CI 通过后合入 main。
3. 每次切换前重新 fetch origin/main，固定完整 source SHA 与不可变镜像 digest。
4. APP、Worker、前端及相关服务以同一已验证源版本发布；现有 provenance 脚本覆盖 APP/前端，Worker 仍须另留实际身份凭据，不能伪称脚本已覆盖 Worker。
5. 先测试环境，再按现有流程分批生产。记录切换前后容器身份、镜像/二进制/前端静态资源版本、migration 版本及业务验收。
6. 真实网页、Codex、Harness 验证检索/权限/MCP 写入/Wiki/数据源；未执行项明确 NOT_RUN。

回滚以保留的上一个配套镜像版本恢复 APP/Worker/前端，读取旧解析数据仍兼容。
解析修复不会自动改历史文档；不以旧数据库快照覆盖新增业务数据，不反向执行未经语义审查的迁移。
未来定向重解析需独立保存原文档/版本与任务凭据，回滚单个受影响文档，不对全库重建。

环境发现：旧 SSH `10.51.195.100:9052` 超时；2026-12-02 用户提供测试服务器 `172.30.232.42`，连接与服务探测进行中。
当前部署版本、生产验收：NOT_RUN。获得服务器地址不等于连接或部署成功。
