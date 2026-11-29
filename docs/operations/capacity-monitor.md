# KnowHub 容量采集与发布稳定性

容量监控不依赖业务 APP 发布。专用 systemd timer 每五分钟运行一次 `statvfs`，根盘低于 8 GiB、SATA 低于 20 GiB 时在本机 journal 写 warning，并在 `/var/lib/knowhub-capacity/status.json` 保留状态。6/10 GiB 继续作为发布拒绝线，告警不自动删除业务、镜像、日志或恢复材料。没有新增邮件、聊天或外部通知渠道。

## 可审阅安装包

先审核确切源码、执行安全测试和 `systemd-analyze verify`，再将以下文件安装到指定位置。安装、启用 timer 属于主机变更，必须按正式发布流程由执行负责人统一操作；本说明不是部署回执。

```sh
python3 -m unittest discover -s scripts/ops -p test_capacity_monitor.py -v
systemd-analyze verify scripts/ops/systemd/knowhub-capacity.service scripts/ops/systemd/knowhub-capacity.timer
install -d -m 0755 /opt/knowhub-capacity
install -m 0644 scripts/ops/capacity_monitor.py /opt/knowhub-capacity/
install -m 0644 scripts/ops/systemd/knowhub-capacity.service scripts/ops/systemd/knowhub-capacity.timer /etc/systemd/system/
systemctl daemon-reload
systemctl start knowhub-capacity.service
systemctl enable --now knowhub-capacity.timer
systemctl list-timers knowhub-capacity.timer
journalctl -u knowhub-capacity.service --no-pager -n 10
```

回退只停止、禁用本 timer 并移除对应 unit/本采集器源码；保留已经采集的证据。不停止 Docker 或业务服务。不需要 APP/Frontend 容器重建。

发布脚本在镜像导入前和切换前分别调用以下命令。该命令检查即时可用空间，低于 6/10 GiB、SATA 未单独挂载或采集失败时退出 2。等于下限允许发布，预警仍然有效。预警阈值不替代导入临时峰值预算。

```sh
python3 /opt/knowhub-capacity/capacity_monitor.py gate
```

## 有界数据库增长采样

每日 UTC 首次执行通过既有 `WeKnora-postgres` 容器内 `psql` 发起 `BEGIN READ ONLY`，仅读取 `pg_class`、`pg_namespace`、`pg_am`、`pg_stat_user_tables`、关系大小和数据库大小。事务最长 5 秒，锁等待 500 毫秒，宿主命令最长 12 秒。不读取凭据输出、不执行全表 `COUNT`、不 EXPLAIN ANALYZE、不递归扫描文件系统。

每日保存 DB 总字节、关系大小、估计行数/死元组、统计更新时间以及 vector（hnsw/ivfflat）、BM25 和 Wiki 分组。第二日开始计算与上一成功日快照的增长差。估计行数不是精确 Chunk 数；`pg_relation_size` 的主 fork 不能完整归属自定义访问法附属文件、WAL、TOAST/空闲空间。DB 总大小与分组不可直接相加，不能将 BM25 主 fork 当作完整物理占用。至少积累 14 天实际样本后再评估增长趋势，不以两个近邻点预测剩余天数。

当日 DB 采样失败后当天不自动重试，错误持续出现在状态及 journal；人工应排查依赖并保留原失败证据，不能删除失败快照以伪装成功。次日自动再采样。磁盘观测仍每五分钟进行。

## 已有日志轮转与机外归档

2026-11-29 只读检查确认生产 APP 容器已有 Docker `json-file` 的 `max-size=20m,max-file=5`；本方案复用该规则。Postgres/Frontend 容器尚无对应限额，不能以修改 daemon 配置声称既有容器已生效。为其补齐限额需要单独维护窗口及容器重建验证，不截断其现有日志、不改 journal 保留期。系统已有 `logrotate.timer`，不重复建立另一个全局 logrotate 调度器。

本采集器只对自身产物按 UTC 日分段：`samples-YYYY-MM-DD.jsonl` 和每日不可变 `catalog-YYYY-MM-DD.json`；不无限追加单一日志。`status.json` 原子替换。没有对业务数据设置保留期，也不丢弃未机外归档的采集证据。

```sh
python3 /opt/knowhub-capacity/capacity_monitor.py manifest
```

