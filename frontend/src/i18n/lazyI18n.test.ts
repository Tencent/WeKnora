import assert from 'node:assert/strict'
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import i18n, {
  SUPPORTED_MAIN_LOCALES,
  initI18n,
  isLocaleLoaded,
  loadLocaleMessages,
  normalizeMainLocale,
  setI18nLanguage,
} from './index.ts'
import {
  LOCALE_BUNDLES,
  collectLocaleKeys,
  loadLocaleBundlesFromDisk,
  regeneratePrunedLocaleFiles,
  writePrunedLocaleFiles,
  type LocaleName,
} from './localeKeyAudit.ts'
import { DOMAIN_BY_NAMESPACE, LOCALE_DOMAINS } from './locales/domains.ts'

const I18N_DIR = dirname(fileURLToPath(import.meta.url))

test('i18n entry uses dynamic locale imports without static locale bundling', () => {
  const source = readFileSync(join(I18N_DIR, 'index.ts'), 'utf8')
  assert.equal(
    /^\s*import\s+[\w*{}\s,]+\s+from\s+['"]\.\/locales\//m.test(source),
    false,
    'src/i18n/index.ts must not statically import ./locales/* modules',
  )
  for (const locale of SUPPORTED_MAIN_LOCALES) {
    assert.match(
      source,
      new RegExp(`import\\(['"]\\./locales/${locale}\\.ts['"]\\)`),
      `missing dynamic import for ${locale}`,
    )
  }
})

test('lazy i18n loads zh-CN on demand and ignores other languages', async () => {
  const initial = await initI18n()
  assert.equal(initial, 'zh-CN')
  assert.equal(isLocaleLoaded('zh-CN'), true)
  assert.equal(i18n.global.t('common.close'), '关闭')

  const switched = await setI18nLanguage('en-US')
  assert.equal(switched, 'zh-CN')
  assert.equal(i18n.global.locale.value, 'zh-CN')
  assert.equal(i18n.global.t('common.close'), '关闭')

  // 其他语言标签一律归一化为简体中文。
  const [first, second] = await Promise.all([
    loadLocaleMessages('ko'),
    loadLocaleMessages('zh-CN'),
  ])
  assert.equal(first, 'zh-CN')
  assert.equal(second, 'zh-CN')
})

test('embed i18n syncs slim zh-CN bundle into shared utility i18n', async () => {
  const embedMod = await import('./embed.ts')

  await embedMod.applyEmbedLocale('zh-CN')
  await Promise.resolve()

  assert.equal(i18n.global.locale.value, 'zh-CN')
  // Shared markdown/mermaid/tool/error utilities resolve on /embed/ from slim embed bundles.
  assert.notEqual(i18n.global.t('mermaid.diagram'), 'mermaid.diagram')
  assert.notEqual(i18n.global.t('tools.searchKnowledge'), 'tools.searchKnowledge')
  assert.equal(
    i18n.global.t('embedPublish.copyCode'),
    (LOCALE_BUNDLES['zh-CN'].embedPublish as Record<string, string>).copyCode,
  )

  await setI18nLanguage('zh-CN')
  assert.equal(isLocaleLoaded('zh-CN'), true)
})

test('normalizeMainLocale always returns zh-CN', () => {
  for (const value of [
    'zh-CN', 'zh', 'zh-TW', 'zh-HK', 'zh-Hant-TW', 'en-GB', 'ja', 'ko', 'ru',
    'unknown-tag', '',
  ]) {
    assert.equal(normalizeMainLocale(value), 'zh-CN', value)
  }
})

test('domain-split locale layout has disjoint namespaces and round-trips losslessly', async () => {
  const localesDir = join(I18N_DIR, 'locales')

  const unmapped = Object.keys(LOCALE_BUNDLES['zh-CN']).filter(
    (ns) => !(ns in DOMAIN_BY_NAMESPACE),
  )
  assert.deepEqual(unmapped, [], `unmapped top-level namespaces: ${unmapped.join(', ')}`)

  for (const locale of SUPPORTED_MAIN_LOCALES) {
    const seen = new Set<string>()
    for (const domain of LOCALE_DOMAINS) {
      const domainPath = join(localesDir, locale, `${domain}.ts`)
      assert.ok(existsSync(domainPath), `missing ${locale}/${domain}.ts`)
      const mod = await import(`./locales/${locale}/${domain}.ts`)
      for (const ns of Object.keys(mod.default as Record<string, unknown>)) {
        assert.equal(seen.has(ns), false, `duplicate namespace ${ns} in ${locale}/${domain}.ts`)
        seen.add(ns)
      }
    }
  }

  const tmpDir = mkdtempSync(join(tmpdir(), 'weknora-i18n-roundtrip-'))
  try {
    writePrunedLocaleFiles(
      LOCALE_BUNDLES as unknown as Record<LocaleName, Record<string, unknown>>,
      tmpDir,
    )
    const reloaded = await loadLocaleBundlesFromDisk(tmpDir)
    for (const [locale, expected] of Object.entries(LOCALE_BUNDLES)) {
      assert.deepEqual(reloaded[locale as LocaleName], expected, `${locale} round-trip mismatch`)
    }

    const prunedResult = await regeneratePrunedLocaleFiles(tmpDir)
    assert.equal(prunedResult.before, collectLocaleKeys(LOCALE_BUNDLES['zh-CN']).size)
    assert.ok(prunedResult.after > 0 && prunedResult.after <= prunedResult.before)
  } finally {
    rmSync(tmpDir, { recursive: true, force: true })
  }
})
