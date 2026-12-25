/**
 * 安全工具类 - 防止 XSS 攻击
 */

import DOMPurify from 'dompurify';
import { applyProtectedFile, responseFileName, RESOURCE_PREVIEW_EVENT, type LoadedProtectedFile } from './protectedResource.ts';
import type { Config, NodeHook } from 'dompurify';
import {
  domPurifySecurityHooks,
  domPurifySecurityOptions,
  markdownDomPurifyConfig,
  markdownDomPurifySecurityHooks,
} from './markdownDomPurify.ts';
import {
  buildProtectedFileRequest,
  isProtectedFileProxyPath,
  isProviderFileURL,
  PROVIDER_SCHEME_PATTERN,
  resolveProtectedFileAccess,
  type ProtectedFileAccessContext,
} from './protectedFileAccess.ts';

const PROVIDER_IMAGE_PLACEHOLDER = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==';
const PROVIDER_IMG_SRC_RE = new RegExp(
  `<img\\b([^>]*?)\\ssrc=(["'])(${PROVIDER_SCHEME_PATTERN}):(?:\\/\\/|&#x2f;&#x2f;|&#47;&#47;)([^"']+)\\2([^>]*)>`,
  'gi',
);
const STORAGE_BACKEND_IMG_SRC_RE = new RegExp(
  `<img\\b([^>]*?)\\ssrc=(["'])storage:\\/\\/([0-9A-Za-z_-]+)\\/(${PROVIDER_SCHEME_PATTERN}):(?:\\/\\/|&#x2f;&#x2f;|&#47;&#47;)([^"']+)\\2([^>]*)>`,
  'gi',
);

type SecurityHooks = {
  beforeSanitizeElements: NodeHook;
  afterSanitizeElements: NodeHook;
};

const DOCUMENT_PREVIEW_IMAGE_ATTRS = ['loading', 'decoding', 'fetchpriority'] as const;

function sanitizeWithSecurityHooks(
  html: string,
  config: Config,
  hooks: SecurityHooks,
): string {
  DOMPurify.addHook('beforeSanitizeElements', hooks.beforeSanitizeElements);
  DOMPurify.addHook('afterSanitizeElements', hooks.afterSanitizeElements);
  try {
    return DOMPurify.sanitize(html, config);
  } finally {
    DOMPurify.removeHook('afterSanitizeElements', hooks.afterSanitizeElements);
    DOMPurify.removeHook('beforeSanitizeElements', hooks.beforeSanitizeElements);
  }
}

// 配置 DOMPurify 的安全策略
const DOMPurifyConfig = {
  // 允许的标签
  ALLOWED_TAGS: [
    'p', 'br', 'strong', 'em', 'u', 's', 'del', 'ins',
    'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
    'ul', 'ol', 'li', 'blockquote', 'pre', 'code',
    'a', 'img', 'table', 'thead', 'tbody', 'tr', 'th', 'td',
    'div', 'span', 'figure', 'figcaption', 'details', 'summary', 'think', 'button',
    // Mermaid SVG 支持的标签
    'svg', 'g', 'path', 'rect', 'circle', 'ellipse', 'line', 'polygon',
    'polyline', 'text', 'tspan', 'defs', 'marker', 'filter', 'use',
    'clippath', 'lineargradient', 'radialgradient', 'stop', 'pattern',
    'image', 'foreignobject', 'desc', 'title', 'switch', 'symbol', 'mask',
    // KaTeX MathML 支持的标签
    'math', 'annotation', 'semantics', 'mo', 'mi', 'mn', 'msup', 'mrow', 'mfrac', 'msqrt', 'mroot', 'mstyle'
  ],
  // 允许的属性
  ALLOWED_ATTR: [
    'href', 'title', 'alt', 'src', 'class', 'id', 'style', 'data-protected-src', 'data-img-loading',
    'data-artifact-index', 'data-protected-resource', 'download',
    'target', 'rel', 'width', 'height', 'open',
    'type', 'aria-label', 'disabled', 'role', 'tabindex',
    // Mermaid SVG 支持的属性
    'd', 'fill', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin',
    'stroke-dasharray', 'stroke-dashoffset', 'stroke-miterlimit', 'stroke-opacity',
    'fill-opacity', 'opacity', 'transform', 'viewbox', 'preserveaspectratio',
    'x', 'y', 'x1', 'y1', 'x2', 'y2', 'cx', 'cy', 'rx', 'ry', 'r',
    'dx', 'dy', 'text-anchor', 'dominant-baseline', 'font-family', 'font-size',
    'font-weight', 'font-style', 'letter-spacing', 'word-spacing',
    'marker-start', 'marker-mid', 'marker-end', 'markerunits', 'markerwidth',
    'markerheight', 'refx', 'refy', 'orient', 'points', 'offset',
    'gradientunits', 'gradienttransform', 'spreadmethod', 'stop-color', 'stop-opacity',
    'patternunits', 'patterntransform', 'clippathunits', 'maskunits',
    'filterunits', 'primitiveunits', 'xmlns', 'xmlns:xlink', 'xlink:href',
    'version', 'baseprofile', 'enable-background', 'overflow', 'visibility',
    'display', 'pointer-events', 'cursor', 'data-emit', 'direction',
    // KaTeX MathML 支持的属性
    'mathvariant', 'encoding', 'aria-hidden'
  ],
  USE_PROFILES: { html: true, svg: true, mathMl: true },
  // USE_PROFILES 会整体替换 ALLOWED_ATTR，而 html profile 默认不含 target，
  // 导致 afterSanitizeElements hook 加上的 target="_blank" 在随后的
  // _sanitizeAttributes 中被剥离。用 ADD_ATTR 在 profile 之上追加该属性。
  ADD_ATTR: ['target'],
  ...domPurifySecurityOptions,
};

/**
 * 安全地清理 HTML 内容
 * @param html 需要清理的 HTML 字符串
 * @returns 清理后的安全 HTML 字符串
 */
