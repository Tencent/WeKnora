import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import { createI18n } from 'vue-i18n'
import en from '../i18n/locales/en-US/common.ts'
import zh from '../i18n/locales/zh-CN/common.ts'
import { localizedApiErrorMessage } from './apiErrorMessage.ts'

function loadInterceptor(embed = false) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'en-US': en, 'zh-CN': zh } })
  let rejectResponse!: (error: unknown) => Promise<unknown>
  const instance = {
    interceptors: {
      request: { use() {} },
      response: { use(_success: unknown, failure: typeof rejectResponse) { rejectResponse = failure } },
    },
  }
  const source = readFileSync(new URL('./request.ts', import.meta.url), 'utf8')
  const compiled = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022, esModuleInterop: true },
  }).outputText
  const dependencies: Record<string, unknown> = {
    axios: { create: () => instance },
    './index': { generateRandomString: () => 'test', MAX_FILE_SIZE_MB: 10, MAX_SKILL_BUNDLE_SIZE_MB: 10 },
    '@/i18n': i18n,
    './api-base': { getApiBaseUrl: () => '/api' },
    './uploadLimit': { isSkillBundleUploadUrl: () => false },
    './requestTimeouts': { isTimeoutError: () => false, uploadTimeoutMs: () => 30_000 },
    './apiErrorMessage': { localizedApiErrorMessage },
    './authRefresh': { isEmbedPage: () => embed, refreshAccessTokenShared: () => assert.fail('unexpected refresh') },
  }
  vm.runInNewContext(compiled, {
    exports: {},
    require(name: string) {
      assert.ok(name in dependencies, `unexpected import: ${name}`)
      return dependencies[name]
    },
    Blob,
  })
  return { i18n, rejectResponse }
}

test('response interceptor localizes typed errors without losing structured evidence', async () => {
  const { rejectResponse } = loadInterceptor()
  const data = {
    success: false, message: 'raw top-level message',
    error: { code: 2005, message: 'self-service workspace creation is disabled; join by invitation', details: { policy: true } },
  }
  await assert.rejects(rejectResponse({ config: { url: '/tenants' }, response: { status: 403, data } }), (err: any) => {
    assert.equal(err.message, '自助创建空间已停用，请通过邀请加入空间')
    assert.equal(err.status, 403)
    assert.equal(err.$httpStatus, 403)
    assert.equal(err.error, data.error)
    return true
  })
})

test('an already-created interceptor uses the current locale on each failure', async () => {
  const { i18n, rejectResponse } = loadInterceptor()
  const error = { config: { url: '/agents' }, response: {
    status: 400, data: { error: { code: 2100, message: 'select thinking model' } },
  } }
  await assert.rejects(rejectResponse(error), (err: any) => {
    assert.equal(err.message, zh.error.api.agentThinkingModelRequired)
    return true
  })
  i18n.global.locale.value = 'en-US'
  await assert.rejects(rejectResponse(error), (err: any) => {
    assert.equal(err.message, en.error.api.agentThinkingModelRequired)
    return true
  })
})

test('public auth localizes fixed codes and embed preserves auth details without refreshing', async () => {
  for (const embed of [false, true]) {
    const { rejectResponse } = loadInterceptor(embed)
    const code = embed ? 1001 : 2005
    const status = embed ? 401 : 403
    const data = { success: false, error: { code, message: 'original authentication/policy detail', details: { reason: 'policy' } } }
    await assert.rejects(rejectResponse({
      config: { url: embed ? '/knowledge' : '/auth/login' }, response: { status, data },
    }), (err: any) => {
      assert.equal(err.message, embed ? data.error.message : zh.error.api.workspaceCreationDisabled)
      assert.equal(err.error, data.error)
      assert.equal(err.success, false)
      assert.equal(err.$httpStatus, status)
      return true
    })
  }
})

test('generic quota errors retain the administrator action rather than suggesting a later retry', async () => {
  const { rejectResponse } = loadInterceptor()
  const message = 'reached self-service workspace quota; contact administrator'
  await assert.rejects(rejectResponse({ config: { url: '/tenants' }, response: {
    status: 429, data: { error: { code: 1006, message, details: { limit: 3 } } },
  } }), (err: any) => {
    assert.equal(err.message, message)
    assert.equal(err.error.details.limit, 3)
    return true
  })
})

test('unknown, generic validation and untyped errors preserve actionable server messages', async () => {
  const { rejectResponse } = loadInterceptor()
  const details = { field: 'temperature', allowed: [0, 2] }
  for (const code of [1000, 1001, 1002, 1003, 1005, 1006, 1007, 1008, 1010, 2400, 9999, '2005']) {
    const data = { error: { code, message: 'temperature must be <= 2', details } }
    await assert.rejects(rejectResponse({ config: { url: '/agents' }, response: { status: 400, data } }), (err: any) => {
      assert.equal(err.message, data.error.message)
      assert.equal(err.error, data.error)
      return true
    })
  }
  for (const data of ['raw failure', { error: 'legacy failure' }, { message: 'top-level failure' }, null]) {
    await assert.rejects(rejectResponse({ config: { url: '/agents' }, response: { status: 400, data } }), (err: any) => {
      const expected = typeof data === 'string' ? data : data?.error || data?.message
      assert.equal(err.message, expected)
      return true
    })
  }
  await assert.rejects(rejectResponse({ config: { url: '/agents' }, response: { status: 400, data: {
    message: 'top-level legacy precedence', error: { code: 9999, message: 'nested message' },
  } } }), (err: any) => {
    assert.equal(err.message, 'top-level legacy precedence')
    return true
  })
})

test('JSON download failures are decoded before applying typed localization', async () => {
  const { rejectResponse } = loadInterceptor()
  const body = new Blob([JSON.stringify({ error: { code: 2002, message: 'workspace inactive' } })])
  await assert.rejects(rejectResponse({ config: { url: '/downloads' }, response: { status: 403, data: body } }), (err: any) => {
    assert.equal(err.message, zh.error.api.workspaceInactive)
    assert.equal(err.error.code, 2002)
    return true
  })
})

test('every supported numeric code resolves to a message in all six main locales', async () => {
  const codes = [2000, 2001, 2002, 2005, 2100, 2101, 2102, 2103]
  for (const locale of ['en-US', 'zh-CN', 'zh-TW', 'ru-RU', 'ko-KR', 'ja-JP']) {
    const { default: messages } = await import(`../i18n/locales/${locale}/common.ts`)
    const i18n = createI18n({ legacy: false, locale, messages: { [locale]: messages } })
    for (const code of codes) {
      const message = localizedApiErrorMessage({ error: { code } }, key => i18n.global.t(key))
      assert.equal(typeof message, 'string', `${locale}: ${code}`)
      assert.ok(message && !message.startsWith('error.api.'), `${locale}: ${code}`)
    }
  }
})
