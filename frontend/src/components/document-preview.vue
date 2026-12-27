// @ts-nocheck
<script setup lang="ts">
import { indexEmbeddedSourceImages } from '@/utils/sourceImage';
import { ref, shallowRef, watch, onMounted, onUnmounted, onErrorCaptured, nextTick, defineAsyncComponent } from 'vue';
import { getKnowledgeDetails, listKnowledgeFiles, previewKnowledgeFile } from '@/api/knowledge-base/index';
import { previewTemporaryAttachment } from '@/api/chat/temporary-attachments';
import { downloadArtifact } from '@/api/chat';
import { downloadEmbedArtifact } from '@/api/embed';
import { planArtifactDownload, type EmbedArtifactAccess } from '@/utils/artifactDownloadRequest';
import { highlightCode } from '@/utils/highlight';
import 'katex/dist/katex.min.css';
import { useI18n } from 'vue-i18n';
import { sanitizeHTML, sanitizeMarkdownHTML, hydrateProtectedFileImages } from '@/utils/security';
import { resolveProtectedFileAccess, type ProtectedFileAccessContext } from '@/utils/protectedFileAccess';
import { preparePptxPreview, isCompletePptxRender } from '@/utils/pptxPreview';
import { findMarkdownSourceRange } from '@/utils/markdownSourceLocate';
import { renderDocumentPreviewMarkdown } from '@/utils/documentPreviewMarkdown';
import {
  neutralizeRelativePreviewImages,
  PREVIEW_IMAGE_PAGE_SIZE,
  rewriteKnowledgeMarkdownImages,
} from '@/utils/markdownPreviewImages';
import { buildHtmlPreview } from '@/utils/htmlPreview';
import MermaidFilePreview from './mermaid-file/MermaidFilePreview.vue';
import { renderMermaidImages } from './mermaid-file/renderImages';
import {
  FILE_PREVIEW_SNIFF_BYTES,
  getHighlightLang as resolveHighlightLang,
  getPreviewMimeType,
  prettyPrintJson,
  resolveFilePreviewExt,
  resolvePreviewKind,
  shouldPrettyPrintJson,
  sniffPreview,
  isValidUTF8,
  type FilePreviewKind,
} from '@/utils/filePreview';
import {
  findInText,
  sourceQuoteText,
  type SourceLocateRequest,
  type SourceLocator,
} from '@/utils/sourceLocator';
import {
  buildTextIndex,
  findTextRange,
  highlightElements,
  highlightRanges,
  rangeForOffsets,
  scrollRectIntoContainer,
} from '@/utils/sourceLocatorDom';
import { matchSpreadsheetSourceRows, spreadsheetScopeCovered } from '@/utils/spreadsheetSource';
import { renderEpubPreview } from '@/utils/epubPreview';


const VueOfficePptx = defineAsyncComponent(() => import('@vue-office/pptx'));
const PdfSourceViewer = defineAsyncComponent(() => import('@/components/source-preview/PdfSourceViewer.vue'));

const { t } = useI18n();

const props = defineProps<{
  sourceBlob?: Blob;
  knowledgeId?: string;
  knowledgeBaseId?: string;
  sessionId?: string;
  attachmentId?: string;
  messageId?: string;
  artifactIndex?: number;
  embed?: EmbedArtifactAccess;
  fileType: string;
  fileName: string;
  active: boolean;
  fillHeight?: boolean;
  /** Place preview actions beside the host header's download button. */
  toolbarTarget?: HTMLElement | null;
  /**
   * Source mode renders PDFs with pdf.js instead of the browser viewer so a
   * citation can be scrolled to and highlighted.
   */
  sourceMode?: boolean;
  /** Where to scroll and what to highlight once the file is rendered. */
  locate?: SourceLocateRequest | null;
}>();

export type SourceLocateResult = { found: boolean; precise: boolean; granularity?: string; reason?: string };

const emit = defineEmits<{
  located: [result: SourceLocateResult];
}>();

const loading = ref(false);
const error = ref('');
// Async renderer setup/mount failures do not emit the renderer's `error` event.
// Surface them in the preview instead of leaving an empty document area.
onErrorCaptured((err) => {
  error.value = t('preview.loadFailed');
  loading.value = false;
  console.error('Document renderer failed:', err);
  return false;
});
const previewType = ref<FilePreviewKind>('unsupported');
const blobUrl = ref('');
const textContent = ref('');
const highlightedCode = ref('');
const markdownHtml = ref('');
const excelHtml = ref('');
const mermaidSource = ref<string | null>(null);
let loadedMermaidBlob: Blob | undefined;
const htmlViewMode = ref<'render' | 'source'>('render');
const pptxData = shallowRef<ArrayBuffer | null>(null);
const pdfData = shallowRef<ArrayBuffer | null>(null);
const epubHtml = ref('');
// Sanitized rendered view of a knowledge HTML document (source mode keeps
// the hljs code view; artifact sources use the sandboxed iframe instead).
const htmlDocHtml = ref('');
let epubObjectUrls: string[] = [];
let excelSheetNames: string[] = [];
let previewExt = '';
let pptxSlideCount = 0;
function onPptxRendered(result: unknown) {
  if (!isCompletePptxRender(result, pptxSlideCount)) {
    error.value = t('preview.loadFailed');
    return;
  }
  scheduleLocate();
}
const docxContainer = ref<HTMLElement | null>(null);
const imageNaturalWidth = ref(0);
const imageNaturalHeight = ref(0);
let loadedForId = '';
let resolvedKnowledgeBaseId = '';
let markdownImageGeneration = 0;
let markdownImageUrls: string[] = [];

function revokeMarkdownImageUrls() {
  for (const url of markdownImageUrls) URL.revokeObjectURL(url);
  markdownImageUrls = [];
}

const isFullscreen = ref(false);
const previewRoot = ref<HTMLElement | null>(null);
const previewContent = ref<HTMLElement | null>(null);

function focusPreviewContent() {
  const root = previewRoot.value;
  if (!props.active || !root?.isConnected) return;
  // Focus the actual scrolling element so the browser handles arrows, Space,
  // PageUp/Down and Home/End, including native iframe and media controls.
  const target = previewContent.value || docxContainer.value || root;
  target.focus({ preventScroll: true });
}

watch(
  () => [props.active, previewRoot.value, getPreviewSourceKey(), props.sourceBlob, htmlViewMode.value, isFullscreen.value],
  async () => {
    if (!props.active) return;
    const previousFocus = document.activeElement;
    await nextTick();
    // Do not override a user who moved to another control while rendering.
    if (document.activeElement !== previousFocus && document.activeElement !== document.body) return;
    focusPreviewContent();
  },
  { flush: 'post' },
);

watch(
  () => [previewContent.value, docxContainer.value],
  () => {
    // While downloading, focus rests on the preview root. Transfer it only
    // if it is still there when the content arrives (never steal input focus).
    if (document.activeElement === previewRoot.value) focusPreviewContent();
  },
  { flush: 'post' },
);

function onPreviewFrameLoad() {
  if (document.activeElement === previewContent.value || document.activeElement === previewRoot.value) {
    focusPreviewContent();
  }
}

function toggleFullscreen() {
  if (isFullscreen.value) {
    void exitPreviewFullscreen();
  } else {
    void enterPreviewFullscreen();
  }
}

let fallbackOverflow: string | null = null;
let fullscreenDisposed = false;

async function enterPreviewFullscreen() {
  const root = previewRoot.value;
  if (!props.active || !root?.isConnected) return;
  // Native fullscreen also handles Escape when focus is inside a PDF viewer
  // or a sandboxed HTML iframe, whose keyboard events cannot bubble here.
  if (root.requestFullscreen) {
    try {
      await root.requestFullscreen();
      if (fullscreenDisposed || !props.active) {
        if (document.fullscreenElement === root) await document.exitFullscreen();
      } else {
        syncFullscreen();
      }
      return;
    } catch {
      // Embedded hosts may disallow the Fullscreen API. Keep page fullscreen
      // available there, with Escape handled in the parent document.
    }
  }
  if (fullscreenDisposed || !props.active || !root.isConnected) return;
  if (fallbackOverflow === null) fallbackOverflow = document.body.style.overflow;
  document.body.style.overflow = 'hidden';
  isFullscreen.value = true;
}

function clearFallbackFullscreen() {
  if (fallbackOverflow !== null) {
    document.body.style.overflow = fallbackOverflow;
    fallbackOverflow = null;
  }
  isFullscreen.value = false;
}

async function exitPreviewFullscreen() {
  if (previewRoot.value && document.fullscreenElement === previewRoot.value) {
    try {
      await document.exitFullscreen();
    } catch {
      // The browser may already have exited in response to Escape.
    }
    syncFullscreen();
    return;
  }
  clearFallbackFullscreen();
}

function syncFullscreen() {
  if (fallbackOverflow === null) {
    isFullscreen.value = !!previewRoot.value && document.fullscreenElement === previewRoot.value;
  }
}

