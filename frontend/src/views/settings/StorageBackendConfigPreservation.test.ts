import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture, flush } from '../../test-utils/vueFixture'

test('editing an API-created backend preserves omitted config defaults', async (t) => {
  const writes: any[] = []
  const { vm } = fixture(t).component(new URL('./StorageBackendSettings.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {}, warning() {} }, DialogPlugin: {} },
    'tdesign-icons-vue-next': { AddIcon: {} },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true }) },
    './providerLogos': { providerLogo: () => null },
    '@/api/storage-backend': {
      listStorageBackends: async () => ({ data: [] }),
      listStorageBackendTypes: async () => ({ data: ['s3', 'minio'] }),
      updateStorageBackend: async (id: string, body: any) => writes.push(JSON.parse(JSON.stringify({ id, ...body }))),
    },
  })
  await flush()
  for (const provider of ['s3', 'minio']) {
    const config = { endpoint: 'storage.example.com:9000', bucket_name: 'documents',
      access_key_id: '******', secret_access_key: '******' }
    vm.openEdit({ id: provider, name: 'Original', provider, source: 'user', config })
    vm.form.name = 'Renamed'
    await vm.save()
    assert.deepEqual(writes.at(-1).config, config, `${provider}: renaming must preserve the saved configuration`)
    assert.equal(writes.at(-1).name, 'Renamed')
  }
})
