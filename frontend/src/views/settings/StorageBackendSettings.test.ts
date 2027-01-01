import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture, flush } from '../../test-utils/vueFixture'

test('testing an edited backend sends the current form without saving it', async (t) => {
  const tests: unknown[] = []
  const { vm } = fixture(t).component(new URL('./StorageBackendSettings.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {}, warning() {} }, DialogPlugin: {} },
    'tdesign-icons-vue-next': { AddIcon: {} },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true }) },
    './providerLogos': { providerLogo: () => null },
    '@/api/storage-backend': {
      listStorageBackends: async () => ({ data: [] }),
      listStorageBackendTypes: async () => ({ data: ['s3'] }),
      testStorageBackendByID: async (id: string, config: unknown) => {
        tests.push(JSON.parse(JSON.stringify({ id, config })))
        return { success: true }
      },
      testStorageBackend: async (form: unknown) => {
        tests.push(JSON.parse(JSON.stringify(form)))
        return { success: true }
      },
      updateStorageBackend: () => assert.fail('a test must not save the backend'),
    },
  })
  await flush()
  const backend = { id: 'storage', name: 'Documents', provider: 's3', source: 'user', config: {
    endpoint: 'https://storage.example.com', bucket_name: 'documents',
    access_key_id: '******', secret_access_key: '******',
  } }
  vm.openEdit(backend)
  vm.form.config.access_key_id = 'new-key'
  await vm.testRaw()
  assert.equal(tests.length, 1)
  assert.equal((tests[0] as any).id, 'storage')
  assert.equal((tests[0] as any).config?.access_key_id, 'new-key')
  assert.equal((tests[0] as any).config?.secret_access_key, '******')
  assert.equal(backend.config.access_key_id, '******')

  vm.openCreate()
  vm.form.name = 'New storage'
  await vm.testRaw()
  assert.equal((tests[1] as any).name, 'New storage')
  assert.equal((tests[1] as any).id, undefined)

  await vm.testSaved(backend)
  assert.equal((tests[2] as any).id, 'storage')
  assert.equal((tests[2] as any).config, undefined, 'card action still tests saved credentials')
})
