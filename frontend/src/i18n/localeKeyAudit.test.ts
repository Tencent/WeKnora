import assert from 'node:assert/strict'
import { before, test } from 'node:test'

import { findAuditActionDefaultRegistryMismatches } from './auditActionLocaleDefaults.ts'
import { REGISTERED_AUDIT_ACTION_ENTRIES, KB_ACTIVITY_DETAIL_VALUES, KB_ACTIVITY_I18N_ROOTS, KB_ACTIVITY_OUTCOMES } from './auditActionRegistry.ts'
import {
  CRITICAL_LOCALE_KEYS,
  LOCALE_BUNDLES,
  alignLocaleBundleToReferenceKeys,
  collectI18nUsageFromSources,
  collectLocaleKeys,
  collectReferencedLocaleKeys,
  diffLocaleKeys,
  findAllLocaleMessageCompileErrors,
  findUsedKeysMissingInLocales,
  getLocaleValueAtPath,
  rebuildPrunedLocales,
  type LocaleName,
} from './localeKeyAudit.ts'
import { KB_MEMBER_I18N_KEYS } from '../utils/kbMemberRole.ts'

const REFERENCE_LOCALE: LocaleName = 'en-US'

let localeKeysByName: Record<LocaleName, Set<string>>
let referencedKeys: Set<string>

before(() => {
  const usage = collectI18nUsageFromSources()
  localeKeysByName = Object.fromEntries(
    Object.entries(LOCALE_BUNDLES).map(([name, bundle]) => [name, collectLocaleKeys(bundle)]),
  ) as Record<LocaleName, Set<string>>
  referencedKeys = collectReferencedLocaleKeys(LOCALE_BUNDLES[REFERENCE_LOCALE], usage)
})

test('locale bundles expose the same translation keys', () => {
  const referenceKeys = localeKeysByName[REFERENCE_LOCALE]
  const mismatches: string[] = []

  for (const [localeName, keys] of Object.entries(localeKeysByName) as Array<[LocaleName, Set<string>]>) {
    if (localeName === REFERENCE_LOCALE) continue
    const { missing, extra } = diffLocaleKeys(referenceKeys, keys)
    for (const key of missing) mismatches.push(`${localeName}: missing ${key}`)
    for (const key of extra) mismatches.push(`${localeName}: extra ${key}`)
  }

  assert.deepEqual(mismatches, [], mismatches.slice(0, 20).join('\n'))
})

test('critical runtime i18n trees are present', () => {
  const en = localeKeysByName['en-US']
  const missing = CRITICAL_LOCALE_KEYS.filter((key) => !en.has(key))
  assert.deepEqual(missing, [], missing.join('\n'))
})

test('operation labels remain referenced when pruning locale bundles', () => {
  const keys = [...localeKeysByName[REFERENCE_LOCALE]].filter((key) => key.startsWith('agentStream.operations.names.'))
  assert.ok(keys.length > 0)
  assert.deepEqual(keys.filter((key) => !referencedKeys.has(key)), [])
})

test('installer command progress messages resolve in the settings namespace', () => {
  for (const [locale, bundle] of Object.entries(LOCALE_BUNDLES)) {
    for (const name of ['installCommandRunning', 'installCommandWaiting']) {
      const key = `settings.sandbox.${name}`
      assert.equal(typeof getLocaleValueAtPath(bundle, key), 'string', `${locale}: missing ${key}`)
    }
  }
})

test('referenced i18n keys used in app code exist in every locale', () => {
  const failures = findUsedKeysMissingInLocales(referencedKeys, localeKeysByName)
  assert.deepEqual(failures, [], failures.slice(0, 20).join('\n'))
})

// KB ACL v2 (frontend F1): the members UI wording lands one PR before the
// components that consume it. `KB_MEMBER_I18N_KEYS` keeps every key statically
// referenced so `regenerate-i18n-locales` cannot prune it between PR-F1 and
// PR-F2/F3; this test additionally pins the six-locale parity of that wording.
const KB_MEMBER_KEYS = Object.values(KB_MEMBER_I18N_KEYS)