function onFullscreenEscape(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.isComposing || !isFullscreen.value || !props.active) return;
  // Consume this Escape before a containing drawer can also close.
  event.preventDefault();
  event.stopImmediatePropagation();
  void exitPreviewFullscreen();
}

watch(() => props.active, (active) => {
  if (!active) void exitPreviewFullscreen();
});

onMounted(() => {
  document.addEventListener('fullscreenchange', syncFullscreen);
  window.addEventListener('keydown', onFullscreenEscape, true);
});

onUnmounted(() => {
  fullscreenDisposed = true;
  document.removeEventListener('fullscreenchange', syncFullscreen);
  window.removeEventListener('keydown', onFullscreenEscape, true);
  void exitPreviewFullscreen();
  clearFallbackFullscreen();
});


function ensureBlobType(blob: Blob, ft: string): Blob {
  const expected = getPreviewMimeType(ft);
  if (blob.type === expected) return blob;
  return new Blob([blob], { type: expected });
}

function getHighlightLang(ft: string): string {
  return resolveHighlightLang(ft);
}

async function renderDocx(blob: Blob) {
  const { renderAsync } = await import('docx-preview');
  if (docxContainer.value) {
    docxContainer.value.innerHTML = '';
    await renderAsync(blob, docxContainer.value, undefined, {
      className: 'docx-preview-wrapper',
      inWrapper: true,
      ignoreWidth: false,
      ignoreHeight: false,
      ignoreFonts: false,
      breakPages: true,
      ignoreLastRenderedPageBreak: true,
      experimental: false,
      trimXmlDeclaration: true,
      // docx-preview otherwise loads embedded HTML into a same-origin iframe.
      renderAltChunks: false,
      useBase64URL: true,
    });
    if (docxContainer.value) await indexEmbeddedSourceImages(docxContainer.value);
  }
}

function decodeCSVBlob(arrayBuffer: ArrayBuffer): string {
  const bytes = new Uint8Array(arrayBuffer);
  if (bytes[0] === 0xEF && bytes[1] === 0xBB && bytes[2] === 0xBF) {
    return new TextDecoder('utf-8').decode(bytes);
  }
  if (isValidUTF8(bytes)) {
    return new TextDecoder('utf-8').decode(bytes);
  }
  return new TextDecoder('gbk').decode(bytes);
}

async function renderExcel(blob: Blob, fileType?: string) {
  const XLSX = await import('xlsx');
  const arrayBuffer = await blob.arrayBuffer();

  let workbook;
  const lowerType = fileType?.toLowerCase();
  if (lowerType === 'csv') {
    const csvText = decodeCSVBlob(arrayBuffer);
    workbook = XLSX.read(csvText, { type: 'string' });
  } else if (lowerType === 'tsv' || lowerType === 'tab') {
    const tsvText = decodeCSVBlob(arrayBuffer);
    workbook = XLSX.read(tsvText, { type: 'string', FS: '\t' });
  } else {
    workbook = XLSX.read(arrayBuffer, { type: 'array' });
  }

  excelSheetNames = [...workbook.SheetNames];
  let html = '';
  workbook.SheetNames.forEach((name, sheetIdx) => {
    const sheet = workbook.Sheets[name];
    const sheetHtml = XLSX.utils.sheet_to_html(sheet, { id: `sheet-${sheetIdx}` });
    html += `<div class="excel-sheet">`;
    if (workbook.SheetNames.length > 1) {
      html += `<div class="excel-sheet-name">${name}</div>`;
    }
    html += sheetHtml;
    html += `</div>`;
  });
  excelHtml.value = sanitizeHTML(html);
}

async function renderText(blob: Blob, fileType: string) {
  renderTextContent(await blob.text(), fileType);
}

function renderTextContent(text: string, fileType: string) {
  if (shouldPrettyPrintJson(fileType)) {
    text = prettyPrintJson(text);
  }
  textContent.value = text;

  const lang = getHighlightLang(fileType);
  highlightedCode.value = highlightCode(text, lang).html;
}

const markdownBody = ref<HTMLElement | null>(null);

watch([() => props.active, markdownHtml, markdownBody], ([active, , body], _, onCleanup) => {
  if (!active || !body) return;
  const blocks = [...body.querySelectorAll<HTMLPreElement>('pre[data-preview-mermaid]:not([hidden])')];
  if (!blocks.length) return;
  const controller = new AbortController();
  onCleanup(() => controller.abort());
  void renderMarkdownDiagrams(blocks, controller.signal);
}, { flush: 'post' });

async function renderMarkdownDiagrams(blocks: HTMLPreElement[], signal: AbortSignal) {
  try {
    const images = await renderMermaidImages(blocks.map(block => block.textContent ?? ''), signal);
    const replaced = await Promise.all(blocks.map(async (block, index) => {
      const src = images[index];
      if (!src || signal.aborted) return false;
      const image = document.createElement('img');
      image.className = 'markdown-mermaid-diagram';
      image.alt = t('mermaid.diagram');
      image.src = src;
      // Keep the source visible if the browser cannot load the generated image.
      await image.decode().catch(() => {});
      if (!image.naturalWidth || signal.aborted || !block.isConnected) return false;
      block.after(image);
      // Keep the original text in the source index for citations that span the diagram.
      block.hidden = true;
      return true;
    }));
    if (!signal.aborted && replaced.some(Boolean)) scheduleLocate();
  } catch {
    // The sanitized code blocks remain visible if the renderer is unavailable.
  }
}

async function renderMarkdown(blob: Blob, generation: number, sourceKey: string) {
  const text = await blob.text();
  if (generation !== markdownImageGeneration || getPreviewSourceKey() !== sourceKey) {
    return;
  }

  // 校验文本内容是否有效
  if (!text || typeof text !== 'string') {
    markdownHtml.value = '<p style="color: var(--td-text-color-disabled); text-align: center; padding: 20px;">文档内容为空</p>';
    return;
  }

  revokeMarkdownImageUrls();
  const previewOptions = {
    // 预览工具栏已经显示文件名；正文第一行的同名 H1 属于重复标题。
    titles: [props.fileName],
    renderMermaid: true,
  };
  // Relative images stay on a data URI unless a sibling file replaces them.
  // Painting the original href makes the browser request it from the page route.
  let source = props.knowledgeId ? neutralizeRelativePreviewImages(text) : text;
  if (props.knowledgeId) {
    markdownHtml.value = renderDocumentPreviewMarkdown(source, undefined, previewOptions);
    try {
      const rewritten = await rewriteKnowledgeMarkdownImages(text, props.knowledgeId, {
        getKnowledge: async (id) => {
          const res = await getKnowledgeDetails(id);
          const data = res?.data || res;
          if (!data || typeof data !== 'object') return null;
          if (
            generation === markdownImageGeneration &&
            getPreviewSourceKey() === sourceKey &&
            typeof data.knowledge_base_id === 'string' &&
            data.knowledge_base_id.trim()
          ) {
            resolvedKnowledgeBaseId = data.knowledge_base_id.trim();
          }
          return {
            knowledgeBaseId: data.knowledge_base_id || '',
            folderPath: data.folder_path || '',
          };
        },
        listFiles: async (knowledgeBaseId, folderPath, page) => {
          const res = await listKnowledgeFiles(knowledgeBaseId, {
            page,
            page_size: PREVIEW_IMAGE_PAGE_SIZE,
            folder_path: folderPath,
          });
          const rows = Array.isArray(res?.data) ? res.data : [];
          return {
            total: Number(res?.total ?? rows.length),
            rows: rows.map((row: { id?: string; file_name?: string; folder_path?: string }) => ({
              id: String(row?.id || ''),
              fileName: String(row?.file_name || ''),
              folderPath: row?.folder_path || '',
            })),
          };
        },
        loadPreview: (id) => previewKnowledgeFile(id),
      });
      if (generation !== markdownImageGeneration || getPreviewSourceKey() !== sourceKey) {
        for (const url of rewritten.objectUrls) URL.revokeObjectURL(url);
        return;
      }
      markdownImageUrls = rewritten.objectUrls;
      source = neutralizeRelativePreviewImages(rewritten.markdown);
    } catch (err) {
      console.warn('Relative markdown images were left unresolved', err);
    }
  }
  if (generation !== markdownImageGeneration || getPreviewSourceKey() !== sourceKey) return;
  markdownHtml.value = renderDocumentPreviewMarkdown(source, undefined, previewOptions);
}

function onImageLoad(e: Event) {
  const img = e.target as HTMLImageElement;
  imageNaturalWidth.value = img.naturalWidth;
  imageNaturalHeight.value = img.naturalHeight;
}

