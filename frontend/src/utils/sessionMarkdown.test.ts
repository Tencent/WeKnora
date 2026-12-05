import assert from 'node:assert/strict'
import test from 'node:test'
import { buildSessionMarkdown, collectAllSessionMessages } from './sessionMarkdown'

const labels = {
  sessionId: 'Session ID',
  exportedAt: 'Exported at',
  user: 'User',
  assistant: 'Assistant',
  attachments: 'Attachments',
  references: 'References',
}

test('collectAllSessionMessages walks backwards and returns chronological unique messages', async () => {
  const pages: Record<string, any[]> = {
    '': [
      { id: '3', role: 'user', content: 'new question', created_at: '2026-01-03T00:00:00Z' },
      { id: '4', role: 'assistant', content: 'new answer', created_at: '2026-01-04T00:00:00Z' },
    ],
    '2026-01-03T00:00:00Z': [
      { id: '1', role: 'user', content: 'old question', created_at: '2026-01-01T00:00:00Z' },
      { id: '2', role: 'assistant', content: 'old answer', created_at: '2026-01-02T00:00:00Z' },
    ],
    '2026-01-01T00:00:00Z': [],
  }

  const result = await collectAllSessionMessages(async (beforeTime) => pages[beforeTime], 2)
  assert.deepEqual(result.map((message) => message.id), ['1', '2', '3', '4'])
})

test('copying a session rejects a full page that cannot advance the history cursor', async () => {
  const page = [{ id: 'm', role: 'user', created_at: '2026-01-01T00:00:00Z' }]
  await assert.rejects(collectAllSessionMessages(async () => page, 1), /cursor/)
})

function mockSessionHistory(size: number) {
  const messages = Array.from({ length: size }, (_, index) => ({
    id: String(index),
    role: 'user',
    created_at: new Date(Date.UTC(2026, 0, 1) + index * 1000).toISOString(),
  }))
  const limits: number[] = []
  let end = messages.length
  return {
    messages,
    limits,
    fetchPage: async (beforeTime: string, limit: number) => {
      assert.equal(beforeTime, messages[end]?.created_at ?? '')
      limits.push(limit)
      const start = Math.max(0, end - limit)
      const page = messages.slice(start, end)
      end = start
      return page
    },
  }
}

test('exactly 50,000 messages are complete after one empty probe', async () => {
  const { messages, limits, fetchPage } = mockSessionHistory(50_000)
  assert.deepEqual(await collectAllSessionMessages(fetchPage), messages)
  assert.deepEqual(limits, [...Array(500).fill(100), 1])
})

test('50,001 messages reject export after one non-empty probe', async () => {
  const { limits, fetchPage } = mockSessionHistory(50_001)
  await assert.rejects(collectAllSessionMessages(fetchPage), { name: 'SessionHistoryExportLimitError' })
  assert.deepEqual(limits, [...Array(500).fill(100), 1])
})

test('a short final page needs no probe even at the page cap', async () => {
  const { messages, limits, fetchPage } = mockSessionHistory(3)
  assert.deepEqual(await collectAllSessionMessages(fetchPage, 2, 2), messages)
  assert.deepEqual(limits, [2, 2])
})

test('a failed probe does not return an unverified export', async () => {
  const { fetchPage } = mockSessionHistory(2)
  const failure = new Error('message request failed')
  await assert.rejects(collectAllSessionMessages(async (beforeTime, limit) => {
    if (limit === 1) throw failure
    return fetchPage(beforeTime, limit)
  }, 2, 1), failure)
})