test('KB member i18n keys stay referenced and exist in every locale', () => {
  const failures: string[] = []
  for (const key of KB_MEMBER_KEYS) {
    if (!referencedKeys.has(key)) {
      failures.push(`${key}: not referenced (regenerate-i18n-locales would prune it)`)
    }
    for (const [localeName, bundle] of Object.entries(LOCALE_BUNDLES) as Array<[LocaleName, unknown]>) {
      const value = getLocaleValueAtPath(bundle, key)
      if (typeof value !== 'string' || value.length === 0) {
        failures.push(`${localeName}: missing ${key}`)
      }
    }
  }
  assert.deepEqual(failures, [], failures.slice(0, 20).join('\n'))
})

test('KB member i18n keys are localized beyond the English baseline', () => {
  const en = LOCALE_BUNDLES['en-US']
  // ru-RU is allowed to fall back to English (repo precedent), so it is only
  // required to be non-empty (covered by the parity test above).
  const translatedLocales: LocaleName[] = ['zh-CN', 'zh-TW', 'ja-JP', 'ko-KR']
  const failures: string[] = []
  for (const localeName of translatedLocales) {
    for (const key of KB_MEMBER_KEYS) {
      const english = getLocaleValueAtPath(en, key)
      const localized = getLocaleValueAtPath(LOCALE_BUNDLES[localeName], key)
      if (localized === english) failures.push(`${localeName}: not localized ${key}`)
    }
  }
  assert.deepEqual(failures, [], failures.slice(0, 20).join('\n'))
})

const PARSER_ENGINE_NAMES = [
  'builtin',
  'simple',
  'mineru',
  'mineru_cloud',
  'paddleocr_vl',
  'paddleocr_vl_cloud',
  'weknoracloud',
  'markitdown',
  'opendataloader',
] as const

/** Worker pools / queues use dynamic te() paths in RuntimeQueues.vue; keep in sync with internal/types/task.go. */
const RUNTIME_WORKER_POOL_NAMES = [
  'core',
  'postprocess',
  'enrichment',
  'maintenance',
  'shared',
  'wiki',
] as const

const RUNTIME_QUEUE_NAMES = [
  'default',
  'chat_attachment',
  'postprocess',
  'summary',
  'sync',
  'low',
  'multimodal',
  'graph',
  'question',
  'wiki',
] as const

const RUNTIME_TASK_TYPE_KEYS = [
  'documentProcess',
  'manualProcess',
  'temporaryDocumentProcess',
  'postProcess',
  'summary',
  'tableSummary',
  'question',
  'multimodal',
  'graph',
  'sync',
  'faqImport',
  'batchReparse',
  'batchDelete',
  'move',
  'indexDelete',
  'kbClone',
  'kbDelete',
  'wikiIngest',
  'wikiFinalize',
] as const

test('registered audit action labels exist as flat keys in every locale', () => {
  const failures: string[] = []

  for (const { root, actions } of REGISTERED_AUDIT_ACTION_ENTRIES) {
    for (const action of actions) {
      const dottedPath = `${root}.${action}`
      for (const [localeName, bundle] of Object.entries(LOCALE_BUNDLES) as Array<[LocaleName, unknown]>) {
        const bag = getLocaleValueAtPath(bundle, root)
        const label =
          bag !== null && typeof bag === 'object'
            ? (bag as Record<string, string>)[action]
            : undefined
        if (typeof label !== 'string' || !label) {
          failures.push(`${localeName}: missing flat ${dottedPath}`)
        }
      }
    }
  }

  assert.deepEqual(failures, [], failures.slice(0, 20).join('\n'))
})

