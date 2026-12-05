import assert from 'node:assert/strict'
import test from 'node:test'

import { displayStoredSessionTitle, normalizeSessionTitleDraft } from './sessionTitleEdit.ts'

test('normalizeSessionTitleDraft trims whitespace and collapses inner runs', () => {
  assert.equal(normalizeSessionTitleDraft('  Quarterly   summary\t review  '), 'Quarterly summary review')
})

test('normalizeSessionTitleDraft rejects blank titles after trimming', () => {
  assert.equal(normalizeSessionTitleDraft(' \n\t '), '')
})

test('normalizeSessionTitleDraft caps long titles at 80 characters', () => {
  const input = 'x'.repeat(90)
  assert.equal(normalizeSessionTitleDraft(input), 'x'.repeat(80))
})

test('displayStoredSessionTitle unwraps only a legacy object with one nonempty string title', () => {
  assert.equal(displayStoredSessionTitle(' { "title": " Quarter \\"Q1\\" notes " } '), 'Quarter "Q1" notes')
  for (const title of [
    'A plain title', '{"title":"", "type":"object"}', '{"title":"   "}', '{"title":12}',
    '{"title":"literal","format":"json"}', '[{"title":"array"}]', '{"title":"incomplete"',
    'Read {"title":"example"}', '{"type":"object"}',
  ]) {
    assert.equal(displayStoredSessionTitle(title), title)
  }
})