async function resolveMarkdownFileAccess(
  sourceKey: string,
  generation: number,
): Promise<ProtectedFileAccessContext | undefined> {
  const embedChannelId = (props.embed?.channelId || '').trim();
  const embedToken = (props.embed?.token || '').trim();
  if (embedChannelId && embedToken) {
    return { mode: 'embed', channelId: embedChannelId, token: embedToken };
  }
  const kbId = (props.knowledgeBaseId || resolvedKnowledgeBaseId || '').trim();
  if (kbId) {
    return { mode: 'knowledgeBase', kbId };
  }
  const sessionId = (props.sessionId || '').trim();
  const messageId = (props.messageId || '').trim();
  if (sessionId && messageId) {
    return { mode: 'message', sessionId, messageId };
  }
  const knowledgeId = (props.knowledgeId || '').trim();
  if (!knowledgeId || !previewContent.value?.querySelector('img[data-protected-src]')) {
    return undefined;
  }
  try {
    const res = await getKnowledgeDetails(knowledgeId);
    if (generation !== markdownImageGeneration || getPreviewSourceKey() !== sourceKey) {
      return undefined;
    }
    const data = res?.data || res;
    const fetchedKbId = typeof data?.knowledge_base_id === 'string' ? data.knowledge_base_id.trim() : '';
    if (fetchedKbId) {
      resolvedKnowledgeBaseId = fetchedKbId;
      return { mode: 'knowledgeBase', kbId: fetchedKbId };
    }
  } catch {
    // Fall through to the default auth plane if metadata cannot be loaded.
  }
  return undefined;
}

async function hydratePreviewMarkdownImages(sourceKey: string, generation: number): Promise<void> {
  await nextTick();
  if (generation !== markdownImageGeneration || getPreviewSourceKey() !== sourceKey || !previewContent.value) {
    return;
  }
  const access = await resolveMarkdownFileAccess(sourceKey, generation);
  if (generation !== markdownImageGeneration || getPreviewSourceKey() !== sourceKey || !previewContent.value) {
    return;
  }
  await hydrateProtectedFileImages(previewContent.value, access);
  // Markdown artifacts can embed same-workspace images that appear only inside
  // the artifact body (not in message.Content / AgentSteps). The message proxy
  // rejects those with 403; retry only still-unhydrated nodes against the
  // default tenant-scoped /files proxy so owners keep access without weakening
  // cross-tenant or embed isolation.
  if (
    access?.mode === 'message' &&
    resolveProtectedFileAccess(access).mode === 'message' &&
    generation === markdownImageGeneration &&
    getPreviewSourceKey() === sourceKey &&
    previewContent.value
  ) {
    const unhydrated = Array.from(
      previewContent.value.querySelectorAll<HTMLImageElement>('img[data-protected-src]'),
    ).filter(
      (img) => img.dataset.authHydrated !== '1' && img.getAttribute('data-protected-hidden') !== '1',
    );
    if (unhydrated.length > 0) {
      await hydrateProtectedFileImages({ querySelectorAll: () => unhydrated } as unknown as ParentNode);
    }
  }
}

function getPreviewSourceKey(): string {
  if (props.sourceBlob) {
    return `resource-blob:${props.fileName}:${props.fileType}:${props.sourceBlob.size}:${props.sourceBlob.type}`;
  }
  if (props.knowledgeId) return `knowledge:${props.knowledgeId}`;
  if (props.sessionId && props.attachmentId) return `attachment:${props.sessionId}:${props.attachmentId}`;
  if (
    props.sessionId &&
    props.messageId &&
    Number.isInteger(props.artifactIndex) &&
    (props.artifactIndex as number) >= 0
  ) {
    return `artifact:${props.sessionId}:${props.messageId}:${props.artifactIndex}`;
  }
  return '';
}

// Skill-generated HTML is often a self-contained chart that needs its own
// scripts. Knowledge-base files and chat attachments are untrusted uploads:
// they stay as source, matching the previous text preview.
function allowsHtmlScriptPreview(): boolean {
  return getPreviewSourceKey().startsWith('artifact:');
}

async function fetchPreviewBlob(): Promise<Blob> {
  if (props.sourceBlob) return props.sourceBlob;
  if (props.knowledgeId) {
    return previewKnowledgeFile(props.knowledgeId);
  }
  if (props.sessionId && props.attachmentId) {
    return previewTemporaryAttachment(props.sessionId, props.attachmentId);
  }
  if (
    props.sessionId &&
    props.messageId &&
    Number.isInteger(props.artifactIndex) &&
    (props.artifactIndex as number) >= 0
  ) {
    const plan = planArtifactDownload(
      {
        sessionId: props.sessionId,
        messageId: props.messageId,
        ...(props.embed ? { embed: props.embed } : {}),
      },
      props.artifactIndex as number,
    );
    if (plan.mode === 'embed') {
      return downloadEmbedArtifact(
        plan.channelId,
        plan.token,
        plan.sessionId,
        plan.messageId,
        plan.index,
        plan.sessionSig,
        plan.visitorId,
      );
    }
    return downloadArtifact(plan.sessionId, plan.messageId, plan.index);
  }
  throw new Error('Missing preview source');
}

function mermaidFallback(source: string) {
  if (!props.active || mermaidSource.value !== source) return;
  previewType.value = 'text';
  renderTextContent(source, 'mmd');
}

async function loadPreview() {
  const sourceKey = getPreviewSourceKey();
  if (!sourceKey) return;
  const sourceBlob = props.sourceBlob;
  if (loadedForId === sourceKey && (!loadedMermaidBlob || loadedMermaidBlob === sourceBlob)) return;

  cleanup();
  const generation = markdownImageGeneration;
  const isStaleLoad = () => generation !== markdownImageGeneration || getPreviewSourceKey() !== sourceKey;
  loading.value = true;
  error.value = '';
  // Knowledge HTML documents also default to the rendered (sanitized) view —
  // the citation locator matches rendered text, not the tagged source.
  htmlViewMode.value = 'render';

  let ft = resolveFilePreviewExt(props.fileName, props.fileType);
  previewType.value = resolvePreviewKind(ft);

  try {
    const rawBlob = await fetchPreviewBlob();
    if (isStaleLoad()) return;
    let kind = resolvePreviewKind(ft);
    if (kind === 'unsupported') {
      const sample = new Uint8Array(await rawBlob.slice(0, FILE_PREVIEW_SNIFF_BYTES).arrayBuffer());
      if (isStaleLoad()) return;
      const sniffed = sniffPreview(sample);
      kind = sniffed.kind;
      if (sniffed.ext) ft = sniffed.ext;
    }
    previewType.value = kind;

    if (kind === 'unsupported') {
      loading.value = false;
      return;
    }

    const blob = ensureBlobType(rawBlob, ft);
    loadedForId = sourceKey;

    loading.value = false;
    await nextTick();
    if (isStaleLoad()) return;

    previewExt = ft;
    switch (kind) {
      case 'pdf': {
        if (props.sourceMode) {
          const buf = await blob.arrayBuffer();
          if (isStaleLoad()) return;
          pdfData.value = buf;
        } else {
          blobUrl.value = URL.createObjectURL(blob);
        }
        break;
      }
      case 'image':
      case 'audio':
      case 'video': {
        blobUrl.value = URL.createObjectURL(blob);
        break;
      }
      case 'epub': {
        const rendered = await renderEpubPreview(await blob.arrayBuffer());
        if (isStaleLoad()) {
          for (const url of rendered.objectUrls) URL.revokeObjectURL(url);
          return;
        }
        epubObjectUrls = rendered.objectUrls;
        epubHtml.value = sanitizeHTML(rendered.html);
        break;
      }
      case 'html': {
        if (allowsHtmlScriptPreview()) {
          const previewHtml = buildHtmlPreview(await blob.text());
          if (isStaleLoad()) return;
          blobUrl.value = URL.createObjectURL(new Blob([previewHtml], { type: 'text/html;charset=utf-8' }));
        } else {
          // Knowledge HTML renders as a sanitized page so citation locating
          // matches the rendered text layer; the hljs code view stays
          // available behind the render/source toggle.
          htmlDocHtml.value = sanitizeHTML(await blob.text());
          if (!htmlDocHtml.value) htmlViewMode.value = 'source';
        }
        await renderText(blob, ft || 'html');
        break;
      }
      case 'docx': {
        await renderDocx(blob);
        break;
      }
      case 'excel': {
        await renderExcel(blob, ft);
        break;
      }
      case 'text': {
        await renderText(blob, ft);
        break;
      }
      case 'markdown': {
        await renderMarkdown(blob, generation, sourceKey);
        if (isStaleLoad()) return;
        // Markdown 里的 resource:// 等受保护图片需要按知识库/消息作用域带鉴权换 blob，
        // 避免跨空间共享知识库退回租户级 /files 返回 403。已换过的元素幂等跳过。
        await hydratePreviewMarkdownImages(sourceKey, generation);
        break;
      }
      case 'pptx': {
        const prepared = await preparePptxPreview(await blob.arrayBuffer());
        if (isStaleLoad() || !props.active) return;
        pptxSlideCount = prepared.slideCount;
        pptxData.value = prepared.data;
        break;
      }
      case 'mermaid': {
        const source = await blob.text();
        if (!isStaleLoad() && props.sourceBlob === sourceBlob && props.active) {
          loadedMermaidBlob = sourceBlob;
          mermaidSource.value = source;
        }
        break;
      }
    }
    if (isStaleLoad()) return;
    // PPTX renders asynchronously and locates from its rendered event.
    if (kind !== 'pptx') scheduleLocate();
  } catch (err: any) {
    if (generation !== markdownImageGeneration) return;
    console.error('Document preview failed:', err);
    error.value = err?.message || t('preview.loadFailed');
  } finally {
    if (generation === markdownImageGeneration) {
      loading.value = false;
    }
  }
}

