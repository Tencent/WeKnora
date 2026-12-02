# 统一发布产物与源码字节校验

本轮已合入：#335 `460ed5f36a03a45bbdac1e5aeb428d9fdb491417`、#336 `d48745790bf555c0bd60ce460aa1bea30f32930c`、#337 `78f7e2ccb1e29238295d4d48ce48ce2e1468dbfd`、#338 `704b7ced521f7f325caace61c718e58eff464961`、#339 `029557e029c12006c3d9a2bc9a89b5307241201b`、#340 `6561d038e109dcb89b8899a26186c91b80aabd7e`。逐项已执行/跳过检查见 acceptance 凭据；合入不代表已部署。

## 实际验证与打包问题

- 组合候选 `a66c1e5f3bbeec04b7bdbcef44caaba76fa1eb4d` 的 GHA Linux/ParadeDB 回归 run `46778356548`、固定 Go 1.26.7/Rust 1.98.1 原生构建 run `46778356554` 均 PASS。APP 确认链接 AnyDoc 0.2.4、锁定 ZIP 9.0.5。APP/前端产物均带相同完整源码 SHA 和文件哈希。
- 同候选已在独立测试服务器实际执行指标及检索/ParadeDB 回归，均 PASS，日志与哈希独立保留。通过本地 Engine API 创建且仅操作本专项标签的限额容器，完成后停止临时 PG。没有改动其他服务、业务数据库、数据卷或生产权限。这是受控 fixture 回归，不是实际业务 A/B 或 APP/网页部署验收。
- 本机 `core.autocrlf=true` 会影响 `git archive` 的部分文本内容。原 a66c 归档的字节校验门禁 FAIL：9 项代表性输入中 8 项与 Git 原始字节不同，全部在 LF 规范化后匹配；CI 原生输入与 Git blob 全部匹配。不能将该打包差异误判成旧镜像缺少安全补丁，也不能绕过校验直接发布。
- 修改归档命令，仅对本次调用设置 `core.autocrlf=false/core.eol=lf`，不改用户 Git 配置或工作区。新归档 9 项源码字节全部匹配 Git，凭据 `source-archive-line-endings.json`。旧归档、测试结果和失败记录保留；新 main 使用新目录重新暂存。
- 旧构建的 `vcs.modified=true` 来自工作区内生成的 release-material 目录。新工作流将输出放到 `/tmp`，在原生构建和 Go 编译前后检查工作区，并要求产物 `vcs.modified=false`。不修改、伪造 Git revision。

## 后续发布门禁

以实际最新 origin/main 构建 APP（含嵌入 Worker）、前端和相关 DocReader；验证 Git 源码字节、原生输入、实际二进制/静态文件、镜像配置及 rootfs。缓存只有在实际输入和输出证明成立时复用，不能只信镜像 tag 或工作区文件。依赖 lockfile 的 CRLF 差异必须先排除，再判断是否需要重装依赖。

独立测试服务器已暂存旧候选的构建产物，尚未部署新 APP/前端/DocReader。新 main 对应构建、定向真实业务 A/B、真实 Codex、网页、生产部署及生产效果仍 **NOT_RUN**。完整 300 题评测不作为其他独立稳定修复的统一阻塞条件；检索质量变更仍须针对性真实 A/B，解析保真与权限回归必须执行。

用户已明确允许跳过独立 Harness 客户端。该项记 **SKIPPED（用户授权）**；继续用真实 Codex、网页与可复现的自有验证脚本验收，不将自有脚本冒称 Harness 产品客户端，也不把它记为已执行的 Harness PASS。

已将实际执行过、SHA256 为 `44071fab6e19010431feb49a0b119e2da0f60d45dee157c54006a4dc2430bd88` 的 Engine API 回归脚本原样纳入仓库。普通用户、测试主机、目录、源码、产物哈希、资源标签均受约束；只停止本次创建的 PG。启动器从实际 operator commit 读取脚本，记录其 revision 与 hash，拒绝重放已启动目录。

```powershell
python scripts/ops/upstream_v091_test_host.py stage --sha FULL_SOURCE_SHA
python scripts/ops/upstream_v091_test_host.py artifacts --sha FULL_SOURCE_SHA --artifact-dir VERIFIED_ARTIFACT_DIRECTORY
python scripts/ops/upstream_v091_test_host.py start-engine --sha FULL_SOURCE_SHA
python scripts/ops/upstream_v091_test_host.py engine-status --sha FULL_SOURCE_SHA
```

上述是隔离回归路径；真实业务 A/B、真实 Codex 和网页单独保留结果。不会因为脚本运行成功就推定业务质量或部署通过。
