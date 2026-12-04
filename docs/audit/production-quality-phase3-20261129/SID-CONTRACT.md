# 第三阶段 SID 正式契约核查

核查时间：2026-11-29 22:36–22:38 北京时间。生产源码：`f71b228cc88a62c47bc13da189523b1007a97848`。**正式 SID 登录尚未验收。用户目前不能参与认证，本轮不启动真实授权、浏览器或隧道，也不重复索取参与、密码或 Token。**

## 两个独立事实

新登录 HTTP503 来自临时批准到期门禁。生产仍显式配置 `code_flow_tls_userinfo/time_limited`，批准截止 `2026-11-29T06:00:00+08:00`。实测配置接口返回 `enabled=false/unavailable=true`；获取授权地址接口503，无重定向和 Cookie。没有发起真实 SID authorize、兑换 code、绑定账号或签发业务会话。保留 PR291 的提供方启动故障隔离，未延长批准。

另有正式 JWKS 发布不稳定的独立证据：连续三次初查及六次复核均 HTTP200，每次只返回一个无 `kid` 的 RSA2048 公钥，但存在两种不同的 RSA 材料。使用同一持续 TLS 连接、同一目的 IP 和同一证书，UTC `14:37:47.030608` 与 `14:37:47.088613` 的响应依次为 B、A。两者是排除 `kid` 后的 `kty/n/e` 材料差异，不是历史旧指纹中的元数据格式差异。

| 公钥材料 | SHA256：排序且紧凑编码的 `kty/n/e` JSON |
|---|---|
| A | `c8cbd50cd1bbb645dc7f7131b4f3e306a4fe94da6d9f120c86fbba11a9c79595` |
| B | `b49f70c8cacfd7f95b48fe2d2712833f2c0e1bed3dfde976e13aa1178c78dc55` |

此处是公开公钥材料指纹，不是员工标识或 Token 哈希；显示编码不称为 RFC7638 thumbprint。响应声明 `Cache-Control: no-cache, no-store, max-age=0, must-revalidate`，没有 Age/ETag/Via。**证据证明不同公钥材料交替，尚不能确定后端节点原因，也不能证明当前某个 ID Token 已失配；本轮没有取得新的真实 ID Token。**

Discovery、JWKS 和匿名 UserInfo 的标准证书链/主机名验证通过，匿名 UserInfo 返回401；这不等于已认证 UserInfo 通过，也不能用来复验容器内部信任库。本轮不把正式故障归因于 CA。

## 接口契约与尚缺证据

| 项目 | 当前元数据或配置 | 仍需正式验收 |
|---|---|---|
| issuer | `https://sid.ruijie.com.cn`，Discovery 与运行配置一致 | 新 Token 的 iss |
| client/audience | Client ID `knowhub` | 新 Token 的 aud/azp |
| Discovery | `/oidc/.well-known/openid-configuration` | 本轮200 |
| authorize/Token | `/oidc/authorize`、`/oidc/accessToken` | 一次正常授权码流程 |
| JWKS | `/oidc/jwks`，由 Discovery 获取 | 签发私钥与已发布公钥对应、节点一致性、轮换窗口 |
| 算法 | 元数据公布 `none/RS256`；SourceID 与独立 probe 只接受 RS256 | 新 Token 实际 alg/kid；绝不接受 none |
| 客户端认证 | `client_secret_basic/oauth_form`；Discovery 未公布认证方法字段 | 正常单次兑换 |
| UserInfo | `/oidc/profile`，`bearer_get`，正常 HTTPS | 已认证响应及与验签后 sub 一致 |
| callback | `http://knowhub.ruijie.com.cn/api/v1/auth/oidc/callback` | 保留原登记值；不接管生产回调 |
| scope/PKCE | `openid`、PKCE=false | 保持现有契约 |
| 事务/时间 | state 一次消费，nonce 严格匹配；要求 exp/iat，检查可选 nbf，原两分钟偏差 | 新真实事务、超时与重放拒绝 |
| 映射/会话 | `verified_email_policy`、UserInfo `attributes.RJGH`、`enterprise_all`；Access24h、Idle8h、Refresh=false | 普通用户映射、退出、旧会话、异常签名及真实轮换 |

客户端没有应用级 JWKS 缓存；每次验签获取当前 JWKS 一次，不会在未知 kid 或签名失败后重试。因此“旧客户端缓存”缺乏依据。正常轮换应先发布包含不同 kid 的重叠公钥集，再签发新 Token，并在约定有效期内保留旧钥。不能通过遍历历史钥、失败后反复取钥、固定未经批准的钥或延长临时批准替代修复。

## 历史验收为何不能覆盖当前正式模式

- [历史签名交接](../../integration/sourceid/SOURCEID_ID_TOKEN_SID_HANDOFF.md)记录2026-10-15三笔明确 signature 失败；更早一笔通用 ID Token 失败保持 UNKNOWN，不能补写为已确认签名失败。
- [历史 callback 路由实测](../../integration/sourceid/SOURCEID_BROWSER_CALLBACK_PROBE_REPORT.md)验证专用浏览器本地80端口经 SSH 到测试机 loopback18183，并保留原登记 callback；不是接管生产或日常浏览器的许可。
- [RC3真实验收](../../integration/rc3-20261020/RC3_FINAL_CI_FIXES.md)确有普通员工登录、绑定/角色保持、退出200与旧 Access401，但同一报告明确使用 `code_flow_tls_userinfo/continuous_test`。这些成功不证明标准 JWKS 已修复。
- [RC2运行卡](../../integration/rc2-20261020/RC2_PRODUCTION_RUNBOOK.md)要求 SID 正式修复并完成真实无 kid 兼容验收后，才能显式切回 `jwks_signature`。当前生产17层 Compose 中未找到可直接复用的标准/pinned批准，不能照搬测试 continuous 模式。

## 平台改动及剩余关闭条件

[PR310](https://github.com/suoak/WeKnora/pull/310)补充标准选钥约束：JWK alg 必须兼容 Token、key_ops 如存在必须允许 verify；同 kid 多个可用候选与非字符串 kid 安全拒绝，不回显 kid。测试覆盖九类契约及不同 kid 重叠发布、退役旧钥立即生效和无缓存/重试。这项改动不会修复 SID 两种无 kid 单钥交替的服务端现象。

初始提交 `8f7759489` 的 lint check `141382621083` 真实失败（新增测试行宽、未使用参数），即使父 workflow 显示成功也不计通过；失败证据保留后单独修正。Windows Go 测试因现有原生依赖链接问题未执行，不计通过；最终 Linux CI 必须绑定修正后的精确提交。

SID 侧最少需确认两种公开指纹与签发节点的对应、固定 RS256、aud/azp、kid 规则、轮换重叠期和缓存/发布一致性。当前不向外发送消息。隔离单次标准 probe 的配置、专用监听及安全启动包已在私有目录准备，仅做语法及输出过滤器检查。待用户以后能够参与时再协调一次正常认证；用户暂不参与期间不启动真实流程。正常业务登录、退出、旧会话、账号映射、签名异常和真实轮换仍未关闭。

可复核脱敏数据：[初查](sid-jwks-samples.redacted.json)、[同连接复核](sid-jwks-connection-check.redacted.json)、[登录可用性与匿名TLS](sid-availability-profile-tls.redacted.json)。
