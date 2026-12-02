# RRF 与单路召回的同分稳定性

main 基线 `b7fe1019fd9a71e3f9449dbc4a7d99e478ca3ab5`。上游 #4869 / `cfdfe9b82` 的完整补丁和 v0.9.1 最终 `knowledgebase_search_fusion.go` / `knowledgebase_search_fusion_test.go` 已检查；相同目标函数没有其他需重复移植的最终差异。

本地 sortByScoreDesc 在同分时返回 0。单路去重和融合结果来自 map 遍历；bestRanks 的排序也未给同分输入建立固定顺序，因而相同候选随返回/遍历顺序变化，出现不同名次甚至不同 TopK。这会让 A/B 结果混入排序噪声。

直接复用最终修复：分数优先级不变，同分时按 ChunkID 升序比较。复用上游三组回归，覆盖比较器、bestRanks、vector/keyword/hybrid，在反转输入及重复构造下检查顺序与 RRF 数值。没有改变权重、阈值、模型、候选窗口、来源过滤或 Personal MCP 协议。

本地受控前后验证：Windows Go 1.26.11、`CGO_LDFLAGS=-lssp`，直接编译真实 fusion 源文件和完整同文件测试，避开无关 service 包 DuckDB 链接。原代码运行三个新增回归 **FAIL（1.901s）**，三种模式均出现顺序错误；修复后执行该文件全部回归 **PASS（1.820s）**。首次未带既有 -lssp 的构建失败单独保留，未算作算法基线。该文件测试不是完整 service 包验收，也不是业务 A/B。

父块/真实 ParadeDB race 工作流加入对应源路径和测试选择，完整 Linux CI **NOT_RUN**；真实业务 A/B 和生产验收 **NOT_RUN**。检索质量发布仍须真实 A/B，不能用这组确定性 fixture 代替。本批无迁移、模型调用或重新索引。

首轮 CI 的既有目录真实浏览器用例 **FAIL**：重命名后 5 秒内未出现新名称（run `46807502666`，其余 6 个浏览器用例通过）。未修改该产品路径或放宽断言。随后吸收已验证 main `824320ba95e30e87c44255a71e09ba06b882568d`，保留 #346 新增的 KnowledgeQA 测试和本批 RRF 测试，重新执行组合 CI；首轮失败凭据保留，新 head 尚未算 PASS。
