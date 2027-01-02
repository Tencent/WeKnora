import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { flush, fixture as vueFixture } from '../../test-utils/vueFixture.ts'
import * as auditLogList from './auditLogList.ts'

interface AuditRow {
  id: number
  action: string
  outcome: string
  actor_user_id: string
  created_at: string
}

function rows(start: number, count: number): AuditRow[] {
  return Array.from({ length: count }, (_, i) => ({
    id: start + i,
    action: 'system.queue_task_run_now',
    outcome: 'success',
    actor_user_id: 'api_platform:1',
    created_at: '2026-12-22T01:39:00Z',
  }))
}

async function fixture(t: TestContext) {
  const calls: Record<string, unknown>[] = []
  let data: AuditRow[] = []
  let nextCursor = 0
  const { vm, close } = vueFixture(t).component(
    new URL('./SystemAuditLog.vue', import.meta.url),
    {
      'vue-i18n': {
        useI18n: () => ({
          t: (key: string) => key,
          te: () => false,
          tm: () => ({ 'system.queue_task_run_now': 'run now' }),
          locale: { value: 'en-US' },
        }),
      },
      '@/api/system': {
        listSystemAuditLog: async (params: Record<string, unknown>) => {
          calls.push(params)
          return { success: true, data, next_cursor: nextCursor }
        },
      },
      '@/i18n/auditActionRegistry': {
        AUDIT_ACTION_I18N_ROOTS: { systemGlobal: 'system.globalSettings.audit.action' },
      },
      '@/i18n/auditActionLabel': {
        auditActionLabel: (_ctx: unknown, _root: string, action: string) => action,
      },
      '@/stores/auth': { useAuthStore: () => ({ user: null }) },
      './auditLogList': auditLogList,
    },
  )
  await flush()
  return {
    vm,
    calls,
    close,
    respond(list: AuditRow[], cursor = 0) {
      data = list
      nextCursor = cursor
    },
  }
}

test('mounts with an unfiltered first page', async t => {
  const f = await fixture(t)
  try {
    assert.equal(f.calls.length, 1)
    assert.deepEqual(f.calls[0], { limit: auditLogList.AUDIT_PAGE_SIZE })
  } finally {
    f.close()
  }
})

test('filters are sent and reset the cursor', async t => {
  const f = await fixture(t)
  try {
    f.respond(rows(0, 50), 77)
    await f.vm.reloadAuditLog()
    await f.vm.loadAuditLog(false)
    assert.equal(f.calls.at(-1)?.after_id, 77)

    f.vm.auditFilters.action = 'system.queue_task_run_now'
    f.vm.auditActorDraft = ' api_platform:1 '
    f.vm.applyActorFilter()
    await flush()

    const last = f.calls.at(-1)
    assert.equal(last?.action, 'system.queue_task_run_now')
    assert.equal(last?.actor, 'api_platform:1')
    assert.equal(last?.after_id, undefined)
  } finally {
    f.close()
  }
})

test('retained rows are capped and can load older events', async t => {
  const f = await fixture(t)
  try {
    f.respond(rows(0, 50), 100)
    await f.vm.reloadAuditLog()
    for (let i = 1; i < 10; i++) {
      f.respond(rows(i * 50, 50), 100 + i)
      await f.vm.loadAuditLog(false)
    }
    assert.equal(f.vm.auditEntries.length, auditLogList.AUDIT_MAX_ROWS)
    assert.equal(f.vm.auditCapped, true)

    const before = f.calls.length
    await f.vm.loadAuditLog(false)
    assert.equal(f.calls.length, before, 'auto-load stays paused at the cap')

    f.respond(rows(500, 20), 0)
    await f.vm.loadOlderAuditPage()
    assert.equal(f.calls.at(-1)?.after_id, 109)
    assert.deepEqual(f.vm.auditEntries.map((r: { id: number }) => r.id), rows(500, 20).map(r => r.id))
    assert.equal(f.vm.auditCapped, false)
  } finally {
    f.close()
  }
})

test('loading older events keeps the current rows when the next page is empty', async t => {
  const f = await fixture(t)
  try {
    f.respond(rows(0, 50), 100)
    await f.vm.reloadAuditLog()
    for (let i = 1; i < 10; i++) {
      f.respond(rows(i * 50, 50), 100 + i)
      await f.vm.loadAuditLog(false)
    }
    assert.equal(f.vm.auditCapped, true)
    const beforeIds = f.vm.auditEntries.map((r: { id: number }) => r.id)

    f.respond([], 0)
    await f.vm.loadOlderAuditPage()
    assert.deepEqual(f.vm.auditEntries.map((r: { id: number }) => r.id), beforeIds)
    assert.equal(f.vm.auditCapped, false)
    assert.equal(f.vm.auditHasMore, false)
  } finally {
    f.close()
  }
})
