import { mermaidConfig } from './mermaidConfig'
import type { Tokens } from 'marked'
import { highlightCode } from '@/utils/highlight'
import { openMermaidFullscreen } from '@/utils/mermaidViewer.ts'
import {
  buildCodeBlockHtml,
  buildMermaidBlockHtml,
  attachMarkdownEnhancementListeners,
  highlightCodeBlocksInContainer,
  syncMermaidExpandButtons,
} from '@/utils/markdownEnhancements'

let mermaidMod: typeof import('mermaid') | null = null
let mermaidLoadPromise: Promise<typeof import('mermaid')> | null = null
let mermaidInitialized = false
let initPromise: Promise<typeof import('mermaid')['default']> | null = null

async function getMermaid() {
  if (mermaidMod) {
    return mermaidMod.default
  }
  if (!mermaidLoadPromise) {
    mermaidLoadPromise = import('mermaid')
      .then((mod) => {
        mermaidMod = mod
        return mod
      })
      .catch((err) => {
        mermaidLoadPromise = null
        throw err
      })
  }
  const mod = await mermaidLoadPromise
  return mod.default
}

export async function getInitializedMermaid() {
  if (mermaidInitialized && mermaidMod) {
    return mermaidMod.default
  }
  if (!initPromise) {
    initPromise = (async () => {
      const mermaid = await getMermaid()
      if (!mermaidInitialized) {
        mermaid.initialize({
          ...mermaidConfig(document.documentElement.getAttribute('theme-mode') === 'dark'),
        } as Parameters<typeof mermaid.initialize>[0])
        mermaidInitialized = true
      }
      return mermaid
    })().catch((err) => {
      initPromise = null
      throw err
    })
  }
  return initPromise
}

export const ensureMermaidInitialized = () => {
  void getInitializedMermaid().catch((err) => {
    console.warn('Mermaid lazy initialization failed:', err)
  })
}

let mermaidCount = 0

export const createMermaidCodeRenderer = (idPrefix: string) => {
  return ({ text, lang }: Tokens.Code) => {
    const { html: highlighted, language: highlightLang } = highlightCode(text, lang)
    if (lang === 'mermaid') {
      const id = `${idPrefix}-${++mermaidCount}`
      const inner = `<code class="hljs language-${highlightLang}">${highlighted}</code>`
      return buildMermaidBlockHtml(inner, `id="${id}" data-mermaid="false"`)
    }
    return buildCodeBlockHtml(lang || highlightLang, highlighted, highlightLang)
  }
}

export const renderMermaidToSvg = async (code: string, id?: string): Promise<string | null> => {
  if (!code.trim()) return null
  try {
    const mermaid = await getInitializedMermaid()
    await mermaid.parse(code)
    // Mermaid reuses the render id as the SVG root id. Always mint a fresh
    // one so a later render cannot collide with an SVG already in the DOM.
    const renderId = `${id || 'mermaid'}-${++mermaidCount}`
    const { svg } = await mermaid.render(renderId, code)
    return svg
  } catch (e) {
    console.error('Mermaid rendering error:', e)
    return null
  }
}

function mermaidSourceFromElement(el: HTMLElement): string {
  const codeEl = el.querySelector('code')
  return (codeEl?.textContent ?? el.textContent ?? '').trim()
}

export async function appendMermaidSvgCache(
  codes: string[],
  cache: readonly string[],
  idPrefix: string,
): Promise<string[]> {
  const next = cache.slice()
  while (next.length < codes.length) {
    const i = next.length
    const svg = await renderMermaidToSvg(codes[i], `${idPrefix}-${i}`)
    next.push(svg || '')
  }
  return next
}

export interface MermaidContainerOptions {
  /** Polled between async steps; returning true aborts without touching the DOM further. */
  isCancelled?: () => boolean
}

export const renderMermaidInContainer = async (
  rootElement: HTMLElement | null | undefined,
  options?: MermaidContainerOptions,
) => {
  if (!rootElement) return

  const mermaidElements = rootElement.querySelectorAll<HTMLElement>(
    'pre[data-mermaid="false"], .chat-mermaid-block__canvas[data-mermaid="false"]',
  )
  if (mermaidElements.length === 0) return

  const mermaid = await getInitializedMermaid()
  if (options?.isCancelled?.()) return
  for (const el of mermaidElements) {
    if (options?.isCancelled?.()) return
    try {
      if (el.querySelector('svg')) {
        el.setAttribute('data-mermaid', 'true')
        continue
      }
      const code = mermaidSourceFromElement(el)
      if (!code) continue
      await mermaid.parse(code)
      if (options?.isCancelled?.()) return
      const renderId = `mermaid-render-${++mermaidCount}`
      const { svg } = await mermaid.render(renderId, code)
      if (options?.isCancelled?.()) return
      el.classList.add('mermaid')
      el.innerHTML = svg
      el.setAttribute('data-mermaid', 'true')
    } catch (e) {
      console.error('Mermaid rendering error:', e)
      continue
    }
  }
}

export async function enhanceMarkdownContainer(
  rootElement: HTMLElement | null | undefined,
  options?: MermaidContainerOptions,
): Promise<void> {
  if (!rootElement) return
  attachMarkdownEnhancementListeners(rootElement)
  highlightCodeBlocksInContainer(rootElement)
  await renderMermaidInContainer(rootElement, options)
  if (options?.isCancelled?.()) return
  syncMermaidExpandButtons(rootElement)
}