test('locale alignment preserves flat audit action keys (regenerate safety)', () => {
  const referenceKeys = collectLocaleKeys(LOCALE_BUNDLES[REFERENCE_LOCALE])
  const aligned = alignLocaleBundleToReferenceKeys(referenceKeys, LOCALE_BUNDLES['zh-CN'], LOCALE_BUNDLES['en-US'])
  const failures: string[] = []

  for (const { root, actions } of REGISTERED_AUDIT_ACTION_ENTRIES) {
    const bag = getLocaleValueAtPath(aligned, root)
    if (bag == null || typeof bag !== 'object') {
      failures.push(`zh-CN aligned: missing bag ${root}`)
      continue
    }
    for (const action of actions) {
      if (typeof (bag as Record<string, unknown>)[action] !== 'string') {
        failures.push(`zh-CN aligned: missing flat ${root}.${action}`)
      }
      const nestedArea = action.split('.')[0]
      if (
        nestedArea &&
        (bag as Record<string, unknown>)[nestedArea] != null &&
        typeof (bag as Record<string, unknown>)[nestedArea] === 'object'
      ) {
        failures.push(`zh-CN aligned: nested corruption under ${root}.${nestedArea}`)
      }
    }
  }

  assert.deepEqual(failures, [], failures.join('\n'))
})

test('KB activity outcomes and detail values exist in every locale', () => {
  const failures: string[] = []

  for (const outcome of KB_ACTIVITY_OUTCOMES) {
    const path = `${KB_ACTIVITY_I18N_ROOTS.outcomes}.${outcome}`
    for (const [localeName, bundle] of Object.entries(LOCALE_BUNDLES) as Array<[LocaleName, unknown]>) {
      const label = getLocaleValueAtPath(bundle, path)
      if (typeof label !== 'string' || !label) failures.push(`${localeName}: missing ${path}`)
    }
  }

  for (const value of KB_ACTIVITY_DETAIL_VALUES) {
    const path = `${KB_ACTIVITY_I18N_ROOTS.detailValues}.${value}`
    for (const [localeName, bundle] of Object.entries(LOCALE_BUNDLES) as Array<[LocaleName, unknown]>) {
      const label = getLocaleValueAtPath(bundle, path)
      if (typeof label !== 'string' || !label) failures.push(`${localeName}: missing ${path}`)
    }
  }

  assert.deepEqual(failures, [], failures.slice(0, 20).join('\n'))
})

test('audit action locale defaults cover the registry', () => {
  const failures = findAuditActionDefaultRegistryMismatches()
  assert.deepEqual(failures, [], failures.join('\n'))
})

test('prune rebuild restores registered audit keys from baked-in English defaults', () => {
  const usage = collectI18nUsageFromSources()
  const emptyBundles = {
    'en-US': {},
    'zh-CN': {},
    'zh-TW': {},
    'ko-KR': {},
    'ja-JP': {},
    'ru-RU': {},
  } as Record<LocaleName, Record<string, unknown>>
  const rebuilt = rebuildPrunedLocales(emptyBundles, usage)
  const en = rebuilt['en-US'] as Record<string, unknown>
  const failures: string[] = []

  for (const { root, actions } of REGISTERED_AUDIT_ACTION_ENTRIES) {
    const bag = getLocaleValueAtPath(en, root)
    for (const action of actions) {
      if (
        bag == null ||
        typeof bag !== 'object' ||
        typeof (bag as Record<string, string>)[action] !== 'string'
      ) {
        failures.push(`en-US rebuild: missing ${root}.${action}`)
      }
    }
  }

  assert.deepEqual(failures, [], failures.join('\n'))
  assert.equal(
    getLocaleValueAtPath(en, `${KB_ACTIVITY_I18N_ROOTS.outcomes}.success`),
    'Success',
  )
})

