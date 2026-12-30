// 基于成熟库 markdown-it 的 Markdown -> HTML 渲染。
// 输出带内联样式的 HTML，供小程序 rich-text 渲染（rich-text 不继承页面 class）。
// 支持 GFM 表格、标题、加粗/斜体、列表、引用、代码块、链接等。

const markdownit = require("./vendor/markdown-it.min.js");

const md = markdownit({
  html: false, // 不允许原始 HTML，避免注入
  linkify: true, // 自动识别链接
  breaks: true // 聊天场景：单个换行也渲染为 <br>
});

const ROOT_STYLE =
  "font-size:15px;line-height:1.6;color:#1a1a1a;word-break:break-word;white-space:normal";
const P_STYLE = "margin:0 0 8px;line-height:1.6";
const P_NESTED_STYLE = "margin:0 0 2px;line-height:1.6";
const H_STYLES = {
  1: "font-size:20px;font-weight:700;color:#1a1a1a;margin:12px 0 6px;line-height:1.4",
  2: "font-size:18px;font-weight:700;color:#1a1a1a;margin:10px 0 6px;line-height:1.4",
  3: "font-size:16px;font-weight:700;color:#1a1a1a;margin:8px 0 5px;line-height:1.4",
  4: "font-size:15px;font-weight:700;color:#1a1a1a;margin:8px 0 4px;line-height:1.4",
  5: "font-size:14px;font-weight:700;color:#1a1a1a;margin:8px 0 4px;line-height:1.4",
  6: "font-size:13px;font-weight:700;color:#1a1a1a;margin:8px 0 4px;line-height:1.4"
};
const LIST_STYLE = "margin:4px 0 8px;padding-left:20px";
const LI_STYLE = "margin:2px 0;line-height:1.6";
const LINK_STYLE = "color:#07c05f;text-decoration:underline";
const QUOTE_STYLE =
  "border-left:3px solid #07c05f;background:#f6faf8;padding:6px 12px;margin:6px 0;color:#444";
const INLINE_CODE_STYLE =
  "font-family:Menlo,Consolas,monospace;font-size:13px;background:#f2f4f7;" +
  "color:#c0392b;padding:1px 5px;border-radius:4px";
const BLOCK_CODE_WRAP_STYLE =
  "background:#0f172a;border-radius:10px;padding:12px 14px;margin:6px 0";
const BLOCK_CODE_STYLE =
  "display:block;font-family:Menlo,Consolas,monospace;font-size:13px;" +
  "line-height:1.6;color:#e2e8f0;white-space:pre-wrap;word-break:break-word";
const TABLE_STYLE =
  "border-collapse:collapse;width:100%;margin:6px 0;font-size:14px";
const TH_STYLE =
  "border:1px solid #e7ebf0;background:#f5f7fa;padding:7px 10px;" +
  "text-align:left;font-weight:700;color:#1a1a1a";
const TD_STYLE =
  "border:1px solid #e7ebf0;padding:7px 10px;text-align:left;color:#1a1a1a";

function openTag(token, tag, extraStyle, self) {
  let attrs = self.renderAttrs(token);
  if (extraStyle) {
    const existing = attrs.match(/\sstyle="([^"]*)"/i);
    if (existing) {
      attrs = attrs.replace(
        /\sstyle="[^"]*"/i,
        ` style="${extraStyle};${existing[1]}"`
      );
    } else {
      attrs += ` style="${extraStyle}"`;
    }
  }
  return `<${tag}${attrs}>`;
}

function openRule(tag, style) {
  return (tokens, idx, options, env, self) =>
    openTag(tokens[idx], tag, style, self);
}

// 闭标签规则必须成对注册，否则 markdown-it 13 回退分支不会补出 </tag>。
function closeRule(tag) {
  return () => `</${tag}>`;
}

// 标题按层级给字号
md.renderer.rules.heading_open = (tokens, idx, options, env, self) => {
  const level = Number(tokens[idx].tag.slice(1));
  return openTag(tokens[idx], tokens[idx].tag, H_STYLES[level], self);
};
md.renderer.rules.heading_close = (tokens, idx) =>
  `</${tokens[idx].tag}>`;

md.renderer.rules.paragraph_open = (tokens, idx, options, env, self) => {
  // 列表/引用内的段落不额外占用下边距，避免列表项过松。
  const style = tokens[idx].level > 0 ? P_NESTED_STYLE : P_STYLE;
  return openTag(tokens[idx], "p", style, self);
};
md.renderer.rules.paragraph_close = closeRule("p");

md.renderer.rules.bullet_list_open = openRule("ul", LIST_STYLE);
md.renderer.rules.bullet_list_close = closeRule("ul");
md.renderer.rules.ordered_list_open = openRule("ol", LIST_STYLE);
md.renderer.rules.ordered_list_close = closeRule("ol");
md.renderer.rules.list_item_open = openRule("li", LI_STYLE);
md.renderer.rules.list_item_close = closeRule("li");

md.renderer.rules.link_open = openRule("a", LINK_STYLE);
md.renderer.rules.blockquote_open = openRule("blockquote", QUOTE_STYLE);
md.renderer.rules.blockquote_close = closeRule("blockquote");

// 表格（GFM）
md.renderer.rules.table_open = openRule("table", TABLE_STYLE);
md.renderer.rules.table_close = closeRule("table");
md.renderer.rules.th_open = openRule("th", TH_STYLE);
md.renderer.rules.th_close = closeRule("th");
md.renderer.rules.td_open = openRule("td", TD_STYLE);
md.renderer.rules.td_close = closeRule("td");

// 行内代码
md.renderer.rules.code_inline = (tokens, idx) =>
  `<code style="${INLINE_CODE_STYLE}">${md.utils.escapeHtml(
    tokens[idx].content
  )}</code>`;

// 围栏代码块与缩进代码块
function renderCodeBlock(content) {
  return (
    `<div style="${BLOCK_CODE_WRAP_STYLE}">` +
    `<code style="${BLOCK_CODE_STYLE}">${md.utils.escapeHtml(
      content
    )}</code></div>`
  );
}
md.renderer.rules.fence = (tokens, idx) =>
  renderCodeBlock(tokens[idx].content);
md.renderer.rules.code_block = (tokens, idx) =>
  renderCodeBlock(tokens[idx].content);

function renderMarkdown(input) {
  const html = md.render(String(input == null ? "" : input));
  return `<div style="${ROOT_STYLE}">${html}</div>`;
}

module.exports = {
  renderMarkdown
};
