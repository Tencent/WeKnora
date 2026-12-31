/**
 * Embed i18n entry point.
 *
 * - Visitor UI strings: `frontend/src/i18n/locales/embed/<locale>.ts` (lazily loaded by `embed.ts`)
 * - Admin `embedPublish` strings: `frontend/src/i18n/locales/<locale>/datasource.ts`
 *
 * Re-export locale helpers so feature code can import from one path.
 */
export {
  applyEmbedLocale,
  EMBED_LOCALE_STORAGE_KEY,
  initEmbedI18n,
  isEmbedLocaleLoaded,
  loadEmbedLocaleMessages,
  normalizeEmbedLocale,
  readEmbedLocaleFromUrl,
  SUPPORTED_LOCALES,
  syncEmbedLocaleFromUrl,
  type EmbedLocale,
} from '@/i18n/embed'
