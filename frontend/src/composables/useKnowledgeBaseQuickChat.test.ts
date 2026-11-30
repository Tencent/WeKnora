import assert from 'node:assert/strict'
import test from 'node:test'
import { effectScope, ref } from 'vue'
import { useKnowledgeBaseQuickChat } from './useKnowledgeBaseQuickChat'

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

function setup(overrides: Partial<Parameters<typeof useKnowledgeBaseQuickChat>[0]> = {}) {
  const scope = effectScope()
  const context = ref('workspace-1')
  const opened: string[][] = []
  const errors: string[] = []
  let creates = 0
  const launch = scope.run(() => useKnowledgeBaseQuickChat({
    context: () => context.value,
    validate: async () => undefined,
    create: async () => String(++creates),
    open: async (...args) => { opened.push(args) },
    onError: error => errors.push(error),
    ...overrides,
  }))!
  return { scope, context, opened, errors, launch, creates: () => creates }
}

test('immediate repeated activation creates one session for the selected KB', async () => {
  const { scope, opened, creates, launch } = setup()
  try {
    const first = launch.start('kb-a')
    assert.equal(launch.pendingKbId.value, 'kb-a')
    await launch.start('kb-a')
    await first
    assert.equal(creates(), 1)
    assert.deepEqual(opened, [['1', 'kb-a', 'workspace-1']])
    assert.equal(launch.pendingKbId.value, '')
  } finally {
    scope.stop()
  }
})

test('failed or forbidden creation leaves the card available for retry', async () => {
  let allowed = false
  let attempts = 0
  const { scope, opened, errors, launch } = setup({
    validate: async () => allowed ? undefined : 'unavailable',
    create: async () => {
      if (++attempts === 1) throw new Error('network')
      return 'new-session'
    },
  })
  try {
    await launch.start('kb')
    assert.equal(attempts, 0)
    allowed = true
    await launch.start('kb')
    assert.equal(launch.pendingKbId.value, '')
    await launch.start('kb')
    assert.deepEqual(errors, ['unavailable', 'retry'])
    assert.deepEqual(opened, [['new-session', 'kb', 'workspace-1']])
  } finally {
    scope.stop()
  }
})

test('failed navigation reuses the already created session on retry', async () => {
  const destinations: string[] = []
  const { scope, creates, errors, launch } = setup({
    open: async (id) => {
      destinations.push(id)
      if (destinations.length === 1) throw new Error('navigation cancelled')
    },
  })
  try {
    await launch.start('kb')
    await launch.start('kb')
    assert.equal(creates(), 1)
    assert.deepEqual(destinations, ['1', '1'])
    assert.deepEqual(errors, ['retry'])
  } finally {
    scope.stop()
  }
})

test('workspace changes suppress stale validation, creation and route handoff', async () => {
  const validation = deferred<undefined>()
  const created = deferred<string>()
  const creationStarted = deferred<void>()
  const { scope, context, opened, launch } = setup({
    validate: (kbId) => kbId === 'old' ? validation.promise : Promise.resolve(undefined),
    create: () => {
      creationStarted.resolve()
      return created.promise
    },
  })
  try {
    const beforeValidation = launch.start('old')
    context.value = 'workspace-2'
    validation.resolve(undefined)
    await beforeValidation
    assert.equal(launch.pendingKbId.value, '')

    const beforeCreation = launch.start('kb')
    await creationStarted.promise
    context.value = 'workspace-1'
    created.resolve('stale')
    await beforeCreation
    assert.deepEqual(opened, [])
  } finally {
    scope.stop()
  }
})

test('passes the chosen KB to session creation before navigation', async () => {
  const created: string[] = []
  const { scope, opened, launch } = setup({
    create: async (kbId) => {
      created.push(kbId)
      return 'persisted-session'
    },
  })
  try {
    await launch.start('shared-kb')
    assert.deepEqual(created, ['shared-kb'])
    assert.deepEqual(opened, [['persisted-session', 'shared-kb', 'workspace-1']])
  } finally {
    scope.stop()
  }
})

test('returning to the KB list reuses a creation still pending after unmount', async () => {
  const started = deferred<void>()
  const creation = deferred<string>()
  const first = setup({ create: () => { started.resolve(); return creation.promise } })
  const pending = first.launch.start('remount-kb')
  await started.promise
  first.scope.stop()
  const second = setup()
  try {
    const retry = second.launch.start('remount-kb')
    creation.resolve('original')
    await Promise.all([pending, retry])
    assert.deepEqual(first.opened, [])
    assert.equal(second.creates(), 0)
    assert.deepEqual(second.opened, [['original', 'remount-kb', 'workspace-1']])
    await second.launch.start('remount-kb')
    assert.equal(second.creates(), 1)
  } finally {
    second.scope.stop()
  }
})