manifest 仅列出已封口的历史样本段和已完成的每日 catalog，附字节数和 SHA-256。运维使用现有已固定主机公钥的 SSH/SFTP 连接，从机外执行 `capacity_archive.pull(sftp, remote_state, manifest, destination)`。如归档目录仅 root 可读，必须通过现有受控 sudo 读取通道提供文件，不能放宽目录或引入新的远程 root 凭据。传输后本地 fsync、重新计算 SHA-256、原子落盘，再生成 `receipt-<hash>.json`；已有副本也必须重验。源文件不因归档成功而删除。由执行负责人为现有机外任务调度器接入每日 pull，并记录实际任务名称、首次执行时间和回执；仓库函数本身不代表已完成调度接入。

POSIX 平台在归档文件和回执原子重命名后额外 fsync 目录。Windows 的 Python 标准库不支持目录 fsync，回执明确记录 `directory_fsync_supported=false`；文件 fsync 和哈希复核不表示目录项已具断电持久性，不能据此授权删除源文件。

重复发布制品只能由发布/归档过程提供明确文件清单和已有哈希，不通过递归扫描发现。`duplicate_plan` 要求同时提供 current、validated_rollback、active_recovery 三类保护路径及机外已验证回执，只输出有同哈希保留副本的精确候选。保护目录内全部子项保留；无机外回执者保留。执行删除前必须重新验证源 SHA-256、当前所有引用和保留清单。此工具不执行 unlink，不做 `docker prune`，不能把候选列表称为已释放容量。

## 发布稳定性测试门槛

当前 `cmd/server/main.go` 仍直接调用 `BuildContainer`。容器注册了 Asynq/来源调度/其他后台任务；`http.Server.Shutdown` 与清理共享总预算，默认 HTTP 排空约 25 秒、资源清理 5 秒。已有优雅退出不等于长 SSE 已支持任意时长迁移。复制当前 APP 会复制消费者/调度，禁止用两份 APP 直接实现蓝绿。

独立架构试验必须在隔离测试 DB、Redis、队列前缀、合成来源和代理入口进行，先实现并验证角色边界：

| 角色 | 启动职责 | 必须禁止 | 就绪条件 |
|---|---|---|---|
| API | HTTP/MCP、鉴权、查询、提交任务 | Asynq 消费、定时调度、启动恢复写入 | 依赖可用、接入流量开关可控 |
| Worker | 指定队列消费、必要后台恢复 | HTTP 公网入口、周期调度 | 消费心跳、唯一实例身份/有效租约 |
| Scheduler | 周期任务创建 | HTTP 公网入口、重复调度 | 跨进程单例租约、续租与丢失租约闭锁 |

逐项验收时保留原始时间线，而不是仅检查 HTTP 200：

1. 单独启动 API，确认队列 pending 数不因它消费，任何定时任务生成计数为零；启动 Worker 后唯一 synthetic job 仅执行一次。
2. 同时启动两个 Scheduler，跨进程租约只允许一个创建同一 schedule slot；kill/restart leader 后没有双发，暂停/撤权仍有效。
3. 代理配置检验通过后热切换新 API，新请求只到新实例；既有 SSE 继续落在旧实例，事件 ID 连续、无缺失/重复，收到显式终态后正常关闭。
4. 同时覆盖短 SSE（小于 HTTP 排空预算）、长 SSE（超过预算）、客户端取消、重连及 `Last-Event-ID`、二次 SIGTERM 强制关闭。进程内 MEMORY 续流必须证明固定路由/共享持久事件，否则记为不支持跨实例续流。
5. 切换期间每 250 毫秒从实际代理入口采样鉴权 API，并持续真实 MCP/SSE；保留每次时间、状态、延迟、目标实例和失败原文类别。零失败才可报告本试验未观测到中断，离散样本不代表精确零停机证明。
6. 新实例就绪失败时不切代理；切换后失败时验证自动回退指向保留旧实例，旧连接和后台任务租约不被误杀。每个旧实例仅在连接归零或明确超时策略到期后退出。

角色分离、共享 SSE 恢复及代理切换需要独立 PR 和测试机实证。容量包没有实现这些业务架构改动，不能以容量 timer 上线替代发布零中断验收。
