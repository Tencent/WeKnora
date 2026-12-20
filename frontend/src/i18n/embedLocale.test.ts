import assert from 'node:assert/strict'
import { existsSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import { createI18n } from 'vue-i18n'

import embedI18n, {
  applyEmbedLocale,
  initEmbedI18n,
  isEmbedLocaleLoaded,
  loadEmbedLocaleMessages,
  normalizeEmbedLocale,
  SUPPORTED_LOCALES,
  type EmbedLocale,
} from './embed.ts'
import {
  LOCALE_BUNDLES,
  collectLocaleKeys,
  diffLocaleKeys,
  findAllLocaleMessageCompileErrors,
} from './localeKeyAudit.ts'
import embedEnUS from './locales/embed/en-US.ts'
import embedJaJP from './locales/embed/ja-JP.ts'
import embedKoKR from './locales/embed/ko-KR.ts'
import embedRuRU from './locales/embed/ru-RU.ts'
import embedZhCN from './locales/embed/zh-CN.ts'
import embedZhTW from './locales/embed/zh-TW.ts'

const I18N_DIR = dirname(fileURLToPath(import.meta.url))

const EMBED_BUNDLES: Record<EmbedLocale, Record<string, unknown>> = {
  'zh-CN': embedZhCN,
  'zh-TW': embedZhTW,
  'en-US': embedEnUS,
  'ko-KR': embedKoKR,
  'ja-JP': embedJaJP,
  'ru-RU': embedRuRU,
}

// Literal locale keys per bundle (same shape as the app's own createI18n call)
// so the messages argument keeps a checkable type.
const EMBED_MESSAGES_BY_LOCALE = {
  'zh-CN': { 'zh-CN': embedZhCN },
  'zh-TW': { 'zh-TW': embedZhTW },
  'en-US': { 'en-US': embedEnUS },
  'ko-KR': { 'ko-KR': embedKoKR },
  'ja-JP': { 'ja-JP': embedJaJP },
  'ru-RU': { 'ru-RU': embedRuRU },
}

const EXPECTED_CONVERSATION_TIME_KEYS = [
  'today',
  'yesterday',
  'thisYear',
  'otherYear',
] as const

const EXPECTED_REFERENCES_DRAWER_KEYS = [
  'referencesDrawerTitle',
  'referencesDrawerTitleWeb',
  'referencesDrawerTitleDocs',
  'referencesDrawerTitleTools',
  'referencesDrawerTitleMixed',
  'referencesDrawerWebSection',
  'referencesDrawerDocsSection',
  'referencesDrawerToolsSection',
  'referencesDrawerEmpty',
] as const

const ADMIN_ONLY_EMBED_PUBLISH_KEYS = [
  'create',
  'createTitle',
  'channelsTitle',
  'allowedOrigins',
  'originsPlaceholder',
  'rateLimitLabel',
  'channelKey',
  'resetKeyTitle',
  'publishTokenWarning',
  'preview',
  'previewIframeHint',
  'previewWidgetHint',
  'previewMockPage',
  'webhookUrl',
] as const

test('supported embed locales include zh-CN, zh-TW, en-US, ko-KR, ja-JP, ru-RU', () => {
  assert.deepEqual([...SUPPORTED_LOCALES].sort(), ['en-US', 'ja-JP', 'ko-KR', 'ru-RU', 'zh-CN', 'zh-TW'].sort())
})

test('embed i18n entry lazily loads slim per-locale bundles without static bundling', () => {
  const source = readFileSync(join(I18N_DIR, 'embed.ts'), 'utf8')
  assert.equal(
    /^\s*import\s+[\w*{}\s,]+\s+from\s+['"]\.\/locales\//m.test(source),
    false,
    'src/i18n/embed.ts must not statically import ./locales/* modules',
  )
  for (const locale of SUPPORTED_LOCALES) {
    assert.match(
      source,
      new RegExp(`import\\(['"]\\./locales/embed/${locale}\\.ts['"]\\)`),
      `missing dynamic import for embed locale ${locale}`,
    )
  }
})

test('embed locale bundles have exact key parity and exclude admin-only embedPublish keys', () => {
  const referenceKeys = collectLocaleKeys(EMBED_BUNDLES['en-US'])
  const mismatches: string[] = []

  for (const locale of SUPPORTED_LOCALES) {
    const keys = collectLocaleKeys(EMBED_BUNDLES[locale])
    if (locale !== 'en-US') {
      const { missing, extra } = diffLocaleKeys(referenceKeys, keys)
      for (const key of missing) mismatches.push(`${locale}: missing ${key}`)
      for (const key of extra) mismatches.push(`${locale}: extra ${key}`)
    }

    const embedPublish = EMBED_BUNDLES[locale].embedPublish as Record<string, unknown>
    for (const adminKey of ADMIN_ONLY_EMBED_PUBLISH_KEYS) {
      assert.equal(
        Object.prototype.hasOwnProperty.call(embedPublish, adminKey),
        false,
        `${locale} embed bundle must not contain admin-only key embedPublish.${adminKey}`,
      )
      // Admin console still keeps these keys in the main locale bundles.
      assert.equal(
        typeof (LOCALE_BUNDLES[locale].embedPublish as Record<string, unknown>)[adminKey],
        'string',
        `main locale ${locale} must preserve admin key embedPublish.${adminKey}`,
      )
    }
  }

  assert.deepEqual(mismatches, [], mismatches.slice(0, 20).join('\n'))
  assert.deepEqual(
    findAllLocaleMessageCompileErrors(EMBED_BUNDLES),
    [],
    'all slim embed locale messages must compile cleanly in vue-i18n',
  )
})

function collectEmbedTransitiveFiles(): string[] {
  const srcRoot = resolve(I18N_DIR, '..')
  const visited = new Set<string>()
  const queue = [join(srcRoot, 'embed-main.ts')]
  const importRe = /(?:import|export)\s+(?:[\s\S]*?\s+from\s+)?['"]([^'"]+)['"]|import\(\s*['"]([^'"]+)['"]\s*\)/g

  const resolveSpec = (fromFile: string, spec: string): string | null => {
    let target: string
    if (spec.startsWith('@/')) target = join(srcRoot, spec.slice(2))
    else if (spec.startsWith('.')) target = resolve(dirname(fromFile), spec)
    else return null
    target = target.split('?')[0]
    for (const candidate of [
      target,
      `${target}.ts`,
      `${target}.tsx`,
      `${target}.js`,
      `${target}.mjs`,
      `${target}.vue`,
      join(target, 'index.ts'),
      join(target, 'index.js'),
    ]) {
      if (existsSync(candidate) && statSync(candidate).isFile()) return candidate
    }
    return null
  }

  while (queue.length > 0) {
    const file = queue.pop()!
    if (visited.has(file)) continue
    visited.add(file)
    if (file.includes('/i18n/locales/') && !file.includes('/i18n/locales/embed/')) continue
    const text = readFileSync(file, 'utf8')
    importRe.lastIndex = 0
    let match: RegExpExecArray | null
    while ((match = importRe.exec(text))) {
      const spec = match[1] || match[2]
      if (!spec) continue
      const resolved = resolveSpec(file, spec)
      if (resolved && !visited.has(resolved)) queue.push(resolved)
    }
  }
  return [...visited]
}

test('every static i18n key and TDesign tag/icon used by embed-reachable UI components is defined', () => {
  const srcRoot = resolve(I18N_DIR, '..')
  const embedFiles = collectEmbedTransitiveFiles()
  const enKeys = collectLocaleKeys(EMBED_BUNDLES['en-US'])

  const keyRe = /(?:\$t|i18n\.global\.t|(?<![.\w])t)\(\s*['"]([a-zA-Z0-9_.-]+)['"]/g
  const missingKeys: string[] = []
  const usedTags = new Set<string>()
  const usedStaticIcons = new Set<string>()

  for (const file of embedFiles) {
    if (file.includes('/i18n/')) continue
    // Admin tenant API module is only pulled transitively for types/auth helpers, not embed UI.
    if (file.endsWith('/api/tenant/index.ts')) continue
    const text = readFileSync(file, 'utf8')
    keyRe.lastIndex = 0
    let match: RegExpExecArray | null
    while ((match = keyRe.exec(text))) {
      const key = match[1]
      if (!key.includes('.')) continue
      if (!enKeys.has(key)) {
        missingKeys.push(`${key} (${file.slice(srcRoot.length + 1)})`)
      }
    }

    if (file.endsWith('.vue')) {
      const tpl = text.match(/<template[^>]*>([\s\S]*)<\/template>/)?.[1] || ''
      for (const m of tpl.matchAll(/<(t-[a-z0-9-]+)[\s/>]/g)) usedTags.add(m[1])
      for (const m of tpl.matchAll(/<t-icon\b[^>]*?(?<![:\w-])name="([a-z0-9-]+)"/g)) usedStaticIcons.add(m[1])
    }
  }

  assert.deepEqual(
    missingKeys,
    [],
    `Embed-reachable components reference keys missing from slim embed bundles:\n${missingKeys.join('\n')}`,
  )

  const tdesignSources = [
    readFileSync(join(srcRoot, 'embed-tdesign.ts'), 'utf8'),
    readFileSync(join(srcRoot, 'embed-tdesign-chat.ts'), 'utf8'),
    readFileSync(join(srcRoot, 'components/EmbedTIcon.ts'), 'utf8'),
  ].join('\n')

  const registeredTags = new Set<string>(['t-icon'])
  for (const m of tdesignSources.matchAll(/app\.use\((\w+)\)/g)) {
    const kebab = m[1].replace(/([a-z0-9])([A-Z])/g, '$1-$2').toLowerCase()
    registeredTags.add(`t-${kebab}`)
  }
  const missingTags = [...usedTags].filter((tag) => !registeredTags.has(tag))
  assert.deepEqual(missingTags, [], `Unregistered TDesign tags in embed tree: ${missingTags.join(', ')}`)

  const registeredIcons = new Set<string>()
  for (const m of tdesignSources.matchAll(/^\s*\[?'([a-z0-9-]+)'\s*,|^\s*['"]?([a-z0-9-]+)['"]?\s*:\s*\w+Icon\b/gm)) {
    const iconName = m[1] || m[2]
    if (iconName) registeredIcons.add(iconName)
  }
  const missingIcons = [...usedStaticIcons].filter((name) => !registeredIcons.has(name))
  assert.deepEqual(missingIcons, [], `Unregistered static <t-icon> names in embed tree: ${missingIcons.join(', ')}`)
})

test('every supported embed locale defines conversationTime, referencesDrawer, mermaid, tools and common.close', () => {
  for (const locale of SUPPORTED_LOCALES) {
    const bundle = EMBED_BUNDLES[locale] as {
      chat?: Record<string, unknown>
      common?: Record<string, unknown>
      mermaid?: Record<string, unknown>
      tools?: Record<string, unknown>
      embedPublish?: Record<string, unknown>
    }
    assert.ok(bundle, `Locale bundle for ${locale} must exist`)
    assert.ok(bundle.chat, `Locale bundle for ${locale} must have chat section`)

    const conversationTime = bundle.chat.conversationTime as Record<string, string> | undefined
    assert.ok(
      conversationTime && typeof conversationTime === 'object',
      `Locale ${locale} is missing chat.conversationTime`,
    )
    for (const key of EXPECTED_CONVERSATION_TIME_KEYS) {
      assert.equal(typeof conversationTime[key], 'string', `Locale ${locale} is missing chat.conversationTime.${key}`)
      assert.ok(conversationTime[key].trim().length > 0)
      assert.ok(conversationTime[key].includes('{time}'))
    }

    const chatBag = bundle.chat as Record<string, unknown>
    for (const key of EXPECTED_REFERENCES_DRAWER_KEYS) {
      const val = chatBag[key]
      assert.equal(typeof val, 'string', `Locale ${locale} is missing chat.${key}`)
      assert.ok((val as string).trim().length > 0)
    }

    assert.ok(bundle.common && typeof bundle.common.close === 'string' && bundle.common.close.trim().length > 0)
    assert.ok(bundle.mermaid && typeof bundle.mermaid.diagram === 'string' && bundle.mermaid.diagram.trim().length > 0)
    assert.ok(bundle.tools && typeof bundle.tools.searchKnowledge === 'string' && bundle.tools.searchKnowledge.trim().length > 0)
    assert.ok(bundle.embedPublish && typeof bundle.embedPublish.copyCode === 'string')
  }
})

test('embed attachment limit copy interpolates the configured size in every locale', () => {
  for (const locale of Object.keys(EMBED_MESSAGES_BY_LOCALE) as EmbedLocale[]) {
    const i18n = createI18n({
      legacy: false,
      locale,
      fallbackLocale: locale,
      warnHtmlMessage: false,
      messages: EMBED_MESSAGES_BY_LOCALE[locale],
    })
    const text = i18n.global.t('input.fileUpload.tooLarge', { max: 73 })
    assert.match(text, /73/, `${locale}: tooLarge copy must interpolate the configured limit`)
    assert.doesNotMatch(text, /\{max\}/, `${locale}: tooLarge copy must not leak the placeholder`)
  }
})

test('ko-KR and ru-RU embed bundles ship native translations instead of English fallbacks', () => {
  const zhChat = EMBED_BUNDLES['zh-CN'].chat as Record<string, any>
  const zhCommon = EMBED_BUNDLES['zh-CN'].common as Record<string, any>
  assert.equal(zhChat.conversationTime.today, '今天 {time}')
  assert.equal(zhChat.conversationTime.yesterday, '昨天 {time}')
  assert.equal(zhChat.conversationTime.thisYear, '{month}月{day}日 {time}')
  assert.equal(zhChat.conversationTime.otherYear, '{year}年{month}月{day}日 {time}')
  assert.equal(zhChat.referencesDrawerTitleDocs, '文档来源')
  assert.equal(zhChat.referencesDrawerEmpty, '暂无参考来源')
  assert.equal(zhCommon.close, '关闭')

  const enChat = EMBED_BUNDLES['en-US'].chat as Record<string, any>
  const enCommon = EMBED_BUNDLES['en-US'].common as Record<string, any>
  assert.equal(enChat.conversationTime.today, 'Today {time}')
  assert.equal(enChat.conversationTime.yesterday, 'Yesterday {time}')
  assert.equal(enChat.conversationTime.thisYear, '{month}/{day} {time}')
  assert.equal(enChat.conversationTime.otherYear, '{month}/{day}/{year} {time}')
  assert.equal(enChat.referencesDrawerTitleDocs, 'Document sources')
  assert.equal(enChat.referencesDrawerEmpty, 'No sources available')
  assert.equal(enCommon.close, 'Close')

  const jaChat = EMBED_BUNDLES['ja-JP'].chat as Record<string, any>
  const jaCommon = EMBED_BUNDLES['ja-JP'].common as Record<string, any>
  assert.equal(jaChat.conversationTime.today, '今日{time}')
  assert.equal(jaChat.conversationTime.yesterday, '昨日{time}')
  assert.equal(jaChat.referencesDrawerTitleDocs, 'ドキュメントの出典')
  assert.equal(jaChat.referencesDrawerEmpty, '出典はありません')
  assert.equal(jaCommon.close, '閉じる')

  const koChat = EMBED_BUNDLES['ko-KR'].chat as Record<string, any>
  const koCommon = EMBED_BUNDLES['ko-KR'].common as Record<string, any>
  assert.equal(koChat.conversationTime.today, '오늘 {time}')
  assert.equal(koChat.conversationTime.yesterday, '어제 {time}')
  assert.equal(koChat.conversationTime.thisYear, '{month}월 {day}일 {time}')
  assert.equal(koChat.conversationTime.otherYear, '{year}년 {month}월 {day}일 {time}')
  assert.equal(koChat.referencesDrawerTitleDocs, '문서 출처')
  assert.equal(koChat.referencesDrawerEmpty, '참고 출처가 없습니다')
  assert.equal(koCommon.close, '닫기')
  assert.notEqual(koChat.suggestedQuestions, enChat.suggestedQuestions)
  assert.equal((EMBED_BUNDLES['ko-KR'].embedPublish as Record<string, string>).copyCode, '코드 복사')

  const ruChat = EMBED_BUNDLES['ru-RU'].chat as Record<string, any>
  const ruCommon = EMBED_BUNDLES['ru-RU'].common as Record<string, any>
  assert.equal(ruChat.conversationTime.today, 'Сегодня {time}')
  assert.equal(ruChat.conversationTime.yesterday, 'Вчера {time}')
  assert.equal(ruChat.conversationTime.thisYear, '{day}.{month} {time}')
  assert.equal(ruChat.conversationTime.otherYear, '{day}.{month}.{year} {time}')
  assert.equal(ruChat.referencesDrawerTitleDocs, 'Документы')
  assert.equal(ruChat.referencesDrawerEmpty, 'Источники отсутствуют')
  assert.equal(ruCommon.close, 'Закрыть')
  assert.notEqual(ruChat.suggestedQuestions, enChat.suggestedQuestions)
  assert.equal((EMBED_BUNDLES['ru-RU'].embedPublish as Record<string, string>).copyCode, 'Копировать код')
})

test('initEmbedI18n and applyEmbedLocale load only requested slim locale and handle concurrent switches', async () => {
  await initEmbedI18n()
  assert.equal(isEmbedLocaleLoaded('ja-JP'), false)

  await loadEmbedLocaleMessages('ja-JP')
  assert.equal(isEmbedLocaleLoaded('ja-JP'), true)

  const [, second] = await Promise.all([
    applyEmbedLocale('ko-KR'),
    applyEmbedLocale('ru-RU'),
  ])
  assert.equal(second, 'ru-RU')
  assert.equal(embedI18n.global.locale.value, 'ru-RU')
  assert.equal(embedI18n.global.t('embedPublish.copyCode'), 'Копировать код')
})

test('normalizeEmbedLocale maps tags accurately with fallback to zh-CN', () => {
  assert.equal(normalizeEmbedLocale('zh-CN'), 'zh-CN')
  assert.equal(normalizeEmbedLocale('zh'), 'zh-CN')
  assert.equal(normalizeEmbedLocale('ZH-cn'), 'zh-CN')
  // 繁中變體不得被通用 'zh' 規則吞掉
  assert.equal(normalizeEmbedLocale('zh-TW'), 'zh-TW')
  assert.equal(normalizeEmbedLocale('zh-tw'), 'zh-TW')
  assert.equal(normalizeEmbedLocale('ZH-TW'), 'zh-TW')
  assert.equal(normalizeEmbedLocale('zh-Hant'), 'zh-TW')
  assert.equal(normalizeEmbedLocale('zh-Hant-TW'), 'zh-TW')
  assert.equal(normalizeEmbedLocale('zh-HK'), 'zh-TW')
  assert.equal(normalizeEmbedLocale('zh-MO'), 'zh-TW')
  assert.equal(normalizeEmbedLocale('en-US'), 'en-US')
  assert.equal(normalizeEmbedLocale('en'), 'en-US')
  assert.equal(normalizeEmbedLocale('EN-gb'), 'en-US')
  assert.equal(normalizeEmbedLocale('ja-JP'), 'ja-JP')
  assert.equal(normalizeEmbedLocale('ja'), 'ja-JP')
  assert.equal(normalizeEmbedLocale('ko-KR'), 'ko-KR')
  assert.equal(normalizeEmbedLocale('ko'), 'ko-KR')
  assert.equal(normalizeEmbedLocale('ru-RU'), 'ru-RU')
  assert.equal(normalizeEmbedLocale('ru'), 'ru-RU')
  assert.equal(normalizeEmbedLocale('unknown-locale'), 'zh-CN')
  assert.equal(normalizeEmbedLocale('   '), 'zh-CN')
})
