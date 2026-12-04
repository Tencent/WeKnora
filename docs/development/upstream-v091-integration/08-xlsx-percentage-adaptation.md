# Excel 百分比局部适配

源基线 `22d237ef44f0d1b8df48dc8fbfa20d344158b4e1`；独立分支 `fix/upstream-v091-xlsx-percent`。
上游 #4423 `a9290dcb60e98eeb6b7b52dc252ee956338e0cd0` → #4997 `f79aa612658b19d85d4db8badbe064e7a69cc711`，并对照 v0.9.1 最终格式匹配器与测试。
决策 **ADAPT**：复用保守格式识别和十进制舍入，保留 KnowHub auto/row-aware/legacy、语义行拆分、定位、修复与大文件只读快路。

## 实际行为

- 默认保持原始数值；`DOCREADER_XLSX_PERCENT_AS_TEXT=true` 可改变 DocReader 默认。
- 知识库或单次上传的 builtin parser rule 可设 `xlsx_percent_as_text: true/false`；未指定继承部署默认，显式 false 优先于环境 true。该字段通过现有 Go 规则 → gRPC overrides → ExcelParser 链路，不另建协议或迁移。
- 例如存储 `0.125`、Excel 格式 `0%`：关闭时为 `0.125`，开启时为 `13%`。负数、分组、括号负数与多小数位使用截至 v0.9.1 的 ROUND_HALF_UP；不是 Python 的 ties-to-even。
- 先按主单元格格式转换，再填充合并范围，避免同一合并记录同时出现百分比与原始小数。
- 受支持版本 openpyxl 3.1.5/pandas 2.3.3 使用只读标量解析的样式表；不为百分比逐个分配 Cell 包装器，也不加载完整可写 workbook。未知 reader 布局保留已有完整解析回退，并在该路径得到相同显示结果。
- 不根据相邻单元格猜测未格式化小数的单位；上游可选 row-hint 推断本次 **REJECT**，原因是企业技术指标、比率和普通小数可能在同一行。复杂条件、转义/字面百分号、缩放或不支持的装饰格式保留原值，不伪称完整 Excel 渲染器。
- 不切换 AnyDoc 引擎，不自动重解析历史文档，不修改原始文件、Office 加密/IRM 检查或生产配置。

## 验证与边界

本地 Python 回归 **235 项：231 PASS / 4 SKIPPED**，原始命令、源码哈希、输出见 `evidence/parsers-xlsx-percent.json`。
覆盖百分比舍入、合并、只读/回退等价、环境/上传覆盖、未知格式拒绝、未格式化小数不误改、编号前导零、NA/NULL、日期和 row-aware 保留式分块；包含现有只读优化、样式修复、Office 加密和定位回归。
新增 Go 测试验证 true/false/nil 规则透传、非 Excel/非 builtin 引擎不受影响；CI 尚待执行，本机全服务存在既有 Windows/DuckDB 链接限制。
网页真实导入、真实 300 题评测、APP/Worker/前端/DocReader 配套部署与生产验收均 **NOT_RUN**。

历史修复先按 `02-current-main-gap-analysis.md` 的百分比清单抽样比对原单元格格式与已存 chunk；只有证实受影响的文档进入定向任务，保留旧版本和来源证明，不全库重建。
