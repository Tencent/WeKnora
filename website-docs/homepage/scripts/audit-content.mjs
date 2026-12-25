import assert from 'node:assert/strict';
import { readFile, stat } from 'node:fs/promises';
import { join } from 'node:path';
import { readScreenshotSizes } from '../../.vitepress/screenshot-sizes.mjs';

const output = join(process.cwd(), 'out');
const html = await readFile(join(output, 'index.html'), 'utf8');
const visible = html.replace(/<script\b[^>]*>[\s\S]*?<\/script>/g, '').replace(/<[^>]+>/g, '');
assert.equal((html.match(/<h1\b/g) || []).length, 1, 'The homepage must have one main heading');
for (const term of ['帮你找到答案', '并将知识付诸实践', 'v0.9.3', 'RAG', 'Agent', 'Wiki', 'ClawHub', 'SkillHub', 'Docker', 'E2B', 'Cube', '长期记忆', '交互终端', '图形桌面', '本机浏览器', 'BrowserSkill', 'MCP Server', '画廊', '多模态 Embedding', '内置 31 家厂商', '分叉或回滚', '原文引用定位', '附件按需读取', '平台用户管理', 'Seafile', 'Confluence', '钉钉', 'GitLab', '腾讯 IMA', 'LiteLLM', 'DeepSeek Harness']) {
  assert.ok(visible.includes(term), `Missing product content: ${term}`);
}
for (const term of ['三套', '方案选择', '历史 Demo', '18K+', '成为行动力', '从零散文档', '到鲜活知识', '模型接入与目录管理']) {
  assert.ok(!visible.includes(term), `Retired content still visible: ${term}`);
}
const films = html.match(/<figure id="demo"[\s\S]*?<\/figure>/)?.[0];
assert.ok(films, 'Keep the product film on the homepage');
assert.equal((films.match(/<video\b/g) || []).length, 1, 'Films must share one player');
const selectedFilm = films.match(/<button[^>]*aria-pressed="true"[^>]*>([\s\S]*?)<\/button>/)?.[1];
assert.ok(selectedFilm?.includes('v0.9.0 发布'), 'Keep the v0.9.0 product film selected');
assert.ok(films.includes('WeKnora 产品全览'), 'Keep the previous product film selectable');
assert.match(films, /poster="\/docs\/videos\/weknora-v0.9.0-poster.png"/, 'Use the approved release cover');
assert.match(films, /https:\/\/github.com\/user-attachments\/assets\/de0e490a-e738-405e-bb3a-64b63edd7278/, 'Link to the v0.9.0 film in the README');
assert.match(films, /<video[^>]+preload="none"/, 'Video should not load before user interaction');
assert.ok(!/<video[^>]+(?:autoplay|\bsrc=)/i.test(films), 'Load the selected film only after playback is requested');
const capabilities = html.match(/<section id="capabilities"[\s\S]*?<\/section>/)?.[0];
assert.ok(capabilities && !capabilities.includes('画廊') && !capabilities.includes('继续了解'), 'Keep gallery and cross-topic links out of the RAG, Agent and Wiki overview');
const gallery = html.match(/<section id="knowledge-gallery"[\s\S]*?<\/section>/)?.[0];
for (const term of ['kb-image-gallery.png', 'kb-image-gallery-detail.png', '知识库与画廊', '02-knowledge-base.html#image-gallery']) {
  assert.ok(gallery?.includes(term), `Missing knowledge gallery showcase: ${term}`);
}
const wiki = html.match(/<section id="wiki"[\s\S]*?<\/section>/)?.[0];
assert.ok(wiki, 'The homepage must include a dedicated Wiki section');
for (const term of ['/docs/_home/product/wiki-browser.png', '/docs/_home/product/wiki-graph-groups.png', '/docs/_home/product/wiki-revision-history.png', 'id="wiki-gallery"', '/docs/03-features/14-wiki.html', '来源引用', '知识图谱', '主题说明', '返回全图', '版本差异']) {
  assert.ok(wiki.includes(term), `Missing Wiki showcase content: ${term}`);
}
// Release highlights and enduring capabilities must survive independently.
const release = html.match(/<section id="release"[\s\S]*?<\/section>/)?.[0];
for (const term of ['模型用量', 'Wiki 恢复', '来源说明', '文档重解析', '智能体如何结束重复调用', '企业微信微盘', '表格查询与 MCP', '升级须知']) {
  assert.ok(release?.includes(term), `Missing release highlight: ${term}`);
}
for (const anchor of ['models', 'wiki', 'sources', 'reparse', 'agent-loops', 'wecom', 'tools', 'upgrade-notes']) {
  assert.ok(release.includes(`href="/docs/07-releases/v0.9.3.html#${anchor}"`), `Missing release link: ${anchor}`);
}
const productSizes = readScreenshotSizes(join(output, 'docs/_home/product'));
for (const shot of ['release-v093-usage', 'release-v093-wiki-recovery', 'release-v093-wiki-sources', 'release-v093-reparse']) {
  assert.ok(release.includes(`src="/docs/_home/product/${shot}.png"`), `Missing release screenshot: ${shot}`);
  assert.deepEqual(productSizes[`/screenshots/${shot}.png`], { width: 1920, height: 1056 },
    `Use a full 1920 × 1056 product capture for the release gallery: ${shot}`);
}
for (const { id, guides, images } of [
  { id: 'chat-experience', guides: ['18-chat-experience.html'], images: ['release-v091-voice', 'release-v091-dictation', 'release-v091-login', 'release-v091-vault-fill', 'release-v091-vault', 'release-v091-search', 'release-v091-source'] },
  { id: 'work-assistant', guides: ['26-weknora-assistant.html', '26-weknora-assistant.html#collaboration'], images: ['assistant-overview', 'assistant-release-guide', 'agent-collaboration'] },
  { id: 'automations', guides: ['27-automations.html', '28-agent-permissions.html'], images: ['automation-conversation', 'automation-setup', 'assistant-permissions'] },
]) {
  const section = html.match(new RegExp(`<section id="${id}"[\\s\\S]*?</section>`))?.[0];
  assert.ok(section && !release.includes(`id="${id}"`), `Missing independent product section: ${id}`);
  assert.ok(capabilities.includes(`href="#${id}"`), `Missing product overview link: #${id}`);
  for (const guide of guides) assert.ok(section.includes(`href="/docs/03-features/${guide}"`), `Missing guide in ${id}: ${guide}`);
  for (const image of images) assert.ok(section.includes(`src="/docs/_home/product/${image}.png"`), `Missing screenshot in ${id}: ${image}`);
}
const browser = html.match(/<section id="agent-workflow"[\s\S]*?<\/section>/)?.[0];
assert.ok(browser?.includes('/docs/_home/product/local-browser-task.png') && browser.includes('BrowserSkill'), 'Keep the local browser showcase outside the release section');
for (const asset of ['browser-connection.png', 'browserskill.png']) {
  assert.ok(browser.includes(asset), `Missing browser showcase asset: ${asset}`);
}
const ecosystem = html.match(/<section id="ecosystem"[\s\S]*?<\/section>/)?.[0];
assert.ok(ecosystem?.includes('通过 MCP Server 共享知识') && ecosystem.includes('/docs/03-features/08-mcp.html'), 'Keep MCP Server in the integrations section');
const ids = new Set([...html.matchAll(/\bid="([^"]+)"/g)].map(match => match[1]));
for (const [, anchor] of html.matchAll(/href="#([^"]+)"/g)) {
  assert.ok(ids.has(anchor), `Missing navigation target: #${anchor}`);
}
const assets = new Set([...html.matchAll(/(?:src|href|poster)="(\/[^"?#]*)/g)].map(match => match[1]));
for (const asset of assets) {
  const path = join(output, decodeURIComponent(asset));
  let file = await stat(path);
  if (file.isDirectory()) file = await stat(join(path, 'index.html'));
  assert.ok(file.isFile() && file.size > 0, `Missing local asset: ${asset}`);
}
const pendingShots = [...html.matchAll(/website-docs\/homepage\/public(\/docs\/_home\/product\/[\w.-]+)/g)].map(match => match[1]);
// Gallery slides without a file render their placeholder only once selected; read the flag from the page data.
for (const [, image] of html.matchAll(/\\?"image\\?":\\?"([\w-]+)\\?"[^{}]*?\\?"available\\?":false/g)) pendingShots.push(`/docs/_home/product/${image}.png`);
if (pendingShots.length) console.warn(`Product screenshots still pending (placeholder shown): ${[...new Set(pendingShots)].join(', ')}`);
assert.match(html, /aria-controls="main-navigation"/);
assert.match(html, /aria-label="播放 v0.9.0 工作助手视频/);
console.log(`Homepage audit passed: product content, release-first video selection, navigation anchors, ${assets.size} local assets, and retired design choices.`);
