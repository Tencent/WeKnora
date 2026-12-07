import assert from 'node:assert/strict'
import test from 'node:test'
import { knowledgeExecutionLabel } from './knowledgeExecutionLabel'

test('pending execution labels distinguish compatibility, authorization and retry', () => {
  assert.equal(knowledgeExecutionLabel({ state: 'blocked', reason: 'document_format_unsupported' }), 'knowledgeStages.execution.format')
  assert.equal(knowledgeExecutionLabel({ state: 'blocked', reason: 'source_authorization_required' }), 'knowledgeStages.execution.authorization')
  assert.equal(knowledgeExecutionLabel({ state: 'blocked', reason: 'unknown' }), 'knowledgeStages.execution.verification')
  assert.equal(knowledgeExecutionLabel({ state: 'retrying' }), 'knowledgeStages.execution.retrying')
  for (const state of ['queued', 'waiting', 'running', 'stalled'] as const) assert.equal(knowledgeExecutionLabel({ state }), undefined)
  assert.equal(knowledgeExecutionLabel(), undefined)
})
