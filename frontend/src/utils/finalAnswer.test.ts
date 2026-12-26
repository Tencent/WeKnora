import assert from 'node:assert/strict'
import test from 'node:test'

import { collectDuplicateThinkingIds, thinkingEqualsAnswer } from './finalAnswer.ts'

const context = 'The reviewed request includes the complete supporting documents and all of the information needed for a decision. '
const conclusion = ' The next step is to record the decision in the case history and notify the requester using the established process.'
const decision = (content: string) => `${context}${content}${conclusion}`

for (const [name, thinking, answer] of [
  ['opposite decisions', 'The request is approved.', 'The request is rejected.'],
  ['different amounts', 'The total is $1,000.', 'The total is $9,000.'],
  ['different dates', 'The deadline is 2026-10-13.', 'The deadline is 2026-10-14.'],
  ['a negated conclusion', 'The request can proceed.', 'The request cannot proceed.'],
] as const) {
  test(`keeps long reasoning with ${name} distinct from the final answer`, () => {
    assert.equal(thinkingEqualsAnswer(decision(thinking), decision(answer)), false)
    assert.equal(thinkingEqualsAnswer(decision(answer), decision(thinking)), false)
  })
}

test('deduplicates identical short and long answers', () => {
  assert.equal(thinkingEqualsAnswer('Approved.', 'Approved.'), true)
  const answer = decision('The request is approved.')
  assert.equal(thinkingEqualsAnswer(answer, answer), true)
})

test('deduplicates whitespace differences throughout a long answer', () => {
  const answer = decision('The request is approved.')
  const streamed = `\n ${answer.replaceAll(' ', '\n\t ')} \n`
  assert.equal(thinkingEqualsAnswer(streamed, answer), true)
})

test('deduplicates the existing final-answer wrappers and completed think blocks', () => {
  const answer = decision('The request is approved.')
  for (const thinking of [
    `<answer>${answer}</answer>`,
    `<final_answer><answer>${answer}</answer></final_answer>`,
    `\`\`\`final_answer\n${answer}\n\`\`\``,
    `Final Answer: ${answer}`,
    `<think>Review the evidence before deciding.</think><answer>${answer}</answer>`,
  ]) {
    assert.equal(thinkingEqualsAnswer(thinking, answer), true)
  }
})

test('does not treat empty content or different short answers as duplicates', () => {
  assert.equal(thinkingEqualsAnswer('', ''), false)
  assert.equal(thinkingEqualsAnswer(' \n\t ', 'Approved.'), false)
  assert.equal(thinkingEqualsAnswer('<think>Reviewing.</think>', ''), false)
  assert.equal(thinkingEqualsAnswer('Approved.', 'Rejected.'), false)
})

test('collectDuplicateThinkingIds hides thinking tool calls that repeat the answer (issue #670)', () => {
  const answer = 'The request is approved.'
  const events = [
    { type: 'thinking', event_id: 'think-1', content: 'The request is approved.' },
    { type: 'tool_call', tool_name: 'thinking', tool_call_id: 'call-1', tool_data: { thought: 'The request is approved.' } },
    { type: 'tool_call', tool_name: 'thinking', tool_call_id: 'call-2', output: 'The request is approved.' },
    // Distinct reasoning stays visible.
    { type: 'tool_call', tool_name: 'thinking', tool_call_id: 'call-3', tool_data: { thought: 'Review the evidence before deciding.' } },
    // A non-thinking tool call is never hidden.
    { type: 'tool_call', tool_name: 'search', tool_call_id: 'call-4', output: 'The request is approved.' },
    // Title-only card (relocated preamble) matching the answer.
    { type: 'thinking', event_id: 'think-2', title: 'The request is approved.' },
    // Events without an id cannot be hidden.
    { type: 'thinking', content: 'The request is approved.' },
  ]
  assert.deepEqual(
    [...collectDuplicateThinkingIds(events as never, answer)].sort(),
    ['call-1', 'call-2', 'think-1', 'think-2'],
  )
  // Empty answers hide nothing; already-hidden ids are skipped.
  assert.deepEqual([...collectDuplicateThinkingIds(events as never, '  ')], [])
  assert.deepEqual(
    [...collectDuplicateThinkingIds(events as never, answer, new Set(['think-1']))].sort(),
    ['call-1', 'call-2', 'think-2'],
  )
})
