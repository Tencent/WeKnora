import assert from 'node:assert/strict'
import { existsSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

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
  findAllLocaleMessageCompileErrors,
} from './localeKeyAudit.ts'
import embedZhCN from './locales/embed/zh-CN.ts'

const I18N_DIR = dirname(fileURLToPath(import.meta.url))

const EMBED_BUNDLES: Record<EmbedLocale, Record<string, unknown>> = {
  'zh-CN': embedZhCN,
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

test('supported embed locales only include zh-CN', () => {
  assert.deepEqual([...SUPPORTED_LOCALES], ['zh-CN'])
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

test('embed locale bundles exclude admin-only embedPublish keys', () => {
  const embedPublish = EMBED_BUNDLES['zh-CN'].embedPublish as Record<string, unknown>
  for (const adminKey of ADMIN_ONLY_EMBED_PUBLISH_KEYS) {
    assert.equal(
      Object.prototype.hasOwnProperty.call(embedPublish, adminKey),
      false,
      `zh-CN embed bundle must not contain admin-only key embedPublish.${adminKey}`,
    )
    // Admin console still keeps these keys in the main locale bundle.
    assert.equal(
      typeof (LOCALE_BUNDLES['zh-CN'].embedPublish as Record<string, unknown>)[adminKey],
      'string',
      `main locale zh-CN must preserve admin key embedPublish.${adminKey}`,
    )
  }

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
  const zhKeys = collectLocaleKeys(EMBED_BUNDLES['zh-CN'])

  const keyRe = /(?:\$t|i18n\.global\.t|(?<![.\w])t)\(\s*['"]([a-zA-Z0-9_.-]+)['"]/g
  const missingKeys: string[] = []
  const usedTags = new Set<string>()
  const usedStaticIcons = new Set<string>()

  for (const file of embedFiles) {
    if (file.includes('/i18n/')) continue
    // Admin tenant API module is only pulled transitively for types/auth helpers, not embed UI.
    if (file.replace(/\\/g, '/').endsWith('/api/tenant/index.ts')) continue
    const text = readFileSync(file, 'utf8')
    keyRe.lastIndex = 0
    let match: RegExpExecArray | null
    while ((match = keyRe.exec(text))) {
      const key = match[1]
      if (!key.includes('.')) continue
      if (!zhKeys.has(key)) {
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

test('zh-CN embed bundle defines conversationTime, referencesDrawer, mermaid, tools and common.close', () => {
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

test('zh-CN embed bundle ships Chinese translations', () => {
  const zhChat = EMBED_BUNDLES['zh-CN'].chat as Record<string, any>
  const zhCommon = EMBED_BUNDLES['zh-CN'].common as Record<string, any>
  assert.equal(zhChat.conversationTime.today, '今天 {time}')
  assert.equal(zhChat.conversationTime.yesterday, '昨天 {time}')
  assert.equal(zhChat.conversationTime.thisYear, '{month}月{day}日 {time}')
  assert.equal(zhChat.conversationTime.otherYear, '{year}年{month}月{day}日 {time}')
  assert.equal(zhChat.referencesDrawerTitleDocs, '文档来源')
  assert.equal(zhChat.referencesDrawerEmpty, '暂无参考来源')
  assert.equal(zhCommon.close, '关闭')
})

test('initEmbedI18n and applyEmbedLocale always load zh-CN', async () => {
  await initEmbedI18n()
  assert.equal(isEmbedLocaleLoaded('zh-CN'), true)

  const loaded = await loadEmbedLocaleMessages('en-US')
  assert.equal(loaded, 'zh-CN')

  const applied = await applyEmbedLocale('ja-JP')
  assert.equal(applied, 'zh-CN')
  assert.equal(embedI18n.global.locale.value, 'zh-CN')
  assert.equal(embedI18n.global.t('embedPublish.copyCode'), '复制代码')
})

test('normalizeEmbedLocale always falls back to zh-CN', () => {
  for (const value of [
    'zh-CN', 'zh', 'ZH-cn', 'zh-TW', 'zh-Hant', 'zh-HK', 'zh-MO',
    'en-US', 'en', 'EN-gb', 'ja-JP', 'ko-KR', 'ru-RU', 'unknown-locale', '   ', undefined, null,
  ]) {
    assert.equal(normalizeEmbedLocale(value), 'zh-CN', String(value))
  }
})
