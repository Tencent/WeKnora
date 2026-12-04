import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as vue from 'vue'
import * as pinia from 'pinia'
import { fixture } from '../../test-utils/vueFixture'

test('global entry never inherits the previous knowledge-base search scope', t => {
  const f = fixture(t)
  const module = f.evaluate(readFileSync(new URL('../../stores/commandPalette.ts', import.meta.url), 'utf8'), {
    vue, pinia, './auth': { useAuthStore: () => ({ user: { id: 'reader' }, effectiveTenantId: 1 }) },
  })
  const store = module.useCommandPaletteStore(pinia.createPinia())
  t.after(() => store.$dispose())
  store.openPalette('SSL Proxy', { scope: 'current' })
  assert.equal(store.initialScope, 'current')
  assert.equal(store.initialQuery, 'SSL Proxy')
  assert.equal(store.open, true)
  store.closePalette()
  assert.equal(store.initialQuery, '')
  assert.equal(store.initialScope, 'all')
  store.openPalette('SSL代理')
  assert.equal(store.initialScope, 'all')
  assert.equal(store.initialQuery, 'SSL代理')
})

test('collapsed library name filter stays visible in the count and resets with the other filters', t => {
  const f = fixture(t)
  const { vm } = f.component(new URL('../KnowledgeFilterBar.vue', import.meta.url), {}, {
    query: 'SSL Proxy', access: 'all', status: 'all', sort: 'updated_desc',
    accessOptions: [], statusOptions: [],
  })
  assert.equal(vm.activeCount, 1)
  const events: Array<[string, unknown]> = []
  vm.$.emit = (name: string, value: unknown) => { events.push([name, value]) }
  vm.clear()
  assert.deepEqual(events, [
    ['update:query', ''], ['update:access', 'all'], ['update:status', 'all'],
  ])
})
