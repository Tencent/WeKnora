import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import * as knowledgeUsageFormat from '../../utils/knowledgeUsageFormat.ts'

const overview = {
  timezone: 'Asia/Shanghai',
  from: '2026-12-01',
  to: '2026-12-30',
  summary: {
    workspace_count: 1,
    knowledge_base_count: 1,
    document_total: 2,
    active_document_total: 1,
    zero_usage_total: 1,
    retrieve_requests: 3,
    retrieve_chunk_hits: 3,
    cited_answers: 1,
    cited_chunks: 1,
  },
  workspaces: [{ tenant_id: 1, tenant_name: 'Alpha' }],
  items: [{
    tenant_id: 1,
    tenant_name: 'Alpha',
    knowledge_base_id: 'kb',
    knowledge_base_name: 'Ops',
    document_total: 2,
    active_document_total: 1,
    zero_usage_total: 1,
    retrieve_requests: 3,
    retrieve_chunk_hits: 3,
    cited_answers: 1,
    cited_chunks: 1,
    last_used_at: '2026-12-22T20:30:00Z',
  }],
  total: 1,
  page: 1,
  page_size: 20,
}

const detail = {
  knowledge_base_id: 'kb',
  from: '2026-12-01',
  to: '2026-12-30',
  timezone: 'Asia/Shanghai',
  tenant_id: 1,
  tenant_name: 'Alpha',
  knowledge_base_name: 'Ops',
  top: [],
  zero_usage: [],
  zero_usage_total: 1,
  document_total: 2,
  active_document_total: 1,
  trend: [],
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

function dependencies(overrides: Record<string, unknown> = {}) {
  return {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: { value: 'en-US' } }) },
    '@/utils/knowledgeUsageFormat': knowledgeUsageFormat,
    '@/api/system/knowledgeUsage': {
      listSystemKnowledgeUsage: async () => ({ data: overview }),
      getSystemKnowledgeUsageDetail: async () => ({ data: detail }),
      ...overrides,
    },
  }
}

test('admin knowledge usage loads overview, filters and drills into a KB with the admin endpoint', async t => {
  const f = fixture(t)
  const listCalls: any[] = []
  const detailCalls: any[] = []
  const { vm } = f.component(new URL('./KnowledgeUsage.vue', import.meta.url), dependencies({
    listSystemKnowledgeUsage: async (params: object) => {
      listCalls.push(JSON.parse(JSON.stringify(params)))
      return { data: overview }
    },
    getSystemKnowledgeUsageDetail: async (kbId: string, params: object) => {
      detailCalls.push({ kbId, params: JSON.parse(JSON.stringify(params)) })
      return { data: detail }
    },
  }))
  await flush()
  assert.equal(listCalls.length, 1)
  assert.equal(listCalls[0].page, 1)
  assert.equal(listCalls[0].sort, 'retrieve_requests')
  assert.equal('from' in listCalls[0], false)
  assert.equal(vm.filters.from, '2026-12-01')
  assert.equal(vm.filters.to, '2026-12-30')
  assert.equal(vm.overview.summary.retrieve_requests, 3)

  vm.filters.tenantId = '1'
  vm.filters.search = '  ops  '
  vm.filters.from = '2026-12-02'
  vm.filters.to = '2026-12-04'
  await vm.applyFilters()
  assert.deepEqual(listCalls[1], {
    sort: 'retrieve_requests', page: 1, page_size: 20,
    from: '2026-12-02', to: '2026-12-04', tenant_id: 1, search: 'ops',
  })

  await vm.openDetail(overview.items[0])
  assert.equal(vm.selected.knowledge_base_id, 'kb')
  assert.deepEqual(detailCalls[0], {
    kbId: 'kb',
    params: { top_limit: 50, from: '2026-12-02', to: '2026-12-04' },
  })
  assert.equal(vm.detail.knowledge_base_name, 'Ops')

  vm.detailFrom = '2026-12-03'
  vm.detailTo = '2026-12-05'
  vm.detailTopLimit = 100
  await vm.loadDetail(false)
  assert.deepEqual(detailCalls[1], {
    kbId: 'kb',
    params: { top_limit: 100, from: '2026-12-03', to: '2026-12-05' },
  })

  vm.backToList()
  assert.equal(vm.selected, null)
  assert.equal(vm.detail, null)
})

test('admin knowledge usage ignores stale overview and detail responses', async t => {
  const f = fixture(t)
  const firstList = deferred<any>()
  const secondList = deferred<any>()
  let listCount = 0
  const firstDetail = deferred<any>()
  const secondDetail = deferred<any>()
  let detailCount = 0
  const { vm } = f.component(new URL('./KnowledgeUsage.vue', import.meta.url), dependencies({
    listSystemKnowledgeUsage: () => (++listCount === 1 ? firstList.promise : secondList.promise),
    getSystemKnowledgeUsageDetail: () => (++detailCount === 1 ? firstDetail.promise : secondDetail.promise),
  }))
  const older = vm.applyFilters()
  secondList.resolve({ data: { ...overview, timezone: 'UTC' } })
  await older
  firstList.resolve({ data: { ...overview, timezone: 'Asia/Shanghai' } })
  await flush()
  assert.equal(vm.overview.timezone, 'UTC')

  const oldDetail = vm.openDetail(overview.items[0])
  const newDetail = vm.openDetail(overview.items[0])
  secondDetail.resolve({ data: { ...detail, timezone: 'UTC' } })
  await newDetail
  firstDetail.resolve({ data: { ...detail, timezone: 'Asia/Shanghai' } })
  await oldDetail
  assert.equal(vm.detail.timezone, 'UTC')
  assert.equal(vm.detailLoading, false)
})