test('buildSessionMarkdown exports visible conversation content without internal citation tags', () => {
  const markdown = buildSessionMarkdown({
    sessionId: 'session-1',
    title: 'Example chat',
    exportedAt: '2026-01-05T00:00:00Z',
    labels,
    messages: [
      {
        role: 'user',
        content: 'Read this file',
        attachments: [{ file_name: 'notes.md' }],
      },
      {
        role: 'assistant',
        content: 'Done. <kb doc="notes.md" chunk_id="1" />',
        knowledge_references: [
          { knowledge_title: 'Notes', knowledge_source: 'https://example.com/notes' },
          { knowledge_title: 'Notes', knowledge_source: 'https://example.com/notes' },
        ],
      },
      { role: 'system', content: 'hidden system prompt' },
    ],
  })

  assert.match(markdown, /^# Example chat/)
  assert.match(markdown, /## User\n\nRead this file/)
  assert.match(markdown, /### Attachments\n\n- notes\.md/)
  assert.match(markdown, /## Assistant\n\nDone\./)
  assert.match(markdown, /- \[Notes\]\(https:\/\/example\.com\/notes\)/)
  assert.doesNotMatch(markdown, /<kb/)
  assert.doesNotMatch(markdown, /hidden system prompt/)
  assert.equal(markdown.match(/\[Notes\]/g)?.length, 1)
})


for (const role of ['user', 'assistant'] as const) {
  for (const [description, content] of [
    ['Markdown hard breaks', 'First line  \nSecond line'],
    ['fenced code whitespace', '```python\nvalue = """first  \nsecond\t\n"""\n```'],
  ]) {
    test(`buildSessionMarkdown preserves ${description} in ${role} messages`, () => {
      const markdown = buildSessionMarkdown({
        sessionId: 'session-1',
        title: 'Example chat',
        labels,
        messages: [{ role, content: `\n${content}\n` }],
      })

      assert.ok(markdown.endsWith(`## ${labels[role]}\n\n${content}\n`))
    })
  }
}

test('export messages sort by instants across fractional timestamps and timezone offsets', async () => {
  const messages = [
    { id: 'late', role: 'assistant', created_at: '2026-01-01T00:00:00.100Z' },
    { id: 'early', role: 'user', created_at: '2026-01-01T00:00:00Z' },
    { id: 'earliest', role: 'user', created_at: '2026-01-01T08:59:59+09:00' },
  ]
  const result = await collectAllSessionMessages(async () => messages)
  assert.deepEqual(result.map(message => message.id), ['earliest', 'early', 'late'])
})

test('equal instants use role ordering even with different timestamp representations', async () => {
  const result = await collectAllSessionMessages(async () => [
    { id: 'answer', role: 'assistant', created_at: '2026-01-01T00:00:00Z' },
    { id: 'question', role: 'user', created_at: '2026-01-01T08:00:00+08:00' },
  ])
  assert.deepEqual(result.map(message => message.id), ['question', 'answer'])
})


test('export ordering preserves RFC3339Nano precision below a millisecond', async () => {
  const result = await collectAllSessionMessages(async () => [
    { id: 'later-user', role: 'user', created_at: '2026-01-01T00:00:00.000000200Z' },
    { id: 'earlier-assistant', role: 'assistant', created_at: '2026-01-01T00:00:00.000000100Z' },
  ])
  assert.deepEqual(result.map(message => message.id), ['earlier-assistant', 'later-user'])
})

test('missing and invalid export timestamps have a deterministic fallback', async () => {
  const result = await collectAllSessionMessages(async () => [
    { id: 'valid', role: 'user', created_at: '2026-01-01T00:00:00Z' },
    { id: 'invalid', role: 'user', created_at: 'not-a-date' },
    { id: 'missing', role: 'assistant' },
  ])
  assert.deepEqual(result.map(message => message.id), ['missing', 'invalid', 'valid'])
})

test('export keeps citation-shaped examples in the original user question', () => {
  const content = 'What does `<kb doc="manual" />` mean?'
  const output = buildSessionMarkdown({ sessionId: 's', title: 'Help', labels, messages: [{ role: 'user', content }] })
  assert.ok(output.includes(content))
})

function opaqueHistory(size: number) {
  const messages = Array.from({ length: size }, (_, index) => ({
    id: String(index), role: index % 2 === 0 ? 'user' : 'assistant',
    created_at: new Date(Date.UTC(2026, 11, 2) + Math.floor(index / 2) * 1000).toISOString(),
  }))
  const calls: { beforeTime: string; limit: number; cursor?: string }[] = []
  let end = size
  return {
    messages, calls,
    fetchPage: async (beforeTime: string, limit: number, cursor?: string) => {
      calls.push({ beforeTime, limit, cursor })
      assert.equal(beforeTime, '', 'opaque continuation must not resend a time filter')
      assert.equal(cursor, end === size ? undefined : `opaque-${end}`)
      const start = Math.max(0, end - limit)
      const data = messages.slice(start, end)
      end = start
      return { data, next_cursor: start === 0 ? '' : `opaque-${start}` }
    },
  }
}

test('opaque export retains all 201 messages when equal-time pairs cross 100-row boundaries', async () => {
  const h = opaqueHistory(201)
  const messages = await collectAllSessionMessages(h.fetchPage)
  assert.deepEqual(messages, h.messages)
  assert.deepEqual(h.calls.map(call => call.limit), [100, 100, 100])
})

test('opaque continuation is authoritative for short pages and explicit EOF', async () => {
  const calls: (string | undefined)[] = []
  const messages = await collectAllSessionMessages(async (beforeTime, _limit, cursor) => {
    assert.equal(beforeTime, '')
    calls.push(cursor)
    return cursor === undefined
      ? { data: [{ id: 'newer', created_at: '2026-12-02T01:00:00Z' }], next_cursor: 'older' }
      : { data: [{ id: 'older', created_at: '2026-12-02T01:00:00Z' }], next_cursor: '' }
  }, 20)
  assert.equal(messages.length, 2)
  assert.deepEqual(calls, [undefined, 'older'])
})

test('opaque exact-fit EOF at the page cap never probes the latest page again', async () => {
  const h = opaqueHistory(4)
  assert.deepEqual(await collectAllSessionMessages(h.fetchPage, 2, 2), h.messages)
  assert.deepEqual(h.calls.map(call => call.limit), [2, 2])
})

test('opaque export cap probes one older message using the continuation token', async () => {
  const h = opaqueHistory(5)
  await assert.rejects(collectAllSessionMessages(h.fetchPage, 2, 2), { name: 'SessionHistoryExportLimitError' })
  assert.deepEqual(h.calls.map(call => call.limit), [2, 2, 1])
  assert.equal(h.calls[2]?.cursor, 'opaque-1')
})

test('a failed opaque cap probe rejects rather than returning a partial export', async () => {
  const h = opaqueHistory(3)
  const failure = new Error('probe failed')
  await assert.rejects(collectAllSessionMessages(async (beforeTime, limit, cursor) => {
    if (limit === 1) throw failure
    return h.fetchPage(beforeTime, limit, cursor)
  }, 2, 1), failure)
})

for (const next of [undefined, null, 0, 'first']) {
  test(`opaque exports reject lost, malformed or stalled metadata: ${String(next)}`, async () => {
    let call = 0
    await assert.rejects(collectAllSessionMessages(async () => ({
      data: [{ id: String(++call), created_at: '2026-12-02T01:00:00Z' }],
      next_cursor: call === 1 ? 'first' : next,
    }), 1), /cursor/i)
  })
}

test('opaque exports reject a cursor cycle even when each timestamp changes', async () => {
  const tokens = ['first', 'second', 'first']
  let call = 0
  await assert.rejects(collectAllSessionMessages(async () => ({
    data: [{ id: String(call), created_at: `2026-12-02T01:00:0${3 - call}Z` }],
    next_cursor: tokens[call++],
  }), 1), /cursor/i)
})

test('opaque exports reject an empty page advertising more history instead of claiming completion', async () => {
  let count = 0
  await assert.rejects(collectAllSessionMessages(async () => ++count === 1
    ? { data: [{ id: 'latest', created_at: 'same' }], next_cursor: 'older' }
    : { data: [], next_cursor: 'ghost' }), /cursor/i)
  assert.equal(count, 2)
})
