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

已用既有 CurrentUser DPAPI 凭据连接 `aqyfzx@172.30.232.42`，确认 `aqyfzx10`、UID 1000。
服务器约 3GB available memory、swap 已满、数据盘初始约 16GB 可用；编译转到 CI，测试机只运行预编译测试及小型独立 DB。
用户 2026-12-02 授权清理历史镜像/备份后，已成功清理超过 7 天的悬空镜像，释放 290,902,016 字节。
未删容器、数据卷或备份；历史镜像导出包扫描遇到不可读目录，清单标 FAIL，不能将其称为全盘扫描成功。
测试源码归档已在本专项目录暂存，暂存不等于部署；首次因服务器 Python 3.8 不支持 Path.is_relative_to 而失败，已修复兼容并重新校验归档哈希。