test('runtime queue worker pool and queue labels exist in every locale', () => {
  const failures: string[] = []

  for (const pool of RUNTIME_WORKER_POOL_NAMES) {
    for (const [localeName, keys] of Object.entries(localeKeysByName) as Array<[LocaleName, Set<string>]>) {
      if (!keys.has(`system.globalSettings.runtime.pools.${pool}`)) {
        failures.push(`${localeName}: missing system.globalSettings.runtime.pools.${pool}`)
      }
      if (!keys.has(`system.globalSettings.runtime.poolDescriptions.${pool}`)) {
        failures.push(`${localeName}: missing system.globalSettings.runtime.poolDescriptions.${pool}`)
      }
    }
  }

  for (const queue of RUNTIME_QUEUE_NAMES) {
    for (const [localeName, keys] of Object.entries(localeKeysByName) as Array<[LocaleName, Set<string>]>) {
      if (!keys.has(`system.globalSettings.runtime.queueNames.${queue}`)) {
        failures.push(`${localeName}: missing system.globalSettings.runtime.queueNames.${queue}`)
      }
      if (!keys.has(`system.globalSettings.runtime.queueDescriptions.${queue}`)) {
        failures.push(`${localeName}: missing system.globalSettings.runtime.queueDescriptions.${queue}`)
      }
    }
  }

  for (const taskType of RUNTIME_TASK_TYPE_KEYS) {
    for (const [localeName, keys] of Object.entries(localeKeysByName) as Array<[LocaleName, Set<string>]>) {
      if (!keys.has(`system.globalSettings.runtime.tasks.taskTypes.${taskType}`)) {
        failures.push(`${localeName}: missing system.globalSettings.runtime.tasks.taskTypes.${taskType}`)
      }
    }
  }

  assert.deepEqual(failures, [], failures.slice(0, 20).join('\n'))
})

test('parser engine display keys exist in every locale', () => {
  const failures: string[] = []

  for (const engineName of PARSER_ENGINE_NAMES) {
    for (const [localeName, keys] of Object.entries(localeKeysByName) as Array<[LocaleName, Set<string>]>) {
      for (const suffix of ['name', 'desc'] as const) {
        const key = `kbSettings.parser.engines.${engineName}.${suffix}`
        if (!keys.has(key)) failures.push(`${localeName}: missing ${key}`)
      }
    }
  }

  assert.deepEqual(failures, [], failures.join('\n'))
})

test('locale messages compile with vue-i18n syntax rules', () => {
  const failures = findAllLocaleMessageCompileErrors(LOCALE_BUNDLES)
  const summary = failures.map(
    (failure) => `${failure.path}: ${failure.message}\n  ${failure.value}`,
  )
  assert.deepEqual(summary, [], summary.slice(0, 20).join('\n'))
})

test('Seafile picker texts and sync error codes remain localized after pruning', () => {
  const seafileErrors = [
    'permission_denied', 'not_found', 'file_too_large', 'empty_file',
    'source_changed', 'invalid_response', 'ssrf_blocked', 'fetch_failed',
  ]
  const keys = [
    'connector.seafile', 'connectorDesc.seafile',
    'seafile.baseUrl', 'seafile.apiToken', 'seafile.apiTokenHint',
    'seafile.singleLibraryOnly', 'seafile.selectionRequired',
    'resourceType.library', 'noResourcesDesc_seafile',
    ...[1, 2, 3].map(step => `guideStep${step}_seafile`),
    ...seafileErrors.map(code => `syncError.seafile_${code}`),
  ].map(key => `datasource.${key}`)
  keys.push('knowledgeBase.channelSeafile')
  for (const key of keys) {
    assert.ok(referencedKeys.has(key), `pruning would remove ${key}`)
    for (const [locale, bundle] of Object.entries(LOCALE_BUNDLES)) {
      assert.equal(typeof getLocaleValueAtPath(bundle, key), 'string', `${locale}: missing ${key}`)
    }
  }
})