export function sanitizeHTML(html: string): string {
  if (!html || typeof html !== 'string') {
    return '';
  }
  
  try {
    const preparedHTML = protectProviderImageSrcInHTML(html);
    return sanitizeWithSecurityHooks(
      preparedHTML,
      DOMPurifyConfig as unknown as Config,
      domPurifySecurityHooks,
    );
  } catch (error) {
    console.error('HTML sanitization failed:', error);
    // 如果清理失败，返回转义的纯文本
    return escapeHTML(html);
  }
}

export function applyDocumentPreviewImageAttributes(currentNode: Node): void {
  if (!('tagName' in currentNode) || !('setAttribute' in currentNode)) return;
  const element = currentNode as Element;
  if (element.tagName !== 'IMG') return;
  element.setAttribute('loading', 'lazy');
  element.setAttribute('decoding', 'async');
  element.setAttribute('fetchpriority', 'low');
}

export const documentPreviewDomPurifyConfig = {
  ...DOMPurifyConfig,
  // 在基础 ADD_ATTR 上追加，而不是覆盖，否则链接的 target="_blank" 又会被剥掉。
  ADD_ATTR: [...DOMPurifyConfig.ADD_ATTR, ...DOCUMENT_PREVIEW_IMAGE_ATTRS],
};

const documentPreviewSecurityHooks: SecurityHooks = {
  beforeSanitizeElements: domPurifySecurityHooks.beforeSanitizeElements,
  afterSanitizeElements: (currentNode) => {
    domPurifySecurityHooks.afterSanitizeElements(currentNode);
    applyDocumentPreviewImageAttributes(currentNode);
  },
};

/** Sanitize DocumentPreview Markdown and enforce a single image loading policy. */
export function sanitizeDocumentPreviewHTML(html: string): string {
  if (!html || typeof html !== 'string') {
    return '';
  }

  try {
    const preparedHTML = protectProviderImageSrcInHTML(html);
    return sanitizeWithSecurityHooks(
      preparedHTML,
      documentPreviewDomPurifyConfig as unknown as Config,
      documentPreviewSecurityHooks,
    );
  } catch (error) {
    console.error('Document preview HTML sanitization failed:', error);
    return escapeHTML(html);
  }
}

/** Sanitize assistant markdown HTML (code/mermaid toolbars, KaTeX, SVG). */
export function sanitizeMarkdownHTML(html: string): string {
  if (!html || typeof html !== 'string') {
    return '';
  }

  try {
    const preparedHTML = protectProviderImageSrcInHTML(html);
    return sanitizeWithSecurityHooks(
      preparedHTML,
      markdownDomPurifyConfig as unknown as Config,
      markdownDomPurifySecurityHooks,
    );
  } catch (error) {
    console.error('Markdown HTML sanitization failed:', error);
    return escapeHTML(html);
  }
}

function isRasterProtectedImage(file: LoadedProtectedFile): boolean {
  return file.blob.type.startsWith('image/') && !file.blob.type.includes('svg');
}