function cleanup() {
  markdownImageGeneration += 1;
  revokeMarkdownImageUrls();
  if (blobUrl.value) {
    URL.revokeObjectURL(blobUrl.value);
    blobUrl.value = '';
  }
  textContent.value = '';
  highlightedCode.value = '';
  markdownHtml.value = '';
  excelHtml.value = '';
  mermaidSource.value = null;
  loadedMermaidBlob = undefined;
  htmlViewMode.value = 'render';
  pptxData.value = null;
  pdfData.value = null;
  for (const url of epubObjectUrls) URL.revokeObjectURL(url);
  epubObjectUrls = [];
  epubHtml.value = '';
  excelSheetNames = [];
  clearLocateMarks();
  pptxSlideCount = 0;
  imageNaturalWidth.value = 0;
  imageNaturalHeight.value = 0;
  loadedForId = '';
  resolvedKnowledgeBaseId = '';
  if (docxContainer.value) {
    docxContainer.value.innerHTML = '';
  }
}

// ── Citation locating ──
// Each preview kind reveals a SourceLocateRequest its own way: structural
// locators first (page, block, slide, rows, section, time), then the quoted
// text inside whatever they narrowed down, then the quotes anywhere.

type ImageMark = { left: number; top: number; width: number; height: number };
const imageMarks = ref<ImageMark[]>([]);
const audioQuote = ref('');
const audioRange = ref('');
let clearLocate: Array<() => void> = [];

function clearLocateMarks() {
  for (const clear of clearLocate) clear();
  clearLocate = [];
  imageMarks.value = [];
  audioQuote.value = '';
  audioRange.value = '';
}

let locateScheduled = false;
function scheduleLocate() {
  if (!props.locate || locateScheduled) return;
  locateScheduled = true;
  void nextTick(() => {
    locateScheduled = false;
    applyLocate();
  });
}

watch(
  () => props.locate?.token,
  () => {
    if (loadedForId && !loading.value) scheduleLocate();
  },
);

const NOT_FOUND: SourceLocateResult = { found: false, precise: false };

function findQuoteRange(root: Node | null | undefined, quotes: string[]): Range | null {
  if (!root) return null;
  const index = buildTextIndex(root);
  for (const quote of quotes) {
    const range = findTextRange(root, quote, index);
    if (range) return range;
  }
  return null;
}

function reveal(container: Element | null | undefined, target: Range | Element | null | undefined) {
  if (!container || !target) return;
  scrollRectIntoContainer(container, target.getBoundingClientRect());
}

function commitMarks(ranges: Range[], elements: Element[]) {
  if (ranges.length) clearLocate.push(highlightRanges(ranges));
  if (elements.length) clearLocate.push(highlightElements(elements));
}

/** Reveal the first quote found under `root`, scrolling `container`. */
function locateQuote(root: Element | null | undefined, container: Element | null | undefined, quotes: string[]): SourceLocateResult {
  const range = findQuoteRange(root, quotes);
  if (!range) return NOT_FOUND;
  commitMarks([range], []);
  reveal(container, range);
  return { found: true, precise: true };
}

/** Only exact evidence may narrow a structural source region. */
function evidenceQuotes(request: SourceLocateRequest): string[] {
  return request.scope ? [request.scope] : request.quotes;
}

function locateDocx(request: SourceLocateRequest): SourceLocateResult {
  const root = docxContainer.value;
  if (!root) return NOT_FOUND;
  const blocks = Array.from(root.querySelectorAll('section > article')).flatMap((article) =>
    Array.from(article.children).filter((c) => c.tagName === 'P' || c.tagName === 'TABLE'),
  );
  if (request.imageDigest) {
    const images = [...root.querySelectorAll('img')].filter(image => image.dataset.sourceImageDigest === request.imageDigest);
    if (images.length !== 1) return { ...NOT_FOUND, ...(images.length > 1 ? { reason: 'ambiguous' } : {}) };
    commitMarks([], images); reveal(root, images[0]);
    return { found: true, precise: false, granularity: 'block' };
  }
  if (request.imageContext) {
    const { before: beforeQuote, after: afterQuote } = request.imageContext;
    const before = beforeQuote ? findQuoteRange(root, [beforeQuote]) : null;
    const after = afterQuote ? findQuoteRange(root, [afterQuote]) : null;
    if ((beforeQuote && !before) || (afterQuote && !after) || (!before && !after)) return NOT_FOUND;
    const from = before?.cloneRange() || document.createRange();
    const to = after?.cloneRange() || document.createRange();
    if (before) from.collapse(false);
    else { from.selectNodeContents(root); from.collapse(true); }
    if (after) to.collapse(true);
    else { to.selectNodeContents(root); to.collapse(false); }
    // A chunk can end immediately after its image. In that case bound the
    // search by the next nonempty original paragraph, not the document end.
    for (const block of blocks) {
      if (!block.textContent?.trim()) continue;
      const range = document.createRange(); range.selectNodeContents(block);
      if (!after && range.compareBoundaryPoints(Range.START_TO_START, from) >= 0) { to.setStartBefore(block); to.collapse(true); break; }
      if (!before && range.compareBoundaryPoints(Range.END_TO_END, to) <= 0) { from.setStartAfter(block); from.collapse(true); }
    }
    const images = [...root.querySelectorAll('img')].filter(image => {
      const range = document.createRange(); range.selectNode(image);
      return range.compareBoundaryPoints(Range.START_TO_START, from) >= 0 &&
        range.compareBoundaryPoints(Range.END_TO_END, to) <= 0;
    });
    if (images.length !== 1) return NOT_FOUND;
    commitMarks([], images); reveal(root, images[0]);
    return { found: true, precise: false, granularity: 'block' };
  }
  const excerpt = request.quotes.length === 1 ? request.quotes[0] : '';
  if (excerpt && request.scope && excerpt !== request.scope && findInText(request.scope, excerpt)) {
    const range = findQuoteRange(root, [excerpt]);
    if (range) { commitMarks([range], []); reveal(root, range); return { found: true, precise: true }; }
  }
  const ranges: Range[] = [];
  let missed = false, partial = false, narrowed = false;
  for (const loc of request.locators.filter((l) => l.type === 'docx' && l.mapping === 'exact' && l.block)) {
    const el = blocks[(loc.block as number) - 1];
    const quote = sourceQuoteText(loc.quote || '');
    const sentence = request.sentence && findInText(quote, request.sentence) ? request.sentence : '';
    // Pagination may split Word paragraphs. Revalidate the complete quote
    // globally before accepting a shifted block, and reject duplicate matches.
    const region = quote ? findQuoteRange(el, [quote]) || findQuoteRange(root, [quote]) : null;
    if (!region) { missed = true; continue; }
    const range = sentence ? findQuoteRange(region.commonAncestorContainer.nodeType === Node.TEXT_NODE ? region.commonAncestorContainer.parentElement : region.commonAncestorContainer, [sentence]) : region;
    ranges.push(range || region);
    narrowed ||= !!sentence && !!range;
    partial ||= !!loc.partial;
  }
  if (!ranges.length) return locateQuote(root, root, evidenceQuotes(request));
  const complete = !missed && (!partial || narrowed || !!findQuoteRange(root, evidenceQuotes(request)));
  commitMarks(ranges, []);
  reveal(root, ranges[0]);
  return { found: true, precise: complete, ...(!complete ? { reason: 'partial' } : {}) };
}

function locatePptx(request: SourceLocateRequest): SourceLocateResult {
  const box = previewContent.value;
  if (!box) return NOT_FOUND;
  const slides = Array.from(box.querySelectorAll('.pptx-preview-slide-wrapper'));
  const locators = request.locators.filter((l) => l.type === 'slide' && l.mapping === 'exact' && !l.partial && l.slide);
  if (!locators.length) return locateQuote(box, box, evidenceQuotes(request));
  const ranges: Range[] = [], regions: Element[] = [];
  for (const loc of locators) {
    const slide = slides[(loc.slide as number) - 1];
    if (!slide) return NOT_FOUND;
    const own = slide.querySelector('.slide-wrapper') || slide;
    const range = loc.quote ? findQuoteRange(own, [loc.quote]) : null;
    if (range) ranges.push(range); else regions.push(slide);
  }
  commitMarks(ranges, regions);
  reveal(box, ranges[0] || regions[0]);
  return { found: true, precise: !regions.length, granularity: regions.length ? 'block' : 'text' };
}

