import test from 'node:test'
import assert from 'node:assert/strict'
import type { AuditLog } from '@/api/tenant/audit-log'
import {
  appendAuditRows,
  auditQueryParams,
  AUDIT_MAX_ROWS,
  AUDIT_PAGE_SIZE,
} from './auditLogList'

function row(id: number): AuditLog {
  return { id } as unknown as AuditLog
}

test('auditQueryParams sends only the active filters', () => {
  assert.deepEqual(auditQueryParams({}), { limit: AUDIT_PAGE_SIZE })
  assert.deepEqual(
    auditQueryParams(
      { action: 'system.queue_task_run_now', outcome: 'success', actor: '  api_platform:1 ' },
      42,
    ),
    {
      limit: AUDIT_PAGE_SIZE,
      after_id: 42,
      action: 'system.queue_task_run_now',
      outcome: 'success',
      actor: 'api_platform:1',
    },
  )
  assert.deepEqual(auditQueryParams({ actor: '   ' }), { limit: AUDIT_PAGE_SIZE })
})

test('appendAuditRows keeps the newest rows and flags the cap', () => {
  const first = appendAuditRows([], Array.from({ length: 50 }, (_, i) => row(i)), 100)
  assert.equal(first.rows.length, 50)
  assert.equal(first.capped, false)

  const second = appendAuditRows(first.rows, Array.from({ length: 50 }, (_, i) => row(50 + i)), 100)
  assert.equal(second.rows.length, 100)
  assert.equal(second.capped, true)

  const third = appendAuditRows(second.rows, [row(999)], 100)
  assert.equal(third.rows.length, 100)
  assert.equal(third.rows[99].id, 99)
  assert.equal(third.capped, true)
})

test('default cap is a whole number of pages', () => {
  assert.equal(AUDIT_MAX_ROWS % AUDIT_PAGE_SIZE, 0)
})
