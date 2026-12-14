import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import axios, { type AxiosRequestConfig } from 'axios'
import ts from 'typescript'

const compiled = ts.transpileModule(readFileSync(new URL('./index.ts', import.meta.url), 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

function fixture() {
  const calls: AxiosRequestConfig[] = []
  const api: Record<string, any> = {}
  function write(url: string, data: unknown, config?: AxiosRequestConfig) {
    calls.push({ url, data, ...config })
    return Promise.resolve({})
  }
  runInNewContext(compiled, {
    exports: api,
    require: () => ({
      get(url: string, config?: AxiosRequestConfig) { calls.push({ url, ...config }) },
      post: write,
      put: write,
    }),
  })
  return { api, calls }
}

test('WeCom Drive sends opaque cursors and search terms only on the paged resource API', () => {
  const { api, calls } = fixture()
  const { signal } = new AbortController()
  const parent = 'search:设计 & QA #1'
  api.listResourcePage('source', 'spaces', undefined, signal)
  api.listResourcePage('source', parent, 'a+/=&b', signal)
  api.listResources('source', parent)
  const [first, next, legacy] = calls.map(config => new URL(axios.getUri(config), 'https://example.com'))
  assert.equal(first.pathname, '/api/v1/datasource/source/resources')
  assert.equal(first.search, '?parent_id=spaces&page_size=100')
  assert.equal(next.searchParams.get('parent_id'), parent)
  assert.equal(next.searchParams.get('cursor'), 'a+/=&b')
  assert.equal(next.searchParams.get('page_size'), '100')
  assert.equal(calls[1].signal, signal)
  assert.equal(calls[1].timeout, 120000)
  assert.deepEqual([...legacy.searchParams], [['parent_id', parent]])
})

test('only WeCom Drive waits for rate-limit retries on connection checks and validated writes', async () => {
  for (const type of ['wecom_drive', 'gitlab']) {
    const { api, calls } = fixture()
    await api.validateConnection('source', type)
    await api.validateCredentials(type, {})
    await api.createDataSource({ type })
    await api.updateDataSource('source', { type })
    await api.putDataSourceCredentials('source', {}, type)
    await api.resumeDataSource('source', type)
    assert.deepEqual(calls.map(c => c.timeout), Array(6).fill(type === 'wecom_drive' ? 120000 : undefined))
  }
})