/** Map sheet row numbers to table rows using the cell ids SheetJS emits. */
function sheetRows(table: Element): Map<number, Element> {
  const rows = new Map<number, Element>();
  for (const cell of Array.from(table.querySelectorAll('td[id]'))) {
    const match = /-[A-Z]+(\d+)$/.exec(cell.id);
    const tr = cell.closest('tr');
    if (match && tr && !rows.has(Number(match[1]))) rows.set(Number(match[1]), tr);
  }
  return rows;
}

function spreadsheetRowCells(row: Element): string[] {
  return Array.from(row.querySelectorAll('td, th'), (cell) =>
    Array.from(cell.childNodes, (node) =>
      node.nodeName.toLowerCase() === 'br' ? '\n' : node.textContent || '',
    ).join(''),
  );
}

function locateExcel(request: SourceLocateRequest): SourceLocateResult {
  const box = previewContent.value;
  if (!box) return NOT_FOUND;
  const locators = request.locators.filter((l) => l.type === 'sheet' && l.mapping === 'exact');
  const singleCsv = previewExt === 'csv' && excelSheetNames.length === 1;
  const targets: Element[] = [];
  const verified: SourceLocator[] = [];
  let missed = false;
  for (const loc of locators) {
    // CSV locators omit the sheet name. Only its single rendered sheet can
    // supply that identity; workbooks and explicit names still require a match.
    const byName = loc.sheet ? excelSheetNames.indexOf(loc.sheet) : singleCsv ? 0 : -1;
    if (byName < 0) {
      missed = true;
      continue;
    }
    const sheetIdx = byName;
    const table =
      box.querySelector(`#user-content-sheet-${sheetIdx}`) ||
      box.querySelector(`#sheet-${sheetIdx}`);
    if (!table) {
      missed = true;
      continue;
    }
    const rows = sheetRows(table);
    const sourceRows = [...rows]
      .filter(
        ([number]) =>
          number >= (loc.row_start || 0) && number <= (loc.row_end ?? loc.row_start ?? 0),
      )
      .map(([number, row]) => ({ number, cells: spreadsheetRowCells(row) }));
    const matched = matchSpreadsheetSourceRows(
      { ...loc, sheet: excelSheetNames[sheetIdx] },
      sourceRows,
      singleCsv,
      request.sourceMarkdown,
    );
    if (!matched.length) {
      missed = true;
      continue;
    }
    verified.push(loc);
    // Bound the number of marks, counting only rows covered by the quote.
    if (matched.length > 201) missed = true;
    for (const row of matched.slice(0, 201)) {
      const tr = rows.get(row.number);
      if (tr && !targets.includes(tr)) targets.push(tr);
    }
  }
  if (targets.length) {
    commitMarks([], targets);
    reveal(box, targets[0]);
    const complete = !missed && spreadsheetScopeCovered(request, verified);
    return {
      found: true,
      precise: false,
      granularity: 'block',
      ...(!complete ? { reason: 'partial' } : {}),
    };
  }
  // Known sheet mappings must not fall back to identical text in another
  // sheet. Historical citations without structural evidence still use text.
  return locators.length ? NOT_FOUND : locateQuote(box, box, evidenceQuotes(request));
}

function locateEpub(request: SourceLocateRequest): SourceLocateResult {
  const box = previewContent.value;
  if (!box) return NOT_FOUND;
  const locators = request.locators.filter((l) => l.type === 'section' && l.mapping === 'exact' && !l.partial && l.section);
  if (!locators.length) return locateQuote(box, box, evidenceQuotes(request));
  const ranges: Range[] = [], regions: Element[] = [];
  for (const loc of locators) {
    const section = box.querySelector(`[data-epub-section="${loc.section}"]`);
    if (!section) return NOT_FOUND;
    const range = loc.quote ? findQuoteRange(section, [loc.quote]) : null;
    if (range) ranges.push(range); else regions.push(section);
  }
  commitMarks(ranges, regions);
  reveal(box, ranges[0] || regions[0]);
  return { found: true, precise: !regions.length, granularity: regions.length ? 'block' : 'text' };
}

function locateText(request: SourceLocateRequest): SourceLocateResult {
  const box = previewContent.value;
  const code = box?.querySelector('code') || box;
  if (!box || !code) return NOT_FOUND;
  // Validate stored offsets against their full quote. A manual edit or a
  // pretty-printed JSON document must not reuse offsets from another version.
  const locators = request.locators.filter((l) => l.type === 'text' && !l.partial && (l.end || 0) > (l.start || 0));
  if (locators.length && previewType.value === 'text' && !shouldPrettyPrintJson(previewExt)) {
    const ranges = locators.map((l) => rangeForOffsets(code, l.start || 0, l.end || 0));
    if (ranges.every((r, i) => r && locators[i].quote && findInText(r.toString(), locators[i].quote!))) {
      commitMarks(ranges as Range[], []);
      reveal(box, ranges[0]);
      return { found: true, precise: true };
    }
  }
  return locateQuote(code, box, evidenceQuotes(request));
}

function locateMarkdown(request: SourceLocateRequest): SourceLocateResult {
  const box = previewContent.value;
  if (!box) return NOT_FOUND;
  const markdown = request.sourceMarkdown ?? request.scope ?? request.quotes[0] ?? '';
  // Locator quotes are original-file text; when the chunk's markdown does
  // not match the rendered original as a whole (prepended heading context,
  // duplicated page chrome), they anchor the citation directly.
  const locatorQuotes = [...new Set(request.locators.map((l) => l.quote).filter((q): q is string => !!q))].slice(0, 5);
  const match = findMarkdownSourceRange(box, markdown, request.sentence, locatorQuotes);
  if (!match) return NOT_FOUND;
  commitMarks(match.ranges || [match.range], []);
  reveal(box, match.range);
  return { found: true, precise: match.exact, ...(!match.exact ? { granularity: 'block' } : {}) };
}

function locateImage(request: SourceLocateRequest): SourceLocateResult {
  const boxes = request.locators
    .filter((l) => l.type === 'pdf' && l.mapping === 'exact' && !l.partial && (l.page || 1) === 1 && l.bbox?.length === 4)
    .map((l) => {
      const [x0, y0, x1, y1] = l.bbox as number[];
      return { left: x0, top: y0, width: x1 - x0, height: y1 - y0 };
    });
  imageMarks.value = boxes;
  // Without regions the whole image is the cited source.
  return { found: true, precise: false, granularity: 'block' };
}

function formatClock(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000));
  const m = Math.floor(total / 60);
  const s = total % 60;
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

function locateAudio(request: SourceLocateRequest): SourceLocateResult {
  const audio = previewContent.value as HTMLAudioElement | null;
  const loc = request.locators.find((l) => l.type === 'time' && (l.end_ms || 0) > (l.start_ms || 0));
  if (!audio || !loc) return NOT_FOUND;
  // Seek only; playback stays the reader's choice.
  const seek = () => {
    audio.currentTime = (loc.start_ms || 0) / 1000;
  };
  if (audio.readyState >= 1) {
    seek();
  } else {
    // A newer locate clears this, so an older citation cannot win the seek.
    audio.addEventListener('loadedmetadata', seek, { once: true });
    clearLocate.push(() => audio.removeEventListener('loadedmetadata', seek));
  }
  audioRange.value = `${formatClock(loc.start_ms || 0)} – ${formatClock(loc.end_ms || 0)}`;
  audioQuote.value = loc.quote || '';
  return { found: true, precise: true };
}

function applyLocate() {
  const request = props.locate;
  clearLocateMarks();
  // The pdf.js viewer locates on its own and reports through @located.
  if (!request || previewType.value === 'pdf') return;
  if (request.unavailable) { emit('located', { ...NOT_FOUND, reason: 'unavailable' }); return; }
  let result = NOT_FOUND;
  try {
    switch (previewType.value) {
      case 'docx': result = locateDocx(request); break;
      case 'pptx': result = locatePptx(request); break;
      case 'excel': result = locateExcel(request); break;
      case 'epub': result = locateEpub(request); break;
      case 'text': result = locateText(request); break;
      // HTML chunks carry converter markdown; findMarkdownSourceRange renders
      // that markdown to bridge into the rendered original page's text, so
      // heading hashes and GFM pipes never block the match.
      case 'html':
      case 'markdown': result = locateMarkdown(request); break;
      case 'image': result = locateImage(request); break;
      case 'audio': result = locateAudio(request); break;
    }
  } catch (err) {
    console.warn('Locating the citation failed:', err);
  }
  emit('located', result);
}

watch(
  () => props.knowledgeBaseId,
  (kbId) => {
    if (!kbId?.trim() || previewType.value !== 'markdown' || !props.active || !previewContent.value) return;
    const sourceKey = getPreviewSourceKey();
    if (!sourceKey || loadedForId !== sourceKey) return;
    void hydratePreviewMarkdownImages(sourceKey, markdownImageGeneration);
  },
);

