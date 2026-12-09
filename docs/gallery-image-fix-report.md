# 图库图片生成修复报告（第六轮：最终自检）

- 更新时间：2026-12-08
- 文档：`dwc_lpddr54_phy_tsmc12ffc18_databook.pdf`（323 页，知识 `40a13d1a...`）
- VLM：tokenrhythm `qwen3.8-27b`（新 key 已恢复）

## 一、本轮修复

### 1. 布局图（p317/p319）无 Figure 标题

**根因**：这些页的图来自内嵌位图，位图与图注距离超过 0.25 页高（p317 约 490pt），未触发“位图 + 图注”合并。

**修复**：`_extract_embedded_images` 中，若同页**只有一个** `Figure N` 图注，则放宽合并距离到 0.8 页高（页内唯一标题必属该图）；多图注页仍用 0.25 页高。

**效果**：
- p317 `998×664`：含 “Figure 10-12 Exception to Figure …” 标题
- p319 `1445×1583`：含 “Figure 10-15 Exception to Figure …” 标题

### 2. 图片底部带下一节标题（如 “1.4.2.4 PHY Configuration”）

**修复**：`_looks_like_prose_line` 增加章节编号标题识别（`^\d+(\.\d+)+\s`），遇到即停止图块扩展。

## 二、最终自检结果（109 张图）

自动检测（顶部标题、底部密集文本、页码、尺寸、宽高比）：

| 问题 | 数量 | 说明 |
|---|---|---|
| 顶部无标题 `no_top_title_text` | **2**（修复前 6） | 仅剩 2 张公式图，原文无 Figure 编号，属正常 |
| 底部密集文本 `dense_text_bottom` | 23 | 抽查为时序图标签、表格单元格、终端截图，**属图内正常文字** |
| 无页码 `no_page_attr` | 6 | 公式/表格图，markdown 注入无页标记，不影响功能 |
| 下载失败 `fetch_failed` | 2 | 个别资源读取失败，刷新后可重试 |
| 条状/过小/过大 | 0 | — |

## 三、修复历史汇总

| 轮次 | 修复内容 |
|---|---|
| 第 1 轮 | 前端图库卡片高度、缩略图不裁切 |
| 第 2 轮 | 空白图过滤、页眉页脚排除、图注纳入 |
| 第 3 轮 | 几何优先图块检测（替代文本行启发式） |
| 第 4 轮 | 表格行完整、图注匹配注入、VCS 限高、图内说明行 |
| 第 5 轮 | 位图 + 图注合并、内容哈希命名（解决 re-parse 旧图复用） |
| 第 6 轮 | 单图注页远距离合并、章节标题截断 |

## 四、关键函数

| 函数 | 作用 |
|---|---|
| `_figure_blocks` | 几何（IMAGE/PATH）优先图块 + 图内说明行并入 |
| `_attach_caption_block` | 图注与图块关联 |
| `_extend_table_rows` / `_is_table_row_line` | 表格行完整截图 |
| `_looks_like_prose_line` | 正文/章节标题识别 |
| `_header_footer_lines` | 页眉页脚排除 |
| `_inject_figure_markdown_before_captions` | 按图注文本匹配注入 |
| `_extract_embedded_images` | 位图 + 图注合并、内容哈希命名 |
| `_is_blank_pil` | 空白图过滤 |

## 五、当前状态

- 109 张图，无空白、无条状截断、无页眉混入；仅 2 张公式图原文无编号。
- 修复已持久化到镜像 `wechatopenai/weknora-docreader:v0.9.1`。
- 前端卡片高度修复仍通过容器内 CSS 补丁生效（源码已改）。
