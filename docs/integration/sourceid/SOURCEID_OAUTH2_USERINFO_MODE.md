# 已有 OA 的 OAuth2 Access Token → UserInfo 正式模式

用户已明确要求开启已有 OA，并确认原链路为授权码取得 Access Token，再使用 Access Token 调用 UserInfo 取得用户身份。本模式把这条明确的 SID 身份接口契约独立为 `oauth2_code_userinfo`，不会把正式 JWKS 修复作为该模式前提，也不自动从 OIDC/JWKS 失败降级。

## 与成功历史的关系

历史 `code_flow_tls_userinfo` 已经使用当次正常 TLS Token 响应与 Bearer UserInfo，具有 state 一次消费、code 重放预留、短期来源 receipt 和业务账号映射；但额外读取同一响应内未经 JWKS 验签的 ID Token 声明，并依赖临时策略批准。测试 `continuous_test` 曾真实通过，生产 `time_limited` 当前因旧批准到期而503。

新模式完全忽略响应中的 ID Token，包括其 sub、issuer、audience、exp、nonce 与员工字段。它使用当次代码兑换取得、仅驻留当前调用内存的 Bearer 调用固定 SID HTTPS UserInfo，将该接口自身的非空字符串 sub 和已获准员工/邮箱字段作为身份来源。不会宣称 OIDC ID Token 验签或远端 nonce 验证成功。

[OAuth2授权码流程](https://www.rfc-editor.org/rfc/rfc6749#section-4.1)不要求 ID Token；OAuth2本身也不规定通用“登录身份”。此处身份语义来自已明确确认的 SID UserInfo 企业接口契约，而非任意资源接口。`expires_in` 在OAuth2 Token响应中为推荐字段；历史实际响应schema未见该字段，因此不能引入必须提供该字段的兼容性阻断。[OIDC UserInfo](https://openid.net/specs/openid-connect-core-1_0.html#UserInfo)的标准验证与本显式OAuth2适配模式分开，标准 `jwks_signature` 不变。

## 显式配置

默认仍为标准 `jwks_signature`。仅经测试、CI、审核和正常发布后，为 SID 实例显式选择：

```dotenv
SOURCEID_VALIDATION_STRATEGY=oauth2_code_userinfo
SOURCEID_OAUTH2_USERINFO_CONFIRMED=true
SOURCEID_OAUTH2_USERINFO_POLICY_REF=<本次用户明确恢复AccessToken/UserInfo模式的受控引用>
OIDC_AUTH_ENABLE=true
SOURCEID_ENABLE=true
SOURCEID_CLAIMS_SOURCE=userinfo
OIDC_AUTH_USER_INFO_TRANSPORT=bearer_get
```

旧 `SOURCEID_TLS_USERINFO_EXPIRES_AT` 和批准引用原样保留，不延长；旧模式依然拒绝已到期批准。新模式具有独立确认开关和引用，不照搬测试 continuous 生命周期，也不移除全局严格配置预检。

其余保持原有已批准契约：固定 SID issuer、Client ID/Secret、`client_secret_basic/oauth_form`、原登记 HTTP callback、openid scope、PKCE配置、员工/可信邮箱策略、普通SSO准入、已有账号绑定与企业/JIT范围。Token/UserInfo只允许精确固定的 SID HTTPS端点、正常证书链和主机名、TLS1.2以上、JSON200且不允许重定向。

## 事务与生命周期

- state继续签名并在持久事务中一次消费；nonce用于本地事务/配置绑定，既不从 ID Token 获取，也不把它报告成远端验证。
- code在发送前持久预留，24小时内不可重复兑换；不做自动重试或失败后回退。
- 兑换receipt绑定服务实例、配置、当前state事务、Bearer摘要及固定两分钟/原事务截止期限，只可消费一次。`expires_in`如存在须为正整数字值，并只可缩短期限；过大值不允许溢出。
- 缺少`expires_in`时不猜测真实Token寿命、不读取ID Token.exp；只允许当次短期receipt内立即向权威UserInfo验证Bearer。服务端401、超时、非TLS、重定向、缺sub、员工/邮箱冲突均安全失败。慢UserInfo返回后重新检查receipt，过期不得写业务行。
- Bearer不保存、不刷新，也不当作KnowHub业务会话。业务会话继续原有批准期限、账号与成员检查、退出撤销及旧Access失效。切换提供方模式不主动撤销合法既有会话。

用户暂不能参与人工认证，因此本轮不启动真实员工浏览器、隧道或授权码流程。可在发布后核验OA入口恢复、产生正常302与已有合法会话保持可用；真实员工登录仍须如实记为未执行。Mock服务/Handler/Vue浏览器成功不能替代真实人工验收。

## 隔离验证

新增实际服务测试覆盖无IDToken成功、伪造IDToken无身份影响、state/code/receipt重放、缺sub/员工、UserInfo401/重定向、提供方过期期限、受控TLS拒绝、账号绑定冲突、退出旧Access拒绝及旧模式会话跨显式切换保持有效。Handler/Vue集成复用真实账号、映射、结果Cookie、Portal、退出和权限断言；Token/Profile端到端使用SID域名证书与正常测试CA校验，浏览器authorize只路由到本地合成提供方。

最终通过与否以精确提交的LinuxCI/真实测试事件为准；尚未完成的验证不记通过。独立JWKS异常证据仍保留，用于标准OIDC模式后续修复，不用于关闭本OAuth2模式。
