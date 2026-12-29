import { createI18n } from 'vue-i18n'
import { seedEmbedLocaleMessages, syncEmbedSharedLocale } from './index.ts'
import { pluralRules } from './pluralizationRules.ts'

export const SUPPORTED_LOCALES = [
  'zh-CN',
  'zh-TW',
  'en-US',
  'ko-KR',
  'ja-JP',
  'ru-RU',
] as const

export type EmbedLocale = (typeof SUPPORTED_LOCALES)[number]

export const EMBED_LOCALE_STORAGE_KEY = 'weknora-embed-locale'

type EmbedLocaleModule = { default: Record<string, unknown> }

const EMBED_LOCALE_LOADERS: Record<EmbedLocale, () => Promise<EmbedLocaleModule>> = {
  'zh-CN': () => import('./locales/embed/zh-CN.ts'),
  'zh-TW': () => import('./locales/embed/zh-TW.ts'),
  'en-US': () => import('./locales/embed/en-US.ts'),
  'ko-KR': () => import('./locales/embed/ko-KR.ts'),
  'ja-JP': () => import('./locales/embed/ja-JP.ts'),
  'ru-RU': () => import('./locales/embed/ru-RU.ts'),
}

export function normalizeEmbedLocale(raw?: string | null): EmbedLocale {
  const value = (raw || '').trim()
  if ((SUPPORTED_LOCALES as readonly string[]).includes(value)) {
    return value as EmbedLocale
  }
  const lower = value.toLowerCase()
  if (
    lower === 'zh-tw' ||
    lower === 'zh-hk' ||
    lower === 'zh-mo' ||
    lower.startsWith('zh-hant')
  ) {
    return 'zh-TW'
  }
  if (lower.startsWith('zh')) return 'zh-CN'
  if (lower.startsWith('en')) return 'en-US'
  if (lower.startsWith('ko')) return 'ko-KR'
  if (lower.startsWith('ja')) return 'ja-JP'
  if (lower.startsWith('ru')) return 'ru-RU'
  return 'zh-CN'
}

export function readEmbedLocaleFromUrl(): string {
  if (typeof window === 'undefined') return ''
  return new URLSearchParams(window.location.search).get('locale')?.trim() || ''
}

function resolveBrowserEmbedLocale(): EmbedLocale {
  const nav = typeof navigator !== 'undefined' ? navigator.language : ''
  return nav ? normalizeEmbedLocale(nav) : 'zh-CN'
}

function resolveInitialEmbedLocale(): EmbedLocale {
  const fromUrl = readEmbedLocaleFromUrl()
  if (fromUrl) return normalizeEmbedLocale(fromUrl)

  try {
    const saved = typeof localStorage !== 'undefined'
      ? localStorage.getItem(EMBED_LOCALE_STORAGE_KEY)
      : null
    if (saved) return normalizeEmbedLocale(saved)
  } catch {
    // localStorage may be unavailable in private mode.
  }

  return resolveBrowserEmbedLocale()
}

const initialLocale = resolveInitialEmbedLocale()

const i18n = createI18n({
  legacy: false,
  locale: initialLocale,
  fallbackLocale: 'en-US',
  globalInjection: true,
  pluralRules,
  warnHtmlMessage: false,
  messages: {},
})

const loadedEmbedLocales = new Set<EmbedLocale>()
const inflightEmbedLoads = new Map<EmbedLocale, Promise<EmbedLocale>>()

export function isEmbedLocaleLoaded(rawLocale: string): boolean {
  return loadedEmbedLocales.has(normalizeEmbedLocale(rawLocale))
}

/**
 * Dynamically load only the slim embed locale bundle for the target language
 * and seed the shared @/i18n singleton without fetching the full main app bundle.
 */
export async function loadEmbedLocaleMessages(rawLocale: string): Promise<EmbedLocale> {
  const target = normalizeEmbedLocale(rawLocale)
  if (loadedEmbedLocales.has(target)) {
    return target
  }
  const existing = inflightEmbedLoads.get(target)
  if (existing) {
    return existing
  }
  const task = EMBED_LOCALE_LOADERS[target]()
    .then((mod) => {
      i18n.global.setLocaleMessage(target, mod.default as never)
      seedEmbedLocaleMessages({ [target]: mod.default })
      loadedEmbedLocales.add(target)
      return target
    })
    .finally(() => {
      inflightEmbedLoads.delete(target)
    })
  inflightEmbedLoads.set(target, task)
  return task
}

let bootstrapPromise: Promise<EmbedLocale> | null = null

export function initEmbedI18n(): Promise<EmbedLocale> {
  if (!bootstrapPromise) {
    const active = normalizeEmbedLocale(i18n.global.locale.value || initialLocale)
    const task = loadEmbedLocaleMessages(active)
      .then((loaded) => {
        i18n.global.locale.value = loaded
        syncEmbedSharedLocale(loaded)
        return loaded
      })
      .catch((err) => {
        bootstrapPromise = null
        throw err
      })
    bootstrapPromise = task
  }
  return bootstrapPromise
}

type LocaleRef = { value: string }

let embedLocaleSwitchSeq = 0

/** Apply locale for the embed surface (isolated storage + lazy slim embed bundle). */
export function applyEmbedLocale(raw: string, localeRef?: LocaleRef): Promise<EmbedLocale> {
  const next = normalizeEmbedLocale(raw)
  const seq = ++embedLocaleSwitchSeq

  const activate = (target: EmbedLocale): EmbedLocale => {
    try {
      if (typeof localStorage !== 'undefined' && typeof localStorage.setItem === 'function') {
        localStorage.setItem(EMBED_LOCALE_STORAGE_KEY, target)
      }
    } catch {
      // localStorage may be unavailable in private mode.
    }
    if (localeRef) {
      localeRef.value = target
    }
    i18n.global.locale.value = target
    syncEmbedSharedLocale(target)
    return target
  }

  if (loadedEmbedLocales.has(next)) {
    return Promise.resolve(activate(next))
  }

  return loadEmbedLocaleMessages(next).then((loaded) => {
    if (seq !== embedLocaleSwitchSeq) {
      return normalizeEmbedLocale(localeRef?.value || i18n.global.locale.value)
    }
    return activate(loaded)
  })
}

/** Honor `?locale=` on the embed URL for the currently mounted vue-i18n instance. */
export function syncEmbedLocaleFromUrl(localeRef: LocaleRef): boolean {
  const fromUrl = readEmbedLocaleFromUrl()
  if (!fromUrl) return false
  void applyEmbedLocale(fromUrl, localeRef).catch((err) => {
    console.warn('[WeKnora] Failed to apply URL embed locale:', err)
  })
  return true
}

export default i18n