watch(
  () => [
    props.active,
    props.knowledgeId,
    props.sessionId,
    props.attachmentId,
    props.messageId,
    props.artifactIndex,
    props.embed?.channelId,
    props.embed?.token,
    props.embed?.sessionSig,
    props.embed?.visitorId,
    props.sourceBlob,
    props.fileName,
    props.fileType,
  ],
  ([active]) => {
    if (active && getPreviewSourceKey()) {
      loadPreview();
    }
  },
  { immediate: true }
);

onUnmounted(() => {
  cleanup();
});
</script>

<template>
  <div ref="previewRoot" tabindex="-1" :aria-label="fileName" class="document-preview" :class="{ 'is-fullscreen': isFullscreen, 'fill-height': fillHeight }">
    <!-- Toolbar -->
    <Teleport :to="toolbarTarget || 'body'" :disabled="isFullscreen || !toolbarTarget">
      <div class="preview-toolbar" :class="{ 'is-inline': toolbarTarget && !isFullscreen }" v-if="isFullscreen || (!loading && !error && previewType !== 'unsupported')">
        <span v-if="isFullscreen" class="preview-toolbar-title" :title="fileName">{{ fileName }}</span>
        <div class="preview-toolbar-actions">
          <t-button
            v-if="previewType === 'html'"
            theme="default" variant="text" size="small" shape="square"
            :title="htmlViewMode === 'render' ? $t('preview.htmlSource') : $t('preview.htmlRendered')"
            :aria-label="htmlViewMode === 'render' ? $t('preview.htmlSource') : $t('preview.htmlRendered')"
            @click="htmlViewMode = htmlViewMode === 'render' ? 'source' : 'render'"
          >
            <template #icon><t-icon :name="htmlViewMode === 'render' ? 'code' : 'browse'" /></template>
          </t-button>
          <t-button theme="default" variant="text" size="small" shape="square" :aria-pressed="isFullscreen"
            :title="isFullscreen ? $t('preview.exitFullscreen') : $t('preview.fullscreen')"
            :aria-label="isFullscreen ? $t('preview.exitFullscreen') : $t('preview.fullscreen')"
            @click="toggleFullscreen">
            <template #icon><t-icon :name="isFullscreen ? 'fullscreen-exit' : 'fullscreen'" /></template>
          </t-button>
        </div>
      </div>
    </Teleport>

    <!-- Loading -->
    <div v-if="loading" class="preview-loading">
      <t-loading size="medium" />
      <span class="loading-text">{{ $t('preview.loading') }}</span>
    </div>

    <!-- Error -->
    <div v-else-if="error" class="preview-error">
      <t-icon name="error-circle" size="48px" />
      <p>{{ error }}</p>
      <t-button theme="primary" size="small" @click="loadedForId = ''; loadPreview()">
        {{ $t('preview.retry') }}
      </t-button>
    </div>

    <!-- Unsupported -->
    <div v-else-if="previewType === 'unsupported'" class="preview-unsupported">
      <t-icon name="file-unknown" size="48px" />
      <p>{{ $t('preview.unsupported') }}</p>
      <p class="unsupported-hint">{{ $t('preview.unsupportedHint') }}</p>
    </div>

    <!-- PDF -->
    <div v-else-if="previewType === 'pdf' && pdfData" class="preview-pdf preview-pdf--source">
      <PdfSourceViewer :data="pdfData" :file-name="fileName" :locate="locate" @located="(r) => emit('located', r)" />
    </div>
    <div v-else-if="previewType === 'pdf' && blobUrl" class="preview-pdf">
      <iframe ref="previewContent" tabindex="0" :title="fileName" :src="blobUrl" class="pdf-iframe" @load="onPreviewFrameLoad" />
    </div>

    <!-- HTML: artifacts render in a unique-origin iframe; other sources stay as source. -->
    <div v-else-if="previewType === 'html'" class="preview-html">
      <iframe
        v-if="allowsHtmlScriptPreview() && htmlViewMode === 'render' && blobUrl"
        ref="previewContent"
        tabindex="0"
        :title="fileName"
        :src="blobUrl"
        class="html-iframe"
        sandbox="allow-scripts"
        referrerpolicy="no-referrer"
        @load="onPreviewFrameLoad"
      />
      <div
        v-else-if="htmlViewMode === 'render' && htmlDocHtml"
        ref="previewContent"
        tabindex="0"
        :aria-label="fileName"
        class="html-doc-preview"
        v-html="htmlDocHtml"
      ></div>
      <pre v-else ref="previewContent" tabindex="0" :aria-label="fileName" class="code-preview"><code class="hljs" v-html="highlightedCode"></code></pre>
    </div>

    <!-- Image -->
    <div v-else-if="previewType === 'image' && blobUrl" ref="previewContent" tabindex="0" :aria-label="fileName" class="preview-image">
      <div class="image-wrapper">
        <div class="image-frame">
          <img :src="blobUrl" :alt="fileName" @load="onImageLoad" />
          <div
            v-for="(mark, i) in imageMarks"
            :key="i"
            class="image-locate-mark"
            aria-hidden="true"
            :style="{ left: `${mark.left * 100}%`, top: `${mark.top * 100}%`, width: `${mark.width * 100}%`, height: `${mark.height * 100}%` }"
          />
        </div>
        <div v-if="imageNaturalWidth" class="image-info">
          {{ imageNaturalWidth }} × {{ imageNaturalHeight }} px
        </div>
      </div>
    </div>

    <!-- DOCX -->
    <div v-else-if="previewType === 'docx'" class="preview-docx">
      <div ref="docxContainer" tabindex="0" :aria-label="fileName" class="docx-container" />
    </div>

    <!-- PPTX -->
    <div v-else-if="previewType === 'pptx' && pptxData" ref="previewContent" tabindex="0" :aria-label="fileName" class="preview-pptx">
      <vue-office-pptx :key="loadedForId" :src="pptxData" @rendered="onPptxRendered" @error="(e: any) => { error = e?.message || $t('preview.loadFailed'); }" />
    </div>

    <!-- Excel -->
    <div v-else-if="previewType === 'excel' && excelHtml" class="preview-excel">
      <div ref="previewContent" tabindex="0" :aria-label="fileName" class="excel-container" v-html="excelHtml" />
    </div>

    <!-- EPUB -->
    <div v-else-if="previewType === 'epub' && epubHtml" ref="previewContent" tabindex="0" :aria-label="fileName" class="preview-markdown preview-epub">
      <div class="markdown-body" v-html="epubHtml" />
    </div>

    <!-- Markdown -->
    <div v-else-if="previewType === 'markdown' && markdownHtml" ref="previewContent" tabindex="0" :aria-label="fileName" class="preview-markdown">
      <div ref="markdownBody" class="markdown-body" v-html="markdownHtml" />
    </div>

    <!-- Text / Code -->
    <div v-else-if="previewType === 'text' && highlightedCode" class="preview-text">
      <pre ref="previewContent" tabindex="0" :aria-label="fileName" class="code-preview"><code class="hljs" v-html="highlightedCode"></code></pre>
    </div>

    <!-- Mermaid -->
    <MermaidFilePreview class="preview-mermaid" v-else-if="previewType === 'mermaid' && mermaidSource !== null && active"
      :key="mermaidSource" :before-open="exitPreviewFullscreen" :source="mermaidSource" :title="fileName" @fallback="mermaidFallback" />

    <!-- Audio -->
    <div v-else-if="previewType === 'audio' && blobUrl" class="preview-audio">
      <div class="audio-wrapper">
        <t-icon name="sound" size="48px" />
        <p class="audio-filename">{{ fileName }}</p>
        <audio ref="previewContent" controls :src="blobUrl" class="audio-element">
          {{ $t('preview.audioNotSupported') }}
        </audio>
        <div v-if="audioRange" class="audio-locate">
          <span class="audio-locate__time">{{ audioRange }}</span>
          <p v-if="audioQuote" class="audio-locate__quote">{{ audioQuote }}</p>
        </div>
      </div>
    </div>

    <!-- Video -->
    <div v-else-if="previewType === 'video' && blobUrl" class="preview-video">
      <video ref="previewContent" controls playsinline :src="blobUrl" class="video-element">
        {{ $t('preview.videoNotSupported') }}
      </video>
    </div>
  </div>
</template>

