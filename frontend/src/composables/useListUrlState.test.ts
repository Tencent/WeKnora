import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../test-utils/vueFixture'

const source = readFileSync(new URL('./useListUrlState.ts', import.meta.url), 'utf8')

test('query, access, status and sorting round-trip together without losing other URL parameters', async t => {
  const f = fixture(t)
  const route = vue.reactive({ path: '/platform/knowledge-bases', query: {
    q: 'SSL', access: 'readonly', status: 'processing', sort: 'name_asc', keep: 'external',
  } as Record<string, string> })
  const replacements: any[] = []
  const mod = f.evaluate(source, {
    vue,
    'vue-router': {
      useRoute: () => route,
      useRouter: () => ({ replace: async (target: any) => { replacements.push(target); route.query = target.query } }),
    },
  })
  let state: any
  f.mount({ setup: () => {
    state = mod.useListUrlState({ defaultScope: 'all', extra: {
      access: { default: 'all', allowed: ['all', 'readonly'] },
      status: { default: 'all', allowed: ['all', 'processing'] },
      sort: { default: 'updated_desc', allowed: ['updated_desc', 'name_asc'] },
    } })
    return {}
  } })
  assert.equal(state.query.value, 'SSL')
  assert.equal(state.extra.access.value, 'readonly')
  state.query.value = ''
  state.extra.access.value = 'all'
  state.extra.status.value = 'all'
  state.extra.sort.value = 'updated_desc'
  await flush()
  assert.equal(replacements.length, 1)
  assert.deepEqual({ ...route.query }, { keep: 'external' })
  route.query = { q: 'Proxy', access: 'invalid', status: 'processing', sort: 'name_asc' }
  await flush()
  assert.equal(state.query.value, 'Proxy')
  assert.equal(state.extra.access.value, 'all')
  assert.equal(state.extra.status.value, 'processing')
  assert.equal(state.extra.sort.value, 'name_asc')
})
