import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'

const source = readFileSync(new URL('./index.ts', import.meta.url), 'utf8')
const compiled = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

function loadEmbedApi() {
  const calls: Array<[string, any]> = []
  const exports: Record<string, any> = {}
  vm.runInNewContext(compiled, {
    exports,
    module: { exports },
    Blob,
    URL,
    URLSearchParams,
    setTimeout,
    clearTimeout,
    console,
    require(name: string) {
      if (name === '@/utils/request') {
        return {
          get: async () => ({}),
          post: async () => ({}),
          put: async () => ({}),
          del: async () => ({}),
          getDown: async (url: string, config: any) => {
            calls.push([url, config])
            return new Blob(['artifact'])
          },
        }
      }
      if (name === '@/utils/embedBaseUrl') {
        return { resolveEmbedBaseUrl: () => '' }
      }
      throw new Error(`Unexpected import: ${name}`)
    },
  })
  return { api: exports, calls }
}

test('downloadEmbedArtifact uses the channel-scoped route and embed session headers', async () => {
  const { api, calls } = loadEmbedApi()
  let blob: Blob | undefined
  try {
    blob = await api.downloadEmbedArtifact(
      'ch-1',
      'ems_tok',
      'sess-1',
      'msg-1',
      2,
      'sig-1',
      'visitor-1',
    )
  } catch (err) {
    console.error(err)
    throw err
  }

  assert.equal(blob?.size, 8)
  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [[
    '/api/v1/embed/ch-1/sessions/sess-1/messages/msg-1/artifacts/2/download',
    {
      headers: {
        Authorization: 'Embed ems_tok',
        'X-Embed-Session': 'sig-1',
        'X-Embed-Visitor': 'visitor-1',
      },
    },
  ]])
})

test('downloadEmbedArtifact omits an unsafe visitor header', async () => {
  const { api, calls } = loadEmbedApi()
  await api.downloadEmbedArtifact('ch-1', 'ems_tok', 'sess-1', 'msg-1', 0, 'sig-1', '访客')

  assert.deepEqual(JSON.parse(JSON.stringify(calls[0][1].headers)), {
    Authorization: 'Embed ems_tok',
    'X-Embed-Session': 'sig-1',
  })
})