<style scoped lang="less">
// ── Design tokens ──
@border-color: var(--td-component-stroke);
@border-radius: var(--app-radius-sm);
@bg-white: var(--td-bg-color-container);
@bg-subtle: var(--td-bg-color-container);
@bg-muted: var(--td-bg-color-secondarycontainer);
@text-primary: var(--td-text-color-primary);
@text-secondary: var(--td-text-color-secondary);
@text-tertiary: var(--td-text-color-placeholder);
@text-disabled: var(--td-text-color-disabled);
@accent: var(--td-brand-color);
@accent-hover: var(--td-brand-color-active);
@accent-bg: var(--td-success-color-light);
@accent-bg-hover: var(--td-success-color-light);
@error-color: var(--td-error-color);
@table-border: var(--td-component-stroke);
@preview-max-h: calc(100vh - 200px);
// Note: <html> carries a `zoom` multiplier for font-size control, so 100vh
// is evaluated against the unscaled viewport and the resulting max-height
// may exceed the real viewport by the zoom factor (≤12.5% at "large").
// That produces an extra bit of scroll inside the non-fullscreen preview,
// which is acceptable for document reading. Not worth the complexity of
// inverse-scaling here.
@transition: all var(--app-motion-base) ease;

// ── Shared container mixin ──
.preview-container() {
  border: 1px solid @border-color;
  border-radius: @border-radius;
  overflow: auto;
  max-height: @preview-max-h;
  background: @bg-white;
}

.document-preview {
  min-height: 200px;
  position: relative;

  &.fill-height,
  &.is-fullscreen {
    height: 100%;
    min-height: 0;
    display: flex;
    flex-direction: column;

    .preview-pdf,
    .preview-pptx,
    .preview-docx,
    .preview-image,
    .preview-excel,
    .preview-markdown,
    .preview-text,
    .preview-html,
    .preview-mermaid,
    .preview-audio,
    .preview-video,
    .preview-loading,
    .preview-error,
    .preview-unsupported {
      flex: 1;
      min-height: 0;
      max-height: none;
    }

    .preview-pdf {
      height: auto;
      min-height: 0;
    }

    .preview-pptx {
      overflow: auto;
    }

    .preview-docx,
    .preview-excel,
    .preview-text {
      display: flex;
      flex-direction: column;

      .docx-container,
      .excel-container,
      .code-preview {
        flex: 1;
        min-height: 0;
        max-height: none;
        height: auto;
      }
    }

    .preview-image .image-wrapper img {
      max-height: 100%;
    }

    .preview-excel .excel-container,
    .preview-markdown,
    .preview-text .code-preview,
    .preview-html .code-preview {
      max-height: none;
    }

    .preview-html .html-iframe {
      height: 100%;
    }

    .preview-html {
      height: auto;
      min-height: 0;
    }
  }
}

.is-fullscreen {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  z-index: 2001;
  background: var(--td-bg-color-container);
  padding: 0;
  overflow: hidden;

  .preview-toolbar {
    padding: 12px 16px;
    margin-bottom: 0;
  }

  .preview-pptx {
    height: auto;
    min-height: 0;
    overflow: auto;
    border: none;

    :deep(.pptx-preview-wrapper) {
      height: auto !important;
      overflow-y: visible !important;
    }
  }

  .preview-image {
    display: flex;
    justify-content: center;
    align-items: center;
  }
}

.preview-toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-shrink: 0;
  min-width: 0;
  padding: 8px 0;
  margin-bottom: 8px;
  border-bottom: 1px solid @border-color;
  background: @bg-white;
}

.preview-toolbar-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: @text-primary;
  font-size: var(--app-text-base);
  font-weight: 500;
}

.preview-toolbar.is-inline {
  padding: 0;
  margin: 0;
  border: 0;
  background: transparent;
}

.preview-toolbar-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
  margin-left: auto;

  :deep(.t-button) {
    flex-shrink: 0;
    width: 30px;
    height: 30px;
    border-radius: 7px;
    color: @text-secondary;
  }

  :deep(.t-button__icon) {
    margin: 0;
    font-size: var(--app-text-xl);
  }
}

// ── States ──
.preview-loading {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 60px 20px;
  gap: 16px;
  .loading-text { color: @text-tertiary; font-size: var(--app-text-base); }
}

.preview-error {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 60px 20px;
  gap: 12px;
  color: @error-color;
  p { margin: 0; font-size: var(--app-text-base); color: @text-secondary; }
}

.preview-unsupported {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 60px 20px;
  gap: 12px;
  color: @text-disabled;
  p { margin: 0; font-size: var(--app-text-base); color: @text-secondary; }
  .unsupported-hint { font-size: var(--app-text-sm); color: @text-tertiary; }
}

// ── PDF ──
.preview-pdf {
  width: 100%;
  height: @preview-max-h;
  min-height: 500px;
  .pdf-iframe {
    width: 100%;
    height: 100%;
    border: none;
    border-radius: @border-radius;
  }
}

// ── HTML ──
.preview-html {
  width: 100%;
  height: @preview-max-h;
  min-height: 420px;
  display: flex;
  flex-direction: column;
  .html-doc-preview {
    .preview-container();
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 20px 24px;
    :deep(h1) { font-size: 1.5em; margin: 0.6em 0 0.4em; }
    :deep(h2) { font-size: 1.3em; margin: 0.6em 0 0.4em; }
    :deep(h3) { font-size: 1.12em; margin: 0.6em 0 0.35em; }
    :deep(p) { margin: 0.45em 0; line-height: 1.75; }
    :deep(table) { border-collapse: collapse; margin: 0.6em 0; }
    :deep(th), :deep(td) { border: 1px solid @border-color; padding: 4px 10px; }
    :deep(ul), :deep(ol) { padding-left: 1.6em; margin: 0.4em 0; }
    :deep(img) { max-width: 100%; }
  }
  .html-iframe {
    flex: 1;
    width: 100%;
    min-height: 0;
    border: 1px solid @border-color;
    border-radius: @border-radius;
    background: @bg-white;
  }
  .code-preview {
    .preview-container();
    flex: 1;
    min-height: 0;
    margin: 0;
    padding: 16px;
    background: @bg-subtle;
    font-size: var(--app-text-md);
    line-height: 1.6;
    code {
      white-space: pre;
      word-wrap: normal;
      display: block;
      background: transparent;
    }
  }
}

// ── PDF (pdf.js, source mode) ──
.preview-pdf--source {
  height: @preview-max-h;
  border: 1px solid @border-color;
  border-radius: @border-radius;
  overflow: hidden;
}

// ── Image ──
.image-frame {
  position: relative;
  display: inline-block;
  line-height: 0;
}

.image-locate-mark {
  position: absolute;
  pointer-events: none;
  border-radius: var(--app-radius-xs);
  background: var(--app-source-highlight-soft-bg);
  outline: 1px solid var(--app-source-highlight-border);
}

.preview-image {
  overflow: auto;
  display: flex;
  justify-content: center;
  padding: 20px 0;
  .image-wrapper {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    img {
      max-width: 100%;
      max-height: calc(100vh - 280px);
      border-radius: @border-radius;
      box-shadow: 0 2px 12px color-mix(in srgb, var(--td-brand-color) 8%, transparent);
      object-fit: contain;
    }
    .image-info { font-size: var(--app-text-sm); color: @text-tertiary; }
  }
}

// ── Markdown ──
.preview-markdown {
  .preview-container();
  padding: 20px 24px;
}

// ── DOCX ──
.preview-docx {
  .docx-container { .preview-container(); }
}

// ── PPTX ──
.preview-pptx {
  max-height: @preview-max-h;
  min-height: 500px;
  border: 1px solid @border-color;
  border-radius: @border-radius;
  overflow: auto;
  background: @bg-subtle;

  :deep(.pptx-preview-wrapper) {
    height: auto !important;
    overflow-y: visible !important;
  }
}

// ── Excel ──
.preview-excel {
  .excel-container { .preview-container(); }
}

// ── Text / Code ──
.preview-text {
  .code-preview {
    .preview-container();
    margin: 0;
    padding: 16px;
    background: @bg-subtle;
    font-size: var(--app-text-md);
    line-height: 1.6;
    code {
      white-space: pre;
      word-wrap: normal;
      display: block;
      background: transparent;
    }
  }
}

// ── Audio ──
.preview-audio {
  display: flex;
  justify-content: center;
  padding: 40px 20px;
  .audio-wrapper {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 16px;
    color: @text-secondary;
    .audio-filename { font-size: var(--app-text-base); color: @text-primary; margin: 0; }
    .audio-element { width: 100%; max-width: 480px; }
  }
  .audio-locate {
    width: 100%;
    max-width: 480px;
    padding: 10px 12px;
    border-radius: @border-radius;
    background: var(--app-source-highlight-soft-bg);
    color: @text-primary;
    &__time {
      font-size: var(--app-text-sm);
      font-variant-numeric: tabular-nums;
      color: @text-secondary;
    }
    &__quote {
      margin: 4px 0 0;
      font-size: var(--app-text-md);
      line-height: 1.6;
    }
  }
}

// ── Video ──
.preview-video {
  display: flex;
  justify-content: center;
  align-items: center;
  padding: 16px;
  min-height: 280px;
  .video-element {
    width: 100%;
    max-height: calc(100vh - 240px);
    border-radius: @border-radius;
    background: #000;
  }
}

