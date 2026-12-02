# 飞书下载排队预算错误分类

这是既有 KnowHub 企业下载链路的本地稳定性修复，不冒充一项上游移植。基线 main `9652a3602b230da1391d8356a1e63129a99f3329`。PR #349 的完整 CI 重跑在 `TestBinaryDownloadTotalBudgetCannotBeExtendedByProgress` 返回 unclassified 而非 transient 后失败（run `46806637372` attempt 2）；attempt 1 的 canary 失败单独保留。

## 可复现原因

`rate.Limiter.Wait` 会在预计排队时间超过请求 deadline 时立即拒绝，此时 context 本身尚未过期。原 policy 已将它包装成 DeadlineExceeded，但下载外层仅检查 bounded.Err；如果尚未实际到期，该错误缺失 APIError 分类。新增用例用真实 limiter 的已耗尽配额和小时级间隔确定性触发该路径，既不依赖 100ms 定时竞争，也不发 HTTP 请求。

policy 给这类预测预算拒绝加入私有标记，继续保持 errors.Is(DeadlineExceeded)。下载外层只在本地下载期限短于调用方期限时将该标记归为 transient/feishu_timeout，并保留原 operation。没有将任意带 deadline 的安全拒绝归为可重试错误。

## 实际验证和边界

- 新增确定性用例在旧实现 **FAIL（1.958s）**，错误为 `context deadline exceeded: rate limiter wait: ...` 且不能匹配 ErrTransient。
- 最终选择用例 **PASS（1.811s）**，覆盖排队预算分类、已取消调用方、已到期调用方、尚未到期但更短的调用方期限，以及带 DeadlineExceeded 原因的安全拒绝。
- 本地最终完整 Feishu core 包 **PASS（5.126s）**，Windows Go 1.26.11、`CGO_LDFLAGS=-lssp`。修改前原 100ms 用例重复 100 次也 PASS（12.005s），没有把它称作原 CI 失败复现；确定性回归专门补齐原测试未稳定命中的排队路径。
- 用例验证没有出站请求、没有增加 retryCount。保留调用方取消和安全拒绝的原错误，不移除限流、来源校验、同用户 OAuth 刷新或模型防重复调用机制。
- Linux/race/真实 PostgreSQL 相关 CI **NOT_RUN**；真实飞书资料、测试环境部署和生产验收 **NOT_RUN**。待其适用检查通过后，再让 #349 在包含本修复的源码上验证，不能宣称先前失败已通过。

无迁移、权限变更、任务清空、生产调用或历史文档重建。
