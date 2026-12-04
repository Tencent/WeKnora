# 企业用户档案实现与发布说明

基线 main `2616e6a59`，分支 `feat/sid-enterprise-profiles`。独立开发目录，保留原目录和未提交修改。

## 字段映射

|SID 属性|持久化字段|状态|
|---|---|---|
|XM|real_name / xm_name|用户于 2026-12-04 确认：真实姓名；同时保留原值|
|RJXM|rj_name|用户确认：公司内姓名，可带数字区分同名员工；独立保留|
|SZDW|org_unit_id|原值，未确认是否部门 ID|
|SZDWCODE|org_unit_code|原值，编码体系待确认|
|POSITION|position_code|原始编码，字典待确认|
|POSITIONCLASSIFY|position_classify|原始编码，字典待确认|
|HEADCOUNTTYPE|headcount_type_code|原始编码，字典待确认|
|STAFFTYPE|staff_type_code|原始编码，字典待确认|
|SFLBDM|personnel_category_code|原始编码，字典待确认|

姓名定义以用户提供的业务确认为依据，未声称已取得 SID 官方字典。org_unit_name、org_path 留空，待组织接口确认。工号沿用 external_identities.employee_no，邮箱沿用 users.email。本同步不写入这两张表，不修改成员、权限、资产或 MCP Key。TEL、XB、objectId、auth_time、Token 和完整 Claims 不持久化。仅允许上述九个属性，每值最多 1024 字节，无 JSON 扩展包。

## 同步及补偿

调用点位于既有身份解析、会话创建及会话校验全部成功之后。仓储再次精确核对 provider=sourceid、issuer、subject、user_id，锁定绑定及档案行。user_id 主键、ON CONFLICT 及事务保证并发首次创建唯一，审计与更新原子提交。岗位组织不参与权限判断。

未返回、null、空字符串可识别，均不授权清空。SID 未提供明确删除契约，因此不虚构删除标记，不支持自动删除。XM 与 RJXM 不互相回退或覆盖。审计保存变更字段名、user_id、时间，不复制字段值。

同步超时 2 秒，失败记录另限 1 秒。失败表保存 user_id、时间、累计次数；下次通过身份校验的 OA 登录重新获取可信 UserInfo 并补偿，成功后清除失败记录。数据库完全不可用时无法保证失败行持久化，固定告警兜底。日志不输出原始错误或 Claims；没有离线自动重放，不保存 SID 凭据。

## 用户管理及历史用户

GET `/api/v1/system/admin/users` 沿用 SystemAdmin 路由守卫和 API Key 默认拒绝策略，分页最多 200。查询账号、邮箱、姓名原值、工号、组织原值；展示历史无档案用户。页面嵌入系统设置，未确认字段显示明确标签，不扩展到普通邀请搜索。

历史用户下次 OA 登录自动补齐，无需重新注册。长期未登录用户的批量补齐待接口及授权确认，只能通过已验证主体或既有工号精确定位，不按邮箱或姓名模糊匹配，不改变知识资产归属。

## 组织接口专项

仓库 SID 问题单、集成文档及既有分析未提供可确认的组织接口契约。这不证明 SID 没有接口；未猜测地址，未使用生产 Token 扫描接口。

需 SID 负责人提供：XM/RJXM 的官方定义与区别、空值和删除规则；SZDW/SZDWCODE 的对象及编码体系；按二者查详情的已登记端点；父组织、完整路径、组织树；分页、限流、版本、增量游标；组织撤并及员工调动机制；按主体或工号批量查询员工接口；最小只读 scope、测试租户和脱敏 fixture。取得契约及授权后完成只读验证。

## 部署与回滚

先在隔离测试 PostgreSQL 备份并执行 003058 up，比较原 users、external_identities、成员、角色、MCP Key 的受控摘要与资产数量。部署同一提交的前后端，完成管理员查询及故障补偿验收。用户确认本轮不新增测试 OA 回调，测试采用合成 UserInfo 与现有登录回归；真实 OA 验收在统一部署后复用既有入口，执行两次登录。组织接口未取得时名称和路径留空，不阻塞原值持久化。

代码回滚先恢复上版应用及前端，可保留新增表。需要 schema 回滚时，停止新版本写入、备份新增三表后，用项目迁移工具下行至上一版本。003058 down 只删除新增档案、审计、失败表，不触碰原身份及权限数据。回滚会丢失新增档案和审计，必须备份；不得手动覆盖 schema_migrations。

## 验证边界

所有新增 fixture 均为合成数据。浏览器 fixture 使用实际 Vue 组件与本地 HTTP 返回，不代表真实 OA 或部署验收。PostgreSQL 测试无 DSN 时跳过，不记 PASS；CI 使用独立 PostgreSQL 16。最终结果见测试记录。