function imageAltFromTag(before: string, after: string): string {
  const match = `${before} ${after}`.match(/\salt=(["'])(.*?)\1/i);
  return match?.[2] ?? '';
}

function escapeAttr(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#x27;')
    .replace(/</g, '&lt;');
}

function buildProtectedFileCardTag(file: LoadedProtectedFile, source: string, alt: string): string {
  const name = file.fileName || alt || 'download';
  const label = alt || name;
  return `<a href="${escapeAttr(file.blobURL)}" download="${escapeAttr(name)}" class="protected-resource-card" data-protected-resource="${escapeAttr(source)}" title="${escapeAttr(name)}">${escapeHTML(label)}</a>`;
}

function buildProtectedImageTag(
  before: string,
  quote: string,
  protectedSrc: string,
  after: string,
): string {
  // Reuse the already-hydrated file if we have one, so repeated re-renders
  // (typewriter streaming) keep the same stable image or download card
  // instead of flashing back to the placeholder every frame.
  const cached = protectedFileBySource.get(protectedSrc);
  if (cached) {
    if (isRasterProtectedImage(cached)) {
      return `<img${before} src=${quote}${cached.blobURL}${quote} data-protected-src=${quote}${protectedSrc}${quote}${after}>`;
    }
    return buildProtectedFileCardTag(cached, protectedSrc, imageAltFromTag(before, after));
  }
  // Not hydrated yet: render the 1x1 placeholder but tag it so CSS can give
  // it a stable skeleton box. Otherwise width:auto/height:auto collapse the
  // 1x1 gif to a ~1px line that violently jumps to full size once loaded.
  return `<img${before} src=${quote}${PROVIDER_IMAGE_PLACEHOLDER}${quote} data-protected-src=${quote}${protectedSrc}${quote} data-img-loading=${quote}1${quote}${after}>`;
}

export function protectProviderImageSrcInHTML(html: string): string {
  if (!html) return html;
  const withProviderImages = html.replace(
    PROVIDER_IMG_SRC_RE,
    (_m, before, quote, provider, restPathRaw, after) => {
      const restPath = decodeProviderURL(restPathRaw);
      return buildProtectedImageTag(before, quote, `${provider}://${restPath}`, after);
    },
  );
  return withProviderImages.replace(
    STORAGE_BACKEND_IMG_SRC_RE,
    (_m, before, quote, backendID, provider, restPathRaw, after) => {
      const restPath = decodeProviderURL(restPathRaw);
      return buildProtectedImageTag(
        before,
        quote,
        `storage://${backendID}/${provider}://${restPath}`,
        after,
      );
    },
  );
}

function decodeProviderURL(raw: string): string {
  return raw
    .trim()
    .replace(/&#x2f;/gi, '/')
    .replace(/&#47;/g, '/')
    .replace(/&amp;/g, '&')
    .replace(/&quot;/g, '"');
}

function providerSourceFromImageSrc(src: string): string | null {
  const decodedSrc = decodeProviderURL(src);
  if (isProviderFileURL(decodedSrc)) {
    return decodedSrc;
  }

  try {
    const baseURL = typeof window !== 'undefined' ? window.location.origin : 'http://localhost';
    const url = new URL(decodedSrc, baseURL);
    if (!isProtectedFileProxyPath(url.pathname)) {
      return null;
    }

    const filePath = (url.searchParams.get('file_path') || '').trim();
    return isProviderFileURL(filePath) ? filePath : null;
  } catch {
    return null;
  }
}

function normalizeProtectedImageElement(img: HTMLImageElement): string | null {
  const protectedSrc = providerSourceFromImageSrc(
    img.getAttribute('data-protected-src') || '',
  );
  const src = img.getAttribute('src') || '';
  const sourceURL = protectedSrc || providerSourceFromImageSrc(src);
  if (!sourceURL) {
    return null;
  }

  img.setAttribute('data-protected-src', sourceURL);
  if (!src.trim().startsWith('blob:')) {
    img.setAttribute('src', PROVIDER_IMAGE_PLACEHOLDER);
  }
  return sourceURL;
}

/**
 * 转义 HTML 特殊字符
 * @param text 需要转义的文本
 * @returns 转义后的文本
 */
export function escapeHTML(text: string): string {
  if (!text || typeof text !== 'string') {
    return '';
  }
  
  const map: { [key: string]: string } = {
    '&': '&amp;',
    '<': '&lt;',
    '>': '&gt;',
    '"': '&quot;',
    "'": '&#x27;',
    '/': '&#x2F;',
    '`': '&#x60;',
    '=': '&#x3D;'
  };
  
  return text.replace(/[&<>"'`=\/]/g, (s) => map[s]);
}

/**
 * 验证 URL 是否安全
 * @param url 需要验证的 URL
 * @returns 是否为安全 URL
 */
export function isValidURL(url: string): boolean {
  if (!url || typeof url !== 'string') {
    return false;
  }
  const trimmed = url.trim();
  if (!trimmed) {
    return false;
  }

  // 允许以 / 开头的站内相对路径（如本地存储 /files/images/xxx.jpg）
  if (trimmed.startsWith('/') && !trimmed.startsWith('//')) {
    return true;
  }

  // 允许 provider:// 形式，由前端后续鉴权拉取并替换为 blob URL
  if (isProviderFileURL(trimmed)) {
    return true;
  }
  
  try {
    const urlObj = new URL(trimmed);
    return ['http:', 'https:'].includes(urlObj.protocol);
  } catch {
    return false;
  }
}

// 围栏代码块/行内代码里的 <script>、<iframe> 等只是示例文本：marked 会把代码
// 内容转义成纯文本输出，最终 HTML 再由 DOMPurify 兜底，所以代码段不是攻击面；
// 对代码段做剥离会静默损坏回答与文档中的代码示例。
//
// 切分按 CommonMark 的标记长度语义：结尾标记必须与开头同样长（围栏允许更长），
// 所以四个反引号围栏里嵌套的三反引号、双反引号行内代码都能整段识别为代码，
// 不会被提前截断。流式期间未闭合的围栏一直延伸到文末。
//
// 识别范围取 marked 代码范围的子集：宁可把代码当正文多剥一次（不弱化安全边界），
// 也不把正文当代码放过。
type MarkdownCodeSegment = { code: boolean; text: string };

// HTML 块里的反引号没有代码语义：marked 把整块原样透传，块内的 <script> 会直接
// 进入 HTML。若把块里的围栏当代码段跳过，这里的裸标签就会漏过剥离（比改动前更弱），
// 所以识别围栏前先排除 HTML 块。
type HtmlBlockOpen =
  | { kind: 'raw'; closing: string }
  | { kind: 'comment' }
  | { kind: 'blank' };

const HTML_RAW_TAG_RE = /^ {0,3}<(script|pre|style|textarea)(?=[\s>]|$)/i;
const HTML_COMMENT_OPEN_RE = /^ {0,3}<!--/;
// CommonMark 的块级标签表；这些标签在行首开启 HTML 块（直到下一个空行）。
const HTML_BLOCK_TAG_RE = new RegExp(
  '^ {0,3}</?(?:address|article|aside|base|basefont|blockquote|body|caption|center|col'
  + '|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form'
  + '|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem'
  + '|meta|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody'
  + '|td|tfoot|th|thead|title|tr|track|ul)(?=[\\s/>]|$)',
  'i',
);
// 单个完整标签独占一行（CommonMark 类型 7）：行内标签这样写同样开启 HTML 块。
const HTML_LONE_TAG_RE = /^ {0,3}(?:<[A-Za-z][\w:-]*(?:\s[^<>]*)?\/?>|<\/[A-Za-z][\w:-]*\s*>)\s*$/;
const HTML_DECLARATION_RE = /^ {0,3}<![A-Za-z]|^ {0,3}<\?/;

function countMarkerRun(text: string, index: number, marker: string): number {
  let end = index;
  while (text[end] === marker) {
    end++;
  }
  return end - index;
}

function lineEndFrom(text: string, index: number): number {
  const newline = text.indexOf('\n', index);
  return newline === -1 ? text.length : newline;
}

function matchHtmlBlockStart(text: string, lineStart: number): HtmlBlockOpen | null {
  const line = text.slice(lineStart, lineEndFrom(text, lineStart));
  const rawTag = HTML_RAW_TAG_RE.exec(line);
  if (rawTag) {
    return { kind: 'raw', closing: `</${rawTag[1].toLowerCase()}>` };
  }
  if (HTML_COMMENT_OPEN_RE.test(line)) {
    return { kind: 'comment' };
  }
  if (
    HTML_BLOCK_TAG_RE.test(line)
    || HTML_LONE_TAG_RE.test(line)
    || HTML_DECLARATION_RE.test(line)
  ) {
    return { kind: 'blank' };
  }
  return null;
}

// 返回 HTML 块之后的行首位置。未闭合时延续到文末，与 marked 的块边界一致。
function skipHtmlBlock(text: string, lineStart: number, open: HtmlBlockOpen): number {
  if (open.kind === 'raw' || open.kind === 'comment') {
    const closing = open.kind === 'raw' ? open.closing : '-->';
    const haystack = open.kind === 'raw' ? text.toLowerCase() : text;
    const closeIndex = haystack.indexOf(closing, lineStart);
    if (closeIndex === -1) {
      return text.length;
    }
    const newline = text.indexOf('\n', closeIndex + closing.length);
    return newline === -1 ? text.length : newline + 1;
  }

  let cursor = lineStart;
  while (cursor <= text.length) {
    const newline = text.indexOf('\n', cursor);
    if (newline === -1) {
      return text.length;
    }
    const nextLineStart = newline + 1;
    if (text.slice(nextLineStart, lineEndFrom(text, nextLineStart)).trim() === '') {
      return nextLineStart;
    }
    cursor = nextLineStart;
  }
  return text.length;
}

// 列表项 / 引用块里的围栏要跟着容器缩进走：`> ```html` 和列表项内 4 空格缩进的
// 围栏在 marked 里都是代码块。这里记录每行的容器前缀，供围栏识别使用。
type LineContainer = {
  quoteDepth: number;
  quoteEnd: number;
  indentEnd: number;
  indent: number;
};

function parseLineContainer(text: string, lineStart: number): LineContainer {
  let index = lineStart;
  let quoteDepth = 0;
  // 引用标记：前导最多 3 空格 + '>'，可连续嵌套。
  for (;;) {
    let probe = index;
    let spaces = 0;
    while (spaces < 3 && text[probe] === ' ') {
      probe++;
      spaces++;
    }
    if (text[probe] !== '>') {
      break;
    }
    quoteDepth++;
    index = probe + 1;
    if (text[index] === ' ') {
      index++;
    }
  }
  const quoteEnd = index;
  let indent = 0;
  let cursor = index;
  while (cursor < text.length && text[cursor] !== '\n') {
    if (text[cursor] === ' ') {
      indent++;
    } else if (text[cursor] === '\t') {
      indent += 4 - (indent % 4);
    } else {
      break;
    }
    cursor++;
  }
  return { quoteDepth, quoteEnd, indentEnd: cursor, indent };
}

type Fence = {
  marker: string;
  length: number;
  bodyStart: number;
  container: LineContainer;
  // 围栏所在列表项的内容列（相对引用前缀的缩进）；不在列表项里时为 0。
  listContentIndent: number;
};

function matchOpeningFence(text: string, lineStart: number): Fence | null {
  const container = parseLineContainer(text, lineStart);
  const index = container.indentEnd;
  const marker = text[index];
  if (marker !== '`' && marker !== '~') {
    return null;
  }
  const length = countMarkerRun(text, index, marker);
  if (length < 3) {
    return null;
  }
  const bodyStart = lineEndFrom(text, index);
  // CommonMark：反引号围栏的信息串里不能再出现反引号，否则不是围栏。
  if (marker === '`' && text.slice(index + length, bodyStart).includes('`')) {
    return null;
  }
  return {
    marker,
    length,
    bodyStart,
    container,
    listContentIndent: findListContentIndent(text, lineStart, container),
  };
}

function isBlankLine(text: string, lineStart: number, contentStart: number): boolean {
  return text.slice(contentStart, lineEndFrom(text, lineStart)).replace(/\r$/, '').trim() === '';
}

// 列表项的正文列：项目符号（- + * 或 1.）长度 + 其后的空白列数；空白超过 4 列时按 1 列
// 处理（CommonMark 的"内容从标记后第一个非空列开始"规则），不是列表项则返回 null。
const HR_LINE_RE = /^([-*_])([ \t]*\1){2,}[ \t]*$/;

function matchListContentIndent(text: string, lineStart: number, container: LineContainer): number | null {
  const lineEnd = lineEndFrom(text, lineStart);
  const index = container.indentEnd;
  if (index >= lineEnd) {
    return null;
  }
  // 列表标记最多缩进 3 列；更多缩进是缩进代码。
  if (container.indent > 3) {
    return null;
  }
  let cursor = index;
  const first = text[cursor];
  if (first === '-' || first === '+' || first === '*') {
    cursor++;
  } else if (first >= '0' && first <= '9') {
    let digits = 0;
    while (cursor + digits < lineEnd && digits < 9 && text[cursor + digits] >= '0' && text[cursor + digits] <= '9') {
      digits++;
    }
    const afterDigits = text[cursor + digits];
    if (afterDigits !== '.' && afterDigits !== ')') {
      return null;
    }
    cursor += digits + 1;
  } else {
    return null;
  }
  // 标记后必须是行尾或空白；`-a` 不是列表项。
  if (cursor < lineEnd && text[cursor] !== ' ' && text[cursor] !== '\t') {
    return null;
  }
  if (HR_LINE_RE.test(text.slice(index, lineEnd).replace(/\r$/, ''))) {
    return null;
  }
  // 展开 tab，算标记后的空白列数（tab 对齐到 4 列）。
  // 列号从引用前缀之后起算：`container.indent` 同样不含 `> ` 前缀，两者必须同一基准。
  let column = container.indent + (cursor - index);
  let spaces = 0;
  let probe = cursor;
  while (probe < lineEnd && (text[probe] === ' ' || text[probe] === '\t')) {
    spaces += text[probe] === '\t' ? 4 - ((column + spaces) % 4) : 1;
    probe++;
  }
  if (spaces > 4) {
    spaces = 1;
  }
  return column + spaces;
}

const LIST_LOOKBACK_MAX_LINES = 2000;

// 行首（去缩进后）是否是会让列表项结束的块起始标记：围栏、标题、分隔线。
function startsTerminatingBlock(text: string, lineStart: number, line: LineContainer): boolean {
  const rest = text.slice(line.indentEnd, lineEndFrom(text, lineStart)).replace(/\r$/, '');
  return /^(?:```|~~~|#{1,6}(?:\s|$)|(?:[*_-][ \t]*){3,}$)/.test(rest);
}

// 行首（去缩进后）是否是任意一种会开启新块的标记。缩进比列表项正文更浅的这类行
// 会直接结束当前列表项，哪怕上一行不是空行（marked 的列表规则如此）。
function startsAnyBlock(text: string, lineStart: number, line: LineContainer): boolean {
  const rest = text.slice(line.indentEnd, lineEndFrom(text, lineStart)).replace(/\r$/, '');
  return startsTerminatingBlock(text, lineStart, line)
    || /^(?:>|<[A-Za-z]|<!--)/.test(rest)
    || /^(?:[-+*]|\d{1,9}[.)])(?:[ \t]|$)/.test(rest);
}

// 判断 contentIndent 处的列表项是否还包含着 fenceStart 那一行：沿用 marked 的列表
// 规则——缩进不足正文列的行，在前一行是空行、前一行缩进 >=4、或前一行是围栏/标题/
// 分隔线时结束列表项；行首是新块起点的行会直接结束列表项；否则算懒惰续行，列表项
// 仍在继续。
function listItemContains(
  text: string,
  markerStart: number,
  contentIndent: number,
  fenceStart: number,
  quoteDepth: number,
): boolean {
  let prevBlank = false;
  let prevIndent = contentIndent;
  let prevBlockStart = false;
  let cursor = lineEndFrom(text, markerStart) + 1;
  while (cursor < fenceStart) {
    const line = parseLineContainer(text, cursor);
    if (line.quoteDepth !== quoteDepth) {
      return false;
    }
    if (isBlankLine(text, cursor, line.indentEnd)) {
      prevBlank = true;
      cursor = lineEndFrom(text, cursor) + 1;
      continue;
    }
    if (line.indent < contentIndent) {
      if (prevBlank || prevIndent >= 4 || prevBlockStart || startsAnyBlock(text, cursor, line)) {
        return false;
      }
      prevIndent = line.indent;
      prevBlockStart = false;
    } else {
      prevIndent = line.indent;
      prevBlockStart = startsTerminatingBlock(text, cursor, line);
    }
    prevBlank = false;
    cursor = lineEndFrom(text, cursor) + 1;
  }
  return true;
}

// 从围栏行往前找包含它的列表项，返回该项的正文列（缩进）。找不到则返回 0（顶层）。
function findListContentIndent(text: string, lineStart: number, container: LineContainer): number {
  // 列表项正文列最小是 2（`- `）；围栏缩进不足 2 时不可能在列表项里。
  if (container.indent < 2) {
    return 0;
  }
  let cursor = lineStart;
  let linesBack = 0;
  let sawBlank = false;
  while (cursor > 0 && linesBack < LIST_LOOKBACK_MAX_LINES) {
    const previousStart = text.lastIndexOf('\n', cursor - 2) + 1;
    const previous = parseLineContainer(text, previousStart);
    // 引用层数不同说明不在同一个引用容器里。
    if (previous.quoteDepth !== container.quoteDepth) {
      break;
    }
    const blank = isBlankLine(text, previousStart, previous.indentEnd);
    if (blank) {
      sawBlank = true;
      cursor = previousStart;
      linesBack++;
      continue;
    }
    const contentIndent = matchListContentIndent(text, previousStart, previous);
    if (contentIndent !== null && contentIndent <= container.indent) {
      if (listItemContains(text, previousStart, contentIndent, lineStart, container.quoteDepth)) {
        return contentIndent;
      }
    } else if (sawBlank && previous.indent < 2) {
      // 空行之后出现顶格/一格的普通行：它结束了更浅的列表项，继续往前找只会
      // 误认上层列表。
      break;
    }
    sawBlank = false;
    cursor = previousStart;
    linesBack++;
  }
  return 0;
}

// 返回代码段结束位置。围栏不能跨出所属容器：遇到容器结束的行，代码段就截止在那里，
// 后面的正文必须继续剥离——marked 在容器结束时同样终止代码块，会把后面的裸标签当
// HTML 透传出去（这是真正的 XSS 入口，不能按"代码到文末"处理）。
function findClosingFence(text: string, fence: Fence): number {
  const { marker, length, bodyStart, container, listContentIndent } = fence;
  let lineStart = bodyStart + 1;
  while (lineStart <= text.length) {
    if (lineStart > text.length || text[lineStart - 1] !== '\n') {
      break;
    }
    const line = parseLineContainer(text, lineStart);
    if (line.quoteDepth < container.quoteDepth) {
      return lineStart;
    }
    if (line.quoteDepth === container.quoteDepth) {
      const blank = isBlankLine(text, lineStart, line.indentEnd);
      if (!blank && text[line.indentEnd] === marker) {
        const runLength = countMarkerRun(text, line.indentEnd, marker);
        if (runLength >= length) {
          let after = line.indentEnd + runLength;
          while (text[after] === ' ' || text[after] === '\t') {
            after++;
          }
          // CRLF：闭合围栏行末是 \r\n，跳过 \r 后仍以 \n 定位行尾。
          if (text[after] === '\r') {
            after++;
          }
          if (after >= text.length || text[after] === '\n') {
            return after;
          }
        }
      }
      // 只有列表项里的围栏才按正文列判断结束：顶层围栏自己带 1~3 个空格时，
      // 其后的代码行可以缩进更浅，那仍是同一个代码块。
      if (!blank && line.indent < listContentIndent) {
        return lineStart;
      }
    }
    lineStart = lineEndFrom(text, lineStart) + 1;
  }
  return text.length;
}

// 行内代码：开头 N 个反引号必须由恰好 N 个闭合；找不到闭合就当普通文本（与
// CommonMark 一致），这样正文里的落单反引号不会把后文整段当成代码。
//
// 按行预建"标记长度 -> 出现位置"索引再二分，避免逐字符重扫：一行里许多长度不同的
// 落单反引号会把朴素扫描退化成 O(n²)（该函数在流式渲染中每帧都会执行）。
type LineBacktickIndex = {
  lineStart: number;
  lineEnd: number;
  byLength: Map<number, number[]>;
};

function buildLineBacktickIndex(text: string, lineStart: number): LineBacktickIndex {
  const lineEnd = lineEndFrom(text, lineStart);
  const byLength = new Map<number, number[]>();
  let index = lineStart;
  while (index < lineEnd) {
    if (text[index] !== '`') {
      index++;
      continue;
    }
    const length = countMarkerRun(text, index, '`');
    const positions = byLength.get(length);
    if (positions) {
      positions.push(index);
    } else {
      byLength.set(length, [index]);
    }
    index += length;
  }
  return { lineStart, lineEnd, byLength };
}

function findFirstAfter(positions: number[], after: number): number {
  let low = 0;
  let high = positions.length;
  while (low < high) {
    const mid = (low + high) >>> 1;
    if (positions[mid] <= after) {
      low = mid + 1;
    } else {
      high = mid;
    }
  }
  return low < positions.length ? positions[low] : -1;
}

function splitMarkdownCodeSegments(markdown: string): MarkdownCodeSegment[] {
  const segments: MarkdownCodeSegment[] = [];
  let proseStart = 0;
  let index = 0;
  // 行内闭合查找的行索引，按行惰性构建并只向后推进（行内匹配不会跨行）。
  let lineIndex: LineBacktickIndex | null = null;

  const push = (code: boolean, start: number, end: number) => {
    if (end > start) {
      segments.push({ code, text: markdown.slice(start, end) });
    }
  };

  while (index < markdown.length) {
    const atLineStart = index === 0 || markdown[index - 1] === '\n';

    if (atLineStart) {
      const htmlBlock = matchHtmlBlockStart(markdown, index);
      if (htmlBlock) {
        // HTML 块整体按正文处理（其中的裸标签必须照常剥离）。
        index = skipHtmlBlock(markdown, index, htmlBlock);
        continue;
      }

      const fence = matchOpeningFence(markdown, index);
      if (fence) {
        const closeEnd = findClosingFence(markdown, fence);
        push(false, proseStart, index);
        push(true, index, closeEnd);
        proseStart = closeEnd;
        index = closeEnd;
        continue;
      }
    }

    if (markdown[index] === '`') {
      if (!lineIndex || index < lineIndex.lineStart || index > lineIndex.lineEnd) {
        lineIndex = buildLineBacktickIndex(markdown, markdown.lastIndexOf('\n', index - 1) + 1);
      }
      const length = countMarkerRun(markdown, index, '`');
      const positions = lineIndex.byLength.get(length);
      const close = positions ? findFirstAfter(positions, index + length - 1) : -1;
      if (close !== -1) {
        push(false, proseStart, index);
        push(true, index, close + length);
        proseStart = close + length;
        index = close + length;
        continue;
      }
      index += length;
      continue;
    }

    index++;
  }

  push(false, proseStart, markdown.length);
  return segments;
}

const DANGEROUS_TAG_PATTERNS = [
  /<script\b[^<]*(?:(?!<\/script>)<[^<]*)*<\/script>/gi,
  /<iframe\b[^<]*(?:(?!<\/iframe>)<[^<]*)*<\/iframe>/gi,
  /<object\b[^<]*(?:(?!<\/object>)<[^<]*)*<\/object>/gi,
  /<embed\b[^<]*(?:(?!<\/embed>)<[^<]*)*<\/embed>/gi,
];

/**
 * 安全地处理 Markdown 内容
 * @param markdown Markdown 文本
 * @returns 剥离危险标签后的 Markdown 文本
 */
export function safeMarkdownToHTML(markdown: string): string {
  if (!markdown || typeof markdown !== 'string') {
    return '';
  }

  // 只在代码段之外的正文里剥离危险标签，代码示例原样保留。
  return splitMarkdownCodeSegments(markdown)
    .map((segment) => {
      if (segment.code) {
        return segment.text;
      }
      return DANGEROUS_TAG_PATTERNS.reduce(
        (prose, pattern) => prose.replace(pattern, ''),
        segment.text,
      );
    })
    .join('');
}

/**
 * 清理用户输入
 * @param input 用户输入
 * @returns 清理后的安全输入
 */
export function sanitizeUserInput(input: string): string {
  if (!input || typeof input !== 'string') {
    return '';
  }
  
  // 移除控制字符
  let cleaned = input.replace(/[\x00-\x1F\x7F-\x9F]/g, '');
  
  // 限制长度
  if (cleaned.length > 10000) {
    cleaned = cleaned.substring(0, 10000);
  }
  
  return cleaned.trim();
}

/**
 * 验证图片 URL 是否安全
 * @param url 图片 URL
 * @returns 是否为安全的图片 URL
 */
export function isValidImageURL(url: string): boolean {
  if (!isValidURL(url)) {
    return false;
  }
  
  return true;
}

/**
 * 创建安全的图片元素
 * @param src 图片源
 * @param alt 替代文本
 * @param title 标题
 * @returns 安全的图片 HTML
 */
export function createSafeImage(src: string, alt: string = '', title: string = ''): string {
  if (!isValidImageURL(src)) {
    return '';
  }
  
  // src is validated by isValidImageURL; keep URL structure unchanged.
  // Only escape quotes to avoid breaking attributes.
  const safeSrc = src.replace(/"/g, '&quot;');
  const safeAlt = escapeHTML(alt);
  const safeTitle = escapeHTML(title);
  
  return `<img src="${safeSrc}" alt="${safeAlt}" title="${safeTitle}" class="markdown-image" style="max-width: 100%; height: auto;">`;
}

type ProtectedFileLoadResult =
  | ({ status: 'loaded' } & LoadedProtectedFile)
  | { status: 'missing' }
  | { status: 'failed' };

type HiddenProtectedImage = {
  display: string;
  parent: HTMLElement | null;
  parentDisplay: string;
};

type ProtectedFileCacheState = {
  blobByRequest: Map<string, LoadedProtectedFile>;
  fileBySource: Map<string, LoadedProtectedFile>;
  missingRequests: Set<string>;
  failures: Map<string, number>;
  inflight: Map<string, Promise<ProtectedFileLoadResult>>;
  retryGeneration: number;
  imageRequests: WeakMap<HTMLImageElement, string>;
  hiddenImages: WeakMap<HTMLImageElement, HiddenProtectedImage>;
};

// Keep object URLs alive across Vite hot updates. A hot update replaces this
// module but not the page document, so module-local Maps would forget valid
// blob URLs and make already-loaded images fall back to the 1x1 placeholder.
const protectedFileCacheState = (() => {
  const fresh = (): ProtectedFileCacheState => ({
    blobByRequest: new Map(),
    fileBySource: new Map(),
    missingRequests: new Set(),
    failures: new Map(),
    inflight: new Map(),
    retryGeneration: 0,
    imageRequests: new WeakMap(),
    hiddenImages: new WeakMap(),
  });
  if (typeof window === 'undefined') return fresh();
  const scope = window as typeof window & {
    __weknoraProtectedFileCacheV4__?: ProtectedFileCacheState;
  };
  scope.__weknoraProtectedFileCacheV4__ ||= fresh();
  return scope.__weknoraProtectedFileCacheV4__;
})();

const protectedFileBlobCache = protectedFileCacheState.blobByRequest;
// File keyed by the protected source URL (e.g. `resource://...`). Once an
// image or download card has been hydrated, re-renders of the same markdown
// can emit the blob src / card HTML directly instead of the placeholder.
const protectedFileBySource = protectedFileCacheState.fileBySource;
// A 404 may mean a temporary message ID was not found, not that the resource
// is missing in every message/workspace. Cache it only under that request.
const protectedFileMissingRequests = protectedFileCacheState.missingRequests;
// Throttle retries of failed file fetches. During streaming the same markdown
// is re-rendered on every chunk, producing brand-new <img> elements (so the
// per-element `authHydrated` flag is reset each time). Without throttling a
// not-yet-generated file (404) would be re-requested on every chunk. We record
// the last failure time per URL and skip re-fetching within a cooldown window,
// while still allowing a later attempt once the file becomes available.
const protectedFileFailureCache = protectedFileCacheState.failures;
const protectedFileInflight = protectedFileCacheState.inflight;
const PROTECTED_FILE_RETRY_COOLDOWN_MS = 5000;
const protectedImageRequests = protectedFileCacheState.imageRequests;
const hiddenProtectedImages = protectedFileCacheState.hiddenImages;

/**
 * 将 Markdown 里通过 /files 代理的图片，改为用带鉴权 Header 的 fetch 拉取后再显示。
 * 用于避免在 URL 中暴露 token。
 */
/**
 * 清除失败重试冷却记录。在流式结束等场景调用，让此前因文件尚未生成而 404
 * 的图片可以立即重新尝试加载，而无需等待冷却窗口结束。
 */
export function clearProtectedFileFailureCache(): void {
  // An earlier request can still be in flight when completion arrives. Its
  // failure must get one fresh attempt against the newly persisted message.
  protectedFileCacheState.retryGeneration++;
  protectedFileFailureCache.clear();
  protectedFileMissingRequests.clear();
}

/**
 * 登出或切换工作空间时清空受保护文件缓存并释放 blob URL，
 * 避免 SPA 导航下后续账号/工作空间复用上一身份的缓存字节。
 */
export function clearProtectedFileCache(): void {
  protectedFileCacheState.retryGeneration++;
  if (typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
    const revoked = new Set<string>();
    for (const file of protectedFileBlobCache.values()) {
      if (file?.blobURL && !revoked.has(file.blobURL)) {
        revoked.add(file.blobURL);
        URL.revokeObjectURL(file.blobURL);
      }
    }
    for (const file of protectedFileBySource.values()) {
      if (file?.blobURL && !revoked.has(file.blobURL)) {
        revoked.add(file.blobURL);
        URL.revokeObjectURL(file.blobURL);
      }
    }
  }
  protectedFileBlobCache.clear();
  protectedFileBySource.clear();
  protectedFileMissingRequests.clear();
  protectedFileFailureCache.clear();
  protectedFileInflight.clear();
}

function resetFailedProtectedImage(img: HTMLImageElement): void {
  img.dataset.authHydrated = '0';
  // If protectProviderImageSrcInHTML optimistically inserted a cached blob URL
  // from an earlier scope/account, clear it when the current scope denies access.
  if ((img.getAttribute('src') || '').trim().startsWith('blob:')) {
    img.src = PROVIDER_IMAGE_PLACEHOLDER;
  }
}

function protectedImageSource(img: HTMLImageElement): string {
  return normalizeProtectedImageElement(img)
    || (img.getAttribute('data-protected-src') || '').trim()
    || (img.getAttribute('src') || '').trim();
}

function forEachProtectedImageWithSource(
  root: ParentNode,
  sourceURL: string,
  requestKey: string,
  callback: (img: HTMLImageElement) => void,
): void {
  root.querySelectorAll<HTMLImageElement>('img[data-protected-src]').forEach((candidate) => {
    if (protectedImageRequests.get(candidate) === requestKey && protectedImageSource(candidate) === sourceURL) callback(candidate);
  });
}

function hideMissingProtectedImages(root: ParentNode, sourceURL: string, requestKey: string): void {
  forEachProtectedImageWithSource(root, sourceURL, requestKey, (img) => {
    // Keep the node addressable for completion/scope retries. v-stable-html
    // skips unchanged HTML, so removing it would make a settled 404 permanent
    // even after failure state is cleared and the resource becomes readable.
    if (!hiddenProtectedImages.has(img)) {
      const parent = img.parentElement;
      const standalone = parent?.tagName === 'P' && !parent.textContent?.trim() && parent.children.length === 1
        ? parent : null;
      hiddenProtectedImages.set(img, {
        display: img.style.display, parent: standalone, parentDisplay: standalone?.style.display || '',
      });
    }
    img.style.display = 'none';
    img.setAttribute('data-protected-hidden', '1');
    const parent = hiddenProtectedImages.get(img)?.parent;
    if (parent) {
      parent.style.display = 'none';
      parent.setAttribute('data-protected-hidden', '1');
    }
    img.dataset.authHydrated = '0';
  });
}

function applyHydratedProtectedImage(root: ParentNode, sourceURL: string, file: LoadedProtectedFile, requestKey: string): void {
  forEachProtectedImageWithSource(root, sourceURL, requestKey, (img) => {
    const hidden = hiddenProtectedImages.get(img);
    if (hidden) {
      img.style.display = hidden.display;
      img.removeAttribute('data-protected-hidden');
      if (hidden.parent) {
        hidden.parent.style.display = hidden.parentDisplay;
        hidden.parent.removeAttribute('data-protected-hidden');
      }
      hiddenProtectedImages.delete(img);
    }
    if (!isRasterProtectedImage(file)) {
      applyProtectedFile(img, file, sourceURL);
      return;
    }
    img.src = file.blobURL;
    img.dataset.authHydrated = '1';
    img.removeAttribute('data-img-loading');
  });
}

function ensureProtectedResourceCardClicks(): void {
  if (typeof window === 'undefined') return;
  const scope = window as typeof window & { __weknoraProtectedCardClicks__?: boolean };
  if (scope.__weknoraProtectedCardClicks__) return;
  scope.__weknoraProtectedCardClicks__ = true;
  window.addEventListener('click', (event) => {
    const target = event.target as Element | null;
    const link = target?.closest?.('a.protected-resource-card');
    if (!(link instanceof HTMLAnchorElement)) return;
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    const source = link.dataset.protectedResource || '';
    const file = protectedFileBySource.get(source);
    if (!file) return;
    const preview = new CustomEvent(RESOURCE_PREVIEW_EVENT, {
      detail: file,
      cancelable: true,
    });
    if (!window.dispatchEvent(preview)) event.preventDefault();
    event.stopPropagation();
  }, true);
}

/**
 * 将内容里的受保护图片（resource:// 等）通过对应的文件代理带鉴权拉取，
 * 再以 blob URL 替换显示。
 *
 * 走哪条代理由 {@link resolveProtectedFileAccess} 决定：应用入口注册的默认
 * 上下文（如嵌入应用的 Embed 平面）优先，组件只在同一鉴权平面内用
 * `access` 细化作用域（如知识库）。
 */
export async function hydrateProtectedFileImages(
  root: ParentNode | null | undefined,
  access?: ProtectedFileAccessContext,
): Promise<void> {
  if (!root || typeof window === 'undefined') {
    return;
  }

  ensureProtectedResourceCardClicks();

  const images = root.querySelectorAll<HTMLImageElement>(
    'img[data-protected-src], img[src^="resource://"], img[src^="storage://"], img[src^="local://"], img[src^="minio://"], img[src^="cos://"], img[src^="tos://"], img[src^="s3://"], img[src^="oss://"], img[src^="ks3://"], img[src^="obs://"]',
  );
  if (!images.length) {
    return;
  }

  const resolvedAccess = resolveProtectedFileAccess(access);

  await Promise.all(Array.from(images).map(async (img) => {
    const normalizedSourceURL = normalizeProtectedImageElement(img);
    const protectedSrc = (img.getAttribute('data-protected-src') || '').trim();
    const src = (img.getAttribute('src') || '').trim();
    const sourceURL = normalizedSourceURL || protectedSrc || src;
    if (!sourceURL) {
      return;
    }
    // A null request means this source cannot be fetched under the current
    // access context (not a storage path, or the embed token has not arrived
    // yet). Leave the placeholder so a later pass can retry.
    const request = buildProtectedFileRequest(sourceURL, resolvedAccess);
    if (!request) {
      resetFailedProtectedImage(img);
      return;
    }
    const { url: requestURL, headers } = request;
    const requestKey = JSON.stringify([requestURL, headers]);
    if (img.dataset.authHydrated === '1' && src.startsWith('blob:') && protectedImageRequests.get(img) === requestKey) {
      return;
    }
    protectedImageRequests.set(img, requestKey);
    if (protectedFileMissingRequests.has(requestKey)) {
      hideMissingProtectedImages(root, sourceURL, requestKey);
      return;
    }
    img.dataset.authHydrated = '1';

    const cachedBlobURL = protectedFileBlobCache.get(requestKey);
    if (cachedBlobURL) {
      applyHydratedProtectedImage(root, sourceURL, cachedBlobURL, requestKey);
      return;
    }

    const lastFailure = protectedFileFailureCache.get(requestKey);
    if (lastFailure !== undefined && Date.now() - lastFailure < PROTECTED_FILE_RETRY_COOLDOWN_MS) {
      resetFailedProtectedImage(img);
      return;
    }

    // Every component that references the same image awaits the shared task.
    // The previous Set-based de-dupe made later components return immediately;
    // only the component that started the fetch was updated, leaving all other
    // occurrences stuck on the transparent placeholder forever.
    let loadTask = protectedFileInflight.get(requestKey);
    if (!loadTask) {
      loadTask = (async (): Promise<ProtectedFileLoadResult> => {
        for (let attempt = 0; ; attempt++) {
          const generation = protectedFileCacheState.retryGeneration;
          try {
            const resp = await fetch(requestURL, {
              method: 'GET',
              headers,
              credentials: 'include',
            });
            if (!resp.ok) {
              if (attempt === 0 && generation !== protectedFileCacheState.retryGeneration) continue;
              if (resp.status === 404) {
                protectedFileFailureCache.set(requestKey, Date.now());
                return { status: 'missing' };
              }
              throw new Error(`HTTP ${resp.status}`);
            }
            const blob = await resp.blob();
            const blobURL = URL.createObjectURL(blob);
            const file = { blobURL, blob, fileName: responseFileName(resp.headers.get("Content-Disposition"), sourceURL) };
            protectedFileBlobCache.set(requestKey, file);
            protectedFileFailureCache.delete(requestKey);
            return { status: 'loaded', ...file };
          } catch (error) {
            if (attempt === 0 && generation !== protectedFileCacheState.retryGeneration) continue;
            console.warn('[security] hydrateProtectedFileImages failed:', error);
            protectedFileFailureCache.set(requestKey, Date.now());
            return { status: 'failed' };
          }
        }
      })().finally(() => protectedFileInflight.delete(requestKey));
      protectedFileInflight.set(requestKey, loadTask);
    }

    const result = await loadTask;
    // A late response for an old message ID must not remove or overwrite an
    // image that has since been reauthorized under its persisted message ID.
    if (protectedImageRequests.get(img) !== requestKey) return;
    if (result.status === 'loaded') {
      protectedFileBySource.set(sourceURL, result);
      protectedFileMissingRequests.delete(requestKey);
      applyHydratedProtectedImage(root, sourceURL, result, requestKey);
      return;
    }
    if (result.status === 'missing') {
      protectedFileMissingRequests.add(requestKey);
      hideMissingProtectedImages(root, sourceURL, requestKey);
      return;
    }
    if (result.status === 'failed') {
      resetFailedProtectedImage(img);
    }
  }));
}