test('WeCom Drive setup, resource types and source labels survive locale pruning', () => {
  const keys = [
    'datasource.connector.wecom_drive', 'datasource.connectorDesc.wecom_drive', 'knowledgeBase.channelWecomDrive',
    'datasource.syncError.wecom_drive_file_too_large',
    ...['botId', 'botSecret', 'setup', 'authorization', 'permissionsGuide', 'replaceHint', 'scopeHint',
      'searchPlaceholder', 'search', 'spaces', 'space', 'folder', 'doc', 'sheet', 'smartsheet',
      'selectionRequired', 'syncHint'].map(key => `datasource.wecomDrive.${key}`),
  ]
  for (const key of keys) {
    assert.ok(referencedKeys.has(key), `pruning would remove ${key}`)
    for (const [locale, bundle] of Object.entries(LOCALE_BUNDLES)) {
      assert.equal(typeof getLocaleValueAtPath(bundle, key), 'string', `${locale}: missing ${key}`)
    }
  }
})

test('Nextcloud configuration, picker and sync errors are localized and survive pruning', () => {
  const keys = [
    'connector.nextcloud', 'connectorDesc.nextcloud', 'nextcloud.baseUrl', 'nextcloud.baseUrlHint',
    'nextcloud.username', 'nextcloud.appPassword', 'nextcloud.appPasswordHint', 'nextcloud.selectionRequired',
    'nextcloud.includeExtensions', 'nextcloud.excludeExtensions', 'nextcloud.extensionsHint',
    'noResourcesDesc_nextcloud', ...[1, 2, 3].map(step => `guideStep${step}_nextcloud`),
    ...['permission_denied', 'not_found', 'file_too_large', 'empty_file', 'source_changed',
      'invalid_response', 'ssrf_blocked', 'fetch_failed'].map(code => `syncError.nextcloud_${code}`),
  ].map(key => `datasource.${key}`)
  keys.push('knowledgeBase.channelNextcloud')
  for (const key of keys) {
    assert.ok(referencedKeys.has(key), `pruning would remove ${key}`)
    for (const [locale, bundle] of Object.entries(LOCALE_BUNDLES)) {
      assert.equal(typeof getLocaleValueAtPath(bundle, key), 'string', `${locale}: missing ${key}`)
    }
  }
})

test('DingTalk configuration and sync failures remain localized after pruning', () => {
  const keys = [
    'connector.dingtalk', 'connectorDesc.dingtalk',
    'field.clientId', 'field.clientSecret', 'field.operatorId', 'field.operatorIdHint',
    'prereqBarText_dingtalk', 'prereqOpenConsole_dingtalk',
    ...[1, 2, 3].flatMap(step => [`prereqStep${step}Brief_dingtalk`, `prereqStep${step}Desc_dingtalk`]),
    'syncError.dingtalk_document_failed', 'syncError.dingtalk_document_too_large',
    'syncError.dingtalk_resource_failed',
  ].map(key => `datasource.${key}`)
  for (const key of keys) {
    assert.ok(referencedKeys.has(key), `pruning would remove ${key}`)
    for (const [locale, bundle] of Object.entries(LOCALE_BUNDLES)) {
      assert.equal(typeof getLocaleValueAtPath(bundle, key), 'string', `${locale}: missing ${key}`)
    }
  }
})

test('datasource ingest sync error codes are localized across all locales and survive pruning', () => {
  const keys = [
    'syncError.ingest_failed',
    'syncError.unsupported_file_type',
    'syncError.prerequisite_not_configured',
    'syncError.invalid_item_name',
    'syncError.invalid_url',
    'syncError.invalid_json_content',
    'syncError.storage_quota_exceeded',
  ].map(key => `datasource.${key}`)
  for (const key of keys) {
    assert.ok(referencedKeys.has(key), `pruning would remove ${key}`)
    for (const [locale, bundle] of Object.entries(LOCALE_BUNDLES)) {
      assert.equal(typeof getLocaleValueAtPath(bundle, key), 'string', `${locale}: missing ${key}`)
    }
  }
})
