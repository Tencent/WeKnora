import assert from 'node:assert/strict'
import test from 'node:test'
import { forkableMessageIds, resolveForkAffordance } from './forkPoint'

test('第一条 user 消息可以分叉', () => {
  const messages = [
    { id: 'u1', role: 'user' },
    { id: 'a1', role: 'assistant' },
  ]
  assert.deepEqual(resolveForkAffordance(messages, 'u1'), { canFork: true })
})

test('前置 assistant 无论有没有 checkpoint 都可以分叉', () => {
  const messages = [
    { id: 'u1', role: 'user' },
    { id: 'a1', role: 'assistant' },
    { id: 'u2', role: 'user' },
  ]
  assert.deepEqual(resolveForkAffordance(messages, 'u2'), { canFork: true })
})

test('assistant 消息可以分叉', () => {
  const messages = [
    { id: 'u1', role: 'user' },
    { id: 'a1', role: 'assistant', is_completed: true },
  ]
  assert.deepEqual(resolveForkAffordance(messages, 'a1'), { canFork: true })
})

test('未知角色不能作为分叉点', () => {
  const messages = [
    { id: 'u1', role: 'user' },
    { id: 's1', role: 'system' },
  ]
  assert.deepEqual(resolveForkAffordance(messages, 's1'), { canFork: false })
})

test('未知消息 ID 不能分叉', () => {
  assert.deepEqual(
    resolveForkAffordance([{ id: 'u1', role: 'user' }], 'nope'),
    { canFork: false },
  )
})

test('未完成的 assistant 消息意味着本轮还在跑，不给分叉', () => {
  const messages = [
    { id: 'u1', role: 'user' },
    { id: 'a1', role: 'assistant', is_completed: false },
  ]
  assert.deepEqual(resolveForkAffordance(messages, 'u1'), { canFork: false })
})

test('forkableMessageIds 与逐条 resolveForkAffordance 结论一致', () => {
  const transcripts = [
    [{ id: 'u1', role: 'user' }, { id: 'a1', role: 'assistant' }],
    [{ id: 'u1', role: 'user' }, { id: 's1', role: 'system' }, { id: 'a1', role: 'assistant', is_completed: true }],
    [{ id: 'u1', role: 'user' }, { id: 'a1', role: 'assistant', is_completed: false }],
    [{ id: 'u1', role: 'user' }, { id: 'a1', role: 'assistant' }, { id: 'u2', role: 'user' }],
    [{ role: 'user' }, { id: 'a1', role: 'assistant' }],
    [],
  ]
  for (const messages of transcripts) {
    const ids = forkableMessageIds(messages)
    for (const id of ['u1', 'a1', 's1', 'u2', 'nope', undefined]) {
      assert.equal(
        ids.has(id),
        resolveForkAffordance(messages, id as string).canFork,
        `id=${String(id)} transcript=${JSON.stringify(messages)}`,
      )
    }
  }
})

test('forkableMessageIds 在 id 重复时沿用首行角色', () => {
  const messages = [
    { id: 'dup', role: 'system' },
    { id: 'dup', role: 'user' },
  ]
  assert.equal(forkableMessageIds(messages).has('dup'), false)
  assert.equal(resolveForkAffordance(messages, 'dup').canFork, false)
})
