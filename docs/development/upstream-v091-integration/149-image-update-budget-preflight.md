# 图片编辑完整索引输入预算预检

本批针对 `736519fa` 的 UpdateImageInfo：此前创建 OCR、更新 caption 和父块元数据后才更新向量，无法在超限时保留旧状态。现先构造独立候选（包括元数据、关系、来源定位和 BBox 的副本），用与 updateChunkVector 相同的纯 IndexInfo 构造器检查全部候选，首个数据库写入前拒绝超限。

预算计算完整的文档标题、章节上下文和正文；生成问题使用实际的 title+question，不错误叠加原块章节，也不移除原始问题空白后少计。沿用知识库及文档 override 的 token_limit 字符近似，返回 input_runes/budget_runes 和 tokenizer 未验证诊断，不调用模型估算，不切碎行级记录，不静默删减源文本。不需要 Embedding 模型的现有模式保留既有行为；关闭向量不等于所有索引流程都不需要模型。

三场景行为回归使用现有公共调用接口，可原样复制到冻结基线：超长 caption、新增 OCR、原父块上下文超限。首先断言没有数据写入，再验证预算拒绝、没有向量删除/索引/Embedding、旧行与子块数量不变；不允许基线因无关错误提前退出而伪装成缺陷复现。云端在相同测试源码上分别验证基线实际写入失败和候选保真通过，并运行已有权限契约与原始八项分块契约。

当前源码已实现；本机/云端验证、合入、测试部署、真实文档和生产验收需逐项记录，不由设计推断 PASS。本机 Service 测试仍可能受 Windows `-lrstrtmgr` 链接条件限制；云端 Linux 才能完成对应行为验证。

## 明确未完成

- 本批是确定性拒绝前预检，未把普通 UpdateChunk 的 Save 改造成 CAS，也不宣称数据库与外部向量调用原子提交；准入后的既有并发或下游失败仍可能部分持久化。
- RegenerateChunkQuestions、RegenerateKnowledgeSummary 的首次语义写入前预检尚未接入，摘要拒绝还需处理任务终态和防重复付费。
- 实际模型 tokenizer 尚未验证；下游 20,000 rune 静默截断策略仍需单独改为可解释的保真处理，不能据本批声称所有 Embedding 路径预算完成。
- 原八项历史 FAIL 已由 #387 同用例 CI 修复，58 及其原始失败收据保留；本批解决新的更新入口缺口，不重复开发或重复计算语义审计数。

原生 BM25 组件 A/B 另有实际基线失败：冻结业务题集使用 document:chunk 复合证据 ID（73 字符），超过原生 chunk ID 36 字符列。原始语料保留；155 项已确认可一一投影至真实 chunk UUID，两版本采用相同投影且正文/题文不变。首次失败退出后无测试 schema、会话残留或模型调用；第二次准备被资源准入拒绝，未创建输入目录或容器工作目录。该小样本仅 9 道来源生成、待审核题，完整 300 题及真实业务 A/B 仍未完成。MySQL 和现有唯一测试环境未修改。

Local validation: initial compilation FAIL due to unhandled ProcessOverrides error return; fixed. Subsequent Go compilation reached the native linker and FAIL due to missing -lrstrtmgr; behavior NOT_RUN on Windows. Exact CI linter initially reported three long lines; fixed; final exact golangci-lint v2.12.2 PASS (0 issues). Added-line width check PASS. Cloud same-case baseline/candidate behavior, deployment and real-business acceptance remain NOT_RUN.