// ── Deep styles (v-html / third-party components) ──

// Shared table mixin for v-html content
.preview-table(@header-bg: @accent-bg; @hover-bg: @accent-bg) {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-md);
  th, td {
    border: 1px solid @table-border;
    padding: 6px 12px;
    text-align: left;
  }
  th {
    background: @header-bg;
    font-weight: 600;
    color: @text-primary;
  }
  tr:hover td {
    background: @hover-bg;
    transition: @transition;
  }
}

:deep(.markdown-body) {
  font-size: var(--app-text-base);
  line-height: 1.75;
  color: @text-primary;
  word-break: break-word;
  // 正文窄栏：全屏 / 宽抽屉下限制行宽，避免中文长行难以阅读。
  max-width: 680px;
  margin-inline: auto;

  h1, h2, h3, h4, h5, h6 {
    margin-top: 20px;
    margin-bottom: 10px;
    font-weight: 600;
    line-height: 1.4;
  }
  h1:first-child,
  h2:first-child,
  h3:first-child,
  h4:first-child,
  h5:first-child,
  h6:first-child { margin-top: 0; }
  // 标题层级：旧规则里 h4~h6 没有字号，会退回正文字号（14px），和 h3 的
  // 17px 几乎看不出差别；这里补齐 24 / 20 / 18 / 16 / 15 / 14 的完整层级。
  h1 { font-size: var(--app-text-4xl); border-bottom: 1px solid @border-color; padding-bottom: 8px; }
  h2 { font-size: var(--app-text-3xl); border-bottom: 1px solid @border-color; padding-bottom: 6px; }
  h3 { font-size: var(--app-text-2xl); }
  h4 { font-size: var(--app-text-xl); margin-top: 16px; margin-bottom: 8px; }
  h5 { font-size: var(--app-text-lg); margin-top: 14px; margin-bottom: 6px; }
  h6 { font-size: var(--app-text-base); margin-top: 12px; margin-bottom: 6px; }

  p { margin: 10px 0; }
  p:last-child { margin-bottom: 0; }
  blockquote {
    margin: 14px 0;
    padding: 10px 16px;
    border-left: 4px solid @border-color;
    background: @bg-subtle;
    color: var(--td-text-color-secondary);
  }
  blockquote > :first-child { margin-top: 0; }
  blockquote > :last-child { margin-bottom: 0; }
  ul, ol { padding-left: 28px; margin: 10px 0; }
  li { margin: 4px 0; line-height: 1.75; }
  li > ul, li > ol { margin: 4px 0; padding-left: 24px; }
  li > p { margin: 4px 0; }
  ul li:has(> .task-checkbox) { list-style: none; }
  .task-checkbox {
    display: inline-block;
    width: 14px;
    height: 14px;
    margin-right: 6px;
    border: 1px solid @border-color;
    border-radius: var(--app-radius-xs);
    vertical-align: -2px;
    position: relative;
    &.checked {
      background: @accent;
      border-color: @accent;
      &::after {
        content: '';
        position: absolute;
        left: 4px;
        top: 1px;
        width: 4px;
        height: 8px;
        border: solid #fff;
        border-width: 0 2px 2px 0;
        transform: rotate(45deg);
      }
    }
  }

  table {
    .preview-table(@bg-muted; var(--td-bg-color-container-hover));
    margin: 12px 0;
  }

  pre {
    margin: 12px 0;
    padding: 14px;
    background: @bg-subtle;
    border-radius: @border-radius;
    overflow: auto;
    font-size: var(--app-text-md);
    line-height: 1.5;
    code { background: transparent; padding: 0; }
  }
  code {
    background: var(--td-bg-color-secondarycontainer);
    padding: 1px 5px;
    border-radius: var(--app-radius-xs);
    font-size: 0.92em;
  }
  img { max-width: 100%; border-radius: var(--app-radius-xs); }
  .markdown-mermaid-diagram {
    display: block;
    height: auto;
    margin: 12px auto;
  }
  hr { border: none; border-top: 1px solid @border-color; margin: 20px 0; }
  a { color: @accent; text-decoration: none; &:hover { color: @accent-hover; text-decoration: underline; } }
  strong { font-weight: 600; }
}

:deep(.docx-preview-wrapper) {
  padding: 20px;
  max-width: 100%;
  width: 100%;
  box-sizing: border-box;
  overflow-x: auto; // 如果内容过宽，允许水平滚动而不是溢出
  
  // 约束所有子元素的宽度
  * {
    max-width: 100%;
    box-sizing: border-box;
  }
  
  // 特别处理表格
  table {
    width: 100%;
    table-layout: auto;
    word-wrap: break-word;
  }
  
  // 处理图片
  img {
    max-width: 100%;
    height: auto;
  }
  
  // 处理可能的固定宽度元素
  [style*="width"] {
    max-width: 100% !important;
  }
}

:deep(.vue-office-pptx) {
  width: 100%;
  min-height: 100%;
}

:deep(.vue-office-pptx-main) {
  width: 100%;
  min-height: 100%;
}

:deep(.excel-sheet) {
  padding: 0;
  .excel-sheet-name {
    position: sticky;
    top: 0;
    background: @accent-bg;
    padding: 8px 16px;
    font-weight: 600;
    font-size: var(--app-text-md);
    color: @text-primary;
    border-bottom: 1px solid @border-color;
    z-index: 1;
  }
  table {
    .preview-table();
    th, td {
      white-space: nowrap;
      max-width: 300px;
      overflow: hidden;
      text-overflow: ellipsis;
    }
  }
}
</style>

<!-- highlight.js github.css is a light theme imported globally; its token
     colors (notably the base #24292e) become unreadable on the dark
     container background used in dark mode. Remap the palette to the
     github-dark colors when dark mode is active. Non-scoped on purpose so
     it covers every hljs block (txt/code preview, markdown code fences). -->
<style lang="less">
html[theme-mode="dark"] {
  .hljs {
    color: #c9d1d9;
    background: transparent;
  }
  .hljs-doctag,
  .hljs-keyword,
  .hljs-meta .hljs-keyword,
  .hljs-template-tag,
  .hljs-template-variable,
  .hljs-type,
  .hljs-variable.language_ {
    color: #ff7b72;
  }
  .hljs-title,
  .hljs-title.class_,
  .hljs-title.class_.inherited__,
  .hljs-title.function_ {
    color: #d2a8ff;
  }
  .hljs-attr,
  .hljs-attribute,
  .hljs-literal,
  .hljs-meta,
  .hljs-number,
  .hljs-operator,
  .hljs-variable,
  .hljs-selector-attr,
  .hljs-selector-class,
  .hljs-selector-id {
    color: #79c0ff;
  }
  .hljs-regexp,
  .hljs-string,
  .hljs-meta .hljs-string {
    color: #a5d6ff;
  }
  .hljs-built_in,
  .hljs-symbol {
    color: #ffa657;
  }
  .hljs-comment,
  .hljs-code,
  .hljs-formula {
    color: #8b949e;
  }
  .hljs-name,
  .hljs-quote,
  .hljs-selector-tag,
  .hljs-selector-pseudo {
    color: #7ee787;
  }
  .hljs-subst {
    color: #c9d1d9;
  }
  .hljs-section {
    color: #1f6feb;
    font-weight: bold;
  }
  .hljs-bullet {
    color: #f2cc60;
  }
  .hljs-emphasis {
    color: #c9d1d9;
    font-style: italic;
  }
  .hljs-strong {
    color: #c9d1d9;
    font-weight: bold;
  }
  .hljs-addition {
    color: #aff5b4;
    background-color: #033a16;
  }
  .hljs-deletion {
    color: #ffdcd7;
    background-color: #67060c;
  }
}
</style>

<style lang="less">
/* Citation highlights live outside the scoped block: they apply to DOM that
   third-party renderers (docx-preview, pptx-preview, SheetJS) create. */
::highlight(source-locate) {
  background-color: var(--app-source-highlight-bg);
}

mark.source-locate-mark {
  background-color: var(--app-source-highlight-bg);
  color: inherit;
  border-radius: var(--app-radius-xs);
  box-decoration-break: clone;
  -webkit-box-decoration-break: clone;
}

.source-locate-block {
  background-color: var(--app-source-highlight-soft-bg) !important;
  box-shadow: inset 3px 0 var(--app-source-highlight-border);
}

/* Cell backgrounds can obscure a row's marker. Paint each cell once and
   keep the accent on the leading edge, without boxing every table row. */
tr.source-locate-block {
  background-color: transparent !important;
  box-shadow: none;
}

tr.source-locate-block > td {
  background-color: var(--app-source-highlight-soft-bg) !important;
}

tr.source-locate-block > td:first-child {
  box-shadow: inset 3px 0 var(--app-source-highlight-border);
}

img.source-locate-block {
  outline: 1px solid var(--app-source-highlight-border);
  outline-offset: 2px;
}
</style>
