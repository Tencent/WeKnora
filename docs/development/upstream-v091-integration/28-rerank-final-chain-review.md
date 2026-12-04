# Rerank 最终协议链与合入后复核

矩阵固定对照 main `2a0372a13e5c39860ed192571ec71af068b95213`。实际读取四个原始补丁、v0.9.1 三个提供方 client 与测试，以及候选 #354 与最终源码的差异。

新增四项复核：#4518 裸数组兼容、#5130 显式结果数组、#5527 NIM 必填及唯一性、`0d370dc9b` DashScope 最终校验。前三项 ADAPT，最后一项 MERGE，均在候选 #354，不计为 main 已有能力。上游 Cohere/NIM 图片扩展未移植；Cohere 坏行完整校验为本地补强。原实现回归 FAIL，候选六个实际协议/调用包 PASS；真实模型、业务 A/B、部署 NOT_RUN。

已合入 #350/#351 后，重新读取 comparator/bestRanks、API 可选字段及设置保存/租户失效链，#4869 更新为 ALREADY_PRESENT、#4300/#4722 为 BETTER_LOCAL；逐文件 blob 及合入凭据更新。脚本最终 45 REVIEWED、1197 PENDING、0 STALE；原 853 项仍剩 808 项，祖先/patch-id 的其余 389 项不算人工验收。

随后 #353 已合入 `d2c1c81d5b9f2b4b3efc30ccb387cf3d5eb5873b`，#349 已合入 `461414accbc2a980088721219192fa319a787d97`，两者全部适用 CI PASS。矩阵仍明确固定在上述较早基线，后续审计须重新检查相关 blob，不能直接忽略 STALE。测试机暂停追加工作；生产仍为 dfcc585b，未部署当前 main。

初版中文报告受 PowerShell 管道 ASCII 编码影响，本次修复为 UTF-8；英文语义台账与源码 blob 未受影响。
