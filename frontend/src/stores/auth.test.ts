import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createPinia } from 'pinia'

// Minimal localStorage stand-in: the auth store keeps the selected tenant
// name in localStorage, and currentTenantName / the bottom-left menu prefer
// that cache over the authoritative membership list. Renaming a space used
// to refresh memberships without touching the cache, so the old name kept
// showing until the user manually switched spaces again.
const storage = new Map<string, string>()
const localStorageStub = {
  getItem: (k: string) => storage.get(k) ?? null,
  setItem: (k: string, v: string) => void storage.set(k, String(v)),
  removeItem: (k: string) => void storage.delete(k),
  clear: () => storage.clear(),
}

let server: ViteDevServer
let useAuthStore: typeof import('./auth').useAuthStore

before(async () => {
  globalThis.localStorage = localStorageStub as unknown as Storage
  ;(globalThis as unknown as { window: unknown }).window = {
    __RUNTIME_CONFIG__: {},
    location: { href: 'http://localhost/', pathname: '/', search: '', hash: '', origin: 'http://localhost' },
    navigator: { userAgent: 'node-test' },
    addEventListener() {},
    removeEventListener() {},
  }
  server = await createServer({
    configFile: false,
    plugins: [{
      name: 'auth-store-test-stubs',
      enforce: 'pre',
      resolveId(id) {
        if (id.startsWith('tdesign-vue-next/es/')) return '\0stub:tdesign-message'
        const stubs = [
          '@/i18n', '@/composables/useFont', '@/composables/useTheme',
          '@/composables/preferenceStorage', '@/api/agent', '@/api/auth',
          '@/utils/authRefresh', '@/utils/security', '@/stores/sequencedRefresh',
          '@/stores/chatResources', '@/stores/editorResources', '@/stores/organization',
        ]
        return stubs.includes(id) ? `\0stub:${id}` : null
      },
      load(id) {
        if (!id.startsWith('\0stub:')) return null
        const target = id.slice(6)
        const stubs: Record<string, string> = {
          'tdesign-message': 'export const MessagePlugin = { success() {}, error() {}, warning() {}, info() {} }; export default {}',
          '@/i18n': 'export default { global: { t: (k: string) => k } }',
          '@/composables/useFont': 'export function reloadFontFromStorage() {}',
          '@/composables/useTheme': 'export function reloadThemeFromStorage() {}',
          '@/composables/preferenceStorage': `export function safeRemoveItem() {}
            export function userKey() { return 'test-user' }
            export function resetMigrationLatch() {}`,
          '@/api/agent': 'export const BUILTIN_QUICK_ANSWER_ID = "builtin-quick-answer"',
          '@/api/auth': 'export function userInfoFromApi(u) { return u }',
          '@/utils/authRefresh': 'export function invalidateAuthRefresh() {}',
          '@/utils/security': 'export function clearProtectedFileCache() {}',
          '@/stores/sequencedRefresh': 'export function createSequencedRefresh() { return async () => {} }',
          '@/stores/chatResources': 'export function useChatResourcesStore() { return { invalidate() {} } }',
          '@/stores/editorResources': 'export function useEditorResourcesStore() { return { invalidate() {} } }',
          '@/stores/organization': 'export function useOrganizationStore() { return { clearState() {} } }',
        }
        return stubs[target]
      },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: { alias: { '@': fileURLToPath(new URL('../', import.meta.url)) } },
    server: { middlewareMode: true, hmr: false },
    ssr: { noExternal: ['tdesign-vue-next'] },
    appType: 'custom',
  })
  ;({ useAuthStore } = await server.ssrLoadModule('/src/stores/auth.ts'))
})
after(async () => { await server?.close() })

test('a membership rename of the selected tenant refreshes the display cache', () => {
  const store = useAuthStore(createPinia())
  store.setSelectedTenant(10001, '旧空间名')

  // The rename flow refreshes memberships with the new tenant_name...
  store.setMemberships([{ tenant_id: 10001, tenant_name: '新空间名', role: 'owner' }])

  assert.equal(store.selectedTenantName, '新空间名')
  assert.equal(localStorageStub.getItem('weknora_selected_tenant_name'), '新空间名')
  assert.equal(store.currentTenantName, '新空间名')
})

test('renaming a non-selected tenant leaves the selected cache alone', () => {
  const store = useAuthStore(createPinia())
  store.setSelectedTenant(1, '空间一')

  store.setMemberships([
    { tenant_id: 1, tenant_name: '空间一', role: 'owner' },
    { tenant_id: 2, tenant_name: '别的空间改名了', role: 'owner' },
  ])

  assert.equal(store.selectedTenantName, '空间一')
  assert.equal(localStorageStub.getItem('weknora_selected_tenant_name'), '空间一')
})
