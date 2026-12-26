import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

const compiled = ts.transpileModule(readFileSync(new URL('./index.ts', import.meta.url), 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

test('getEmbedWikiPage uses the channel-scoped route, preserves slug separators, and sends Embed auth', async () => {
  const calls: Array<{ url: string; config: any }> = []
  const api: Record<string, any> = {}
  runInNewContext(compiled, {
    exports: api,
    require: (path: string) => {
      if (path === '@/utils/request') {
        return {
          get(url: string, config?: any) {
            calls.push({ url, config })
            return Promise.resolve({})
          },
          post() {},
          put() {},
          del() {},
        }
      }
      if (path === '@/utils/embedBaseUrl') {
        return { resolveEmbedBaseUrl: () => '' }
      }
      throw new Error(`unexpected import ${path}`)
    },
  })

  await api.getEmbedWikiPage('channel-1', 'ems_token', 'kb-1', 'entity/acme plan?')
  assert.equal(calls.length, 1)
  assert.equal(
    calls[0].url,
    '/api/v1/embed/channel-1/knowledgebase/kb-1/wiki/pages/entity/acme%20plan%3F',
  )
  assert.equal(calls[0].config.headers.Authorization, 'Embed ems_token')
})
