import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

type Status = { available: boolean; version?: string; error?: string; baseUrl?: string }
type Progress = { status: string; progress: number; message?: string }

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

function setup(t: TestContext, options: {
  holdStatus?: boolean
  holdModels?: boolean
  isSystemAdmin?: boolean
  autoStatus?: Status | null
  autoModels?: unknown[] | null
} = {}) {
  const activeIntervals = new Map<number, ReturnType<typeof setTimeout>>()
  let nextIntervalId = 1
  const scheduleInterval = (fn: () => void, ms = 0, id: number) => {
    const handle = globalThis.setTimeout(() => {
      if (!activeIntervals.has(id)) return
      scheduleInterval(fn, ms, id)
      fn()
    }, ms)
    activeIntervals.set(id, handle)
  }
  t.mock.method(globalThis, 'setInterval', ((fn: () => void, ms?: number) => {
    const id = nextIntervalId++
    scheduleInterval(fn, ms, id)
    return id as any
  }) as typeof setInterval)
  t.mock.method(globalThis, 'clearInterval', ((id: ReturnType<typeof setInterval> | undefined) => {
    const num = id as unknown as number
    const handle = activeIntervals.get(num)
    if (handle !== undefined) {
      globalThis.clearTimeout(handle)
      activeIntervals.delete(num)
    }
  }) as typeof clearInterval)
  const f = fixture(t)
  const successMessages: string[] = []
  const errorMessages: string[] = []
  const statusPending: ReturnType<typeof deferred<Status>>[] = []
  const modelsPending: ReturnType<typeof deferred<any[]>>[] = []
  const downloadPending: ReturnType<typeof deferred<any>>[] = []
  const progressPending: Array<{ taskId: string; settle: ReturnType<typeof deferred<Progress>> }> = []
  let activeProgress = 0
  let maxActiveProgress = 0
  const progressStarts: number[] = []
  const settings = {
    settings: { ollamaConfig: { baseUrl: 'http://localhost:11434' } },
    updateOllamaConfig(config: { baseUrl?: string }) {
      settings.settings.ollamaConfig = { ...settings.settings.ollamaConfig, ...config }
    },
  }
  const { vm, close } = f.component(new URL('./OllamaSettings.vue', import.meta.url), {
    'vue-i18n': {
      useI18n: () => ({
        t: (key: string, params?: { name?: string; days?: number }) =>
          params?.name != null ? `${key}:${params.name}` : key,
      }),
    },
    'tdesign-vue-next': {
      MessagePlugin: {
        success: (message: string) => successMessages.push(message),
        error: (message: string) => errorMessages.push(message),
      },
    },
    '@/stores/auth': { useAuthStore: () => ({ isSystemAdmin: options.isSystemAdmin ?? true }) },
    '@/stores/settings': { useSettingsStore: () => settings },
    '@/api/initialization': {
      checkOllamaStatus: () => {
        if (options.holdStatus || options.autoStatus === null) {
          const settle = deferred<Status>()
          statusPending.push(settle)
          return settle.promise
        }
        return Promise.resolve(options.autoStatus ?? {
          available: true,
          baseUrl: 'http://localhost:11434',
        })
      },
      listOllamaModels: () => {
        if (options.holdModels || options.autoModels === null) {
          const settle = deferred<any[]>()
          modelsPending.push(settle)
          return settle.promise
        }
        return Promise.resolve(options.autoModels ?? [])
      },
      downloadOllamaModel: (modelName: string) => {
        const settle = deferred<any>()
        downloadPending.push(settle)
        void modelName
        return settle.promise
      },
      getDownloadProgress: (taskId: string) => {
        const settle = deferred<Progress>()
        progressStarts.push(Date.now())
        activeProgress += 1
        maxActiveProgress = Math.max(maxActiveProgress, activeProgress)
        progressPending.push({ taskId, settle })
        return settle.promise.finally(() => { activeProgress -= 1 })
      },
    },
  })

  async function settleMount() {
    await flush()
    if (options.holdStatus || options.autoStatus === null) return
    // init may also trigger refreshModels when available
    if ((options.holdModels || options.autoModels === null) && modelsPending.length) return
    await flush()
  }

  async function startDownload(name = 'llama3') {
    vm.downloadModelName = name
    const done = vm.downloadModel() as Promise<void>
    await flush()
    return { done }
  }

  async function resolveDownload(result: {
    taskId?: string
    omitTaskId?: boolean
    modelName?: string
    status?: string
    progress?: number
    message?: string
  } = {}) {
    const settle = downloadPending.shift()
    assert.ok(settle, 'expected a pending downloadOllamaModel')
    settle.resolve({
      ...(result.omitTaskId ? {} : { taskId: result.taskId ?? 'task-1' }),
      modelName: result.modelName ?? 'llama3',
      status: result.status ?? 'downloading',
      progress: result.progress ?? 0,
      ...(result.message !== undefined ? { message: result.message } : {}),
    })
    await flush()
  }

  async function rejectDownload(error: Error) {
    const settle = downloadPending.shift()
    assert.ok(settle, 'expected a pending downloadOllamaModel')
    settle.reject(error)
    await flush()
  }

  async function tickPoll() {
    t.mock.timers.tick(1000)
    await flush()
  }

  async function resolveProgress(task: Progress, index = 0) {
    const entry = progressPending.splice(index, 1)[0]
    assert.ok(entry, 'expected a pending getDownloadProgress')
    entry.settle.resolve(task)
    await flush()
  }

  async function rejectProgress(error: Error, index = 0) {
    const entry = progressPending.splice(index, 1)[0]
    assert.ok(entry, 'expected a pending getDownloadProgress')
    entry.settle.reject(error)
    await flush()
  }

  return {
    vm, close, settings, successMessages, errorMessages,
    statusPending, modelsPending, downloadPending, progressPending,
    maxActiveProgress: () => maxActiveProgress,
    activeProgress: () => activeProgress,
    progressStarts,
    settleMount, startDownload, resolveDownload, rejectDownload, tickPoll, resolveProgress, rejectProgress,
    async startRefresh() {
      const done = vm.refreshModels() as Promise<void>
      await flush()
      return { done }
    },
    async startTestConnection() {
      const done = vm.testConnection() as Promise<void>
      await flush()
      return { done }
    },
  }
}

test('workspace administrators cannot start a shared model download', async t => {
  const s = await setup(t, { isSystemAdmin: false })
  await s.settleMount()
  await s.startDownload('llama3')
  assert.equal(s.downloadPending.length, 0)
  assert.equal(s.progressPending.length, 0)
  s.close()
})

test('unmount during downloadOllamaModel prevents progress polling and drops late results', async t => {
  const s = await setup(t)
  await s.settleMount()
  const { done } = await s.startDownload('llama3')
  assert.equal(s.downloadPending.length, 1)
  s.close()
  await s.resolveDownload()
  await done
  await s.tickPoll()
  assert.equal(s.progressPending.length, 0)
  assert.deepEqual(s.successMessages, [])
  assert.deepEqual(s.errorMessages, [])
  assert.equal(s.vm.downloading, true)
})

test('unmount during active progress polling drops late completed responses', async t => {
  const s = await setup(t)
  await s.settleMount()
  const { done } = await s.startDownload('llama3')
  await s.resolveDownload()
  await s.tickPoll()
  assert.equal(s.progressPending.length, 1)
  s.close()
  await s.resolveProgress({ status: 'completed', progress: 100 })
  await done
  await s.tickPoll()
  assert.equal(s.progressPending.length, 0)
  assert.ok(!s.successMessages.some(m => m.includes('downloadCompleted')))
  assert.deepEqual(s.errorMessages, [])
})

test('unmount during active progress polling drops late progress errors', async t => {
  const s = await setup(t)
  await s.settleMount()
  const { done } = await s.startDownload('mistral')
  await s.resolveDownload({ taskId: 'task-err' })
  await s.tickPoll()
  assert.equal(s.progressPending.length, 1)
  s.close()
  await s.rejectProgress(new Error('progress boom'))
  await done
  await s.tickPoll()
  assert.equal(s.progressPending.length, 0)
  assert.deepEqual(s.errorMessages, [])
})

test('slow getDownloadProgress does not overlap; next poll waits 1000ms after prior resolve', async t => {
  const s = await setup(t)
  await s.settleMount()
  const { done } = await s.startDownload()
  await s.resolveDownload()
  await s.tickPoll()
  assert.equal(s.progressPending.length, 1)
  assert.equal(s.activeProgress(), 1)
  await s.tickPoll()
  assert.equal(s.progressPending.length, 1, 'must not schedule overlapping poll while previous is in flight')
  assert.equal(s.maxActiveProgress(), 1)
  await s.resolveProgress({ status: 'downloading', progress: 40 })
  assert.equal(s.activeProgress(), 0)
  assert.equal(s.progressPending.length, 0)
  await s.tickPoll()
  assert.equal(s.progressPending.length, 1, 'next poll only after prior resolve + 1000ms')
  await s.resolveProgress({ status: 'completed', progress: 100 })
  await done
  assert.equal(s.vm.downloading, false)
})

test('downloadModel while already downloading is a no-op', async t => {
  const s = await setup(t)
  await s.settleMount()
  const first = await s.startDownload('first')
  assert.equal(s.downloadPending.length, 1)
  await s.startDownload('second')
  assert.equal(s.downloadPending.length, 1)
  assert.equal(s.vm.downloadModelName, 'second')
  await s.resolveDownload()
  await first.done
  await s.tickPoll()
  assert.equal(s.progressPending.length, 1)
})

test('completed download clears timer, resets state, uses captured modelName, refreshes models', async t => {
  const s = await setup(t, { holdModels: true })
  // settle init status without holding models forever: resolve mount status path first
  // holdModels means mount refreshModels stays pending — resolve it before asserting later refresh
  await flush()
  if (s.modelsPending.length) {
    s.modelsPending.shift()!.resolve([])
    await flush()
  }
  const { done } = await s.startDownload('original-model')
  await s.resolveDownload({ taskId: 't1' })
  s.vm.downloadModelName = 'edited-while-downloading'
  assert.equal(s.vm.activeDownloadModelName, 'original-model')
  await s.tickPoll()
  const modelsBeforeComplete = s.modelsPending.length
  await s.resolveProgress({ status: 'completed', progress: 100 })
  await done
  assert.equal(s.vm.downloading, false)
  assert.equal(s.vm.downloadProgress, 0)
  assert.equal(s.vm.downloadModelName, '')
  assert.equal(s.vm.activeDownloadModelName, '')
  t.mock.timers.tick(2000)
  await flush()
  assert.equal(s.progressStarts.length, 1, 'no further polls after completed')
  assert.equal(s.progressPending.length, 0)
  assert.ok(s.successMessages.includes('ollamaSettings.toasts.downloadStarted:original-model'))
  assert.ok(s.successMessages.includes('ollamaSettings.toasts.downloadCompleted:original-model'))
  assert.equal(s.modelsPending.length, modelsBeforeComplete + 1, 'completion must trigger refreshModels')
  s.modelsPending.at(-1)!.resolve([{ name: 'original-model', size: 1, digest: 'd', modified_at: '' }])
  await flush()
  assert.equal(s.vm.downloadedModels[0].name, 'original-model')
})

test('failed and error download clear timer/state and interpolate captured modelName', async t => {
  const s = await setup(t)
  await s.settleMount()
  const failed = await s.startDownload('fail-model')
  await s.resolveDownload()
  s.vm.downloadModelName = 'edited'
  assert.equal(s.vm.activeDownloadModelName, 'fail-model')
  await s.tickPoll()
  await s.resolveProgress({ status: 'failed', progress: 10 })
  await failed.done
  assert.equal(s.vm.downloading, false)
  assert.equal(s.vm.downloadProgress, 0)
  assert.equal(s.vm.activeDownloadModelName, '')
  assert.deepEqual(s.errorMessages, ['ollamaSettings.toasts.downloadFailed:fail-model'])
  assert.equal(s.vm.downloadModelName, 'edited')
  t.mock.timers.tick(2000)
  await flush()
  assert.equal(s.progressStarts.length, 1, 'no further polls after failed')
  assert.equal(s.progressPending.length, 0)

  const withMessage = await s.startDownload('msg-model')
  await s.resolveDownload({ taskId: 't-msg' })
  await s.tickPoll()
  await s.resolveProgress({ status: 'failed', progress: 10, message: 'pull failed' })
  await withMessage.done
  assert.equal(s.errorMessages.at(-1), 'pull failed')

  const err = await s.startDownload('err-model')
  await s.resolveDownload({ taskId: 't-err' })
  s.vm.downloadModelName = 'edited-again'
  assert.equal(s.vm.activeDownloadModelName, 'err-model')
  await s.tickPoll()
  await s.rejectProgress(new Error('network'))
  await err.done
  assert.equal(s.vm.downloading, false)
  assert.equal(s.vm.downloadProgress, 0)
  assert.equal(s.vm.activeDownloadModelName, '')
  assert.equal(s.errorMessages.at(-1), 'ollamaSettings.toasts.progressFailed:err-model')
  const pollsAfterError = s.progressStarts.length
  t.mock.timers.tick(2000)
  await flush()
  assert.equal(s.progressStarts.length, pollsAfterError, 'no further polls after progress error')
})

test('download startup failures interpolate modelName, reset state and never poll', async t => {
  const s = await setup(t)
  await s.settleMount()

  const failed = await s.startDownload('bad-model')
  await s.resolveDownload({ status: 'failed', omitTaskId: true })
  await failed.done
  assert.equal(s.errorMessages.at(-1), 'ollamaSettings.toasts.downloadFailed:bad-model')

  const withMessage = await s.startDownload('msg-model')
  await s.resolveDownload({ status: 'failed', omitTaskId: true, message: 'server said no' })
  await withMessage.done
  assert.equal(s.errorMessages.at(-1), 'server said no')

  const noTask = await s.startDownload('no-task-model')
  await s.resolveDownload({ status: 'downloading', omitTaskId: true })
  await noTask.done
  assert.equal(s.errorMessages.at(-1), 'ollamaSettings.toasts.downloadFailed:no-task-model')

  const rejected = await s.startDownload('reject-model')
  await s.rejectDownload(new Error(''))
  await rejected.done
  assert.equal(s.errorMessages.at(-1), 'ollamaSettings.toasts.downloadFailed:reject-model')

  assert.equal(s.errorMessages.length, 4)
  assert.equal(s.vm.downloading, false)
  assert.equal(s.vm.downloadProgress, 0)
  assert.equal(s.vm.activeDownloadModelName, '')
  assert.ok(!s.successMessages.some(m => m.includes('downloadStarted')))
  t.mock.timers.tick(2000)
  await flush()
  assert.equal(s.progressStarts.length, 0)
})

test('already installed model completes immediately without polling progress', async t => {
  const s = await setup(t, { holdModels: true })
  await flush()
  while (s.modelsPending.length) {
    s.modelsPending.shift()!.resolve([])
    await flush()
  }
  const { done } = await s.startDownload('llama3')
  await s.resolveDownload({ status: 'completed', progress: 100, modelName: 'llama3', omitTaskId: true })
  await done
  assert.equal(s.progressStarts.length, 0)
  t.mock.timers.tick(2000)
  await flush()
  assert.equal(s.progressStarts.length, 0, 'must not poll progress/undefined')
  assert.equal(s.progressPending.length, 0)
  assert.deepEqual(s.successMessages, ['ollamaSettings.toasts.downloadCompleted:llama3'])
  assert.ok(!s.successMessages.some(m => m.includes('downloadStarted')))
  assert.deepEqual(s.errorMessages, [])
  assert.equal(s.modelsPending.length, 1, 'completion must trigger refreshModels')
  assert.equal(s.vm.downloading, false)
  assert.equal(s.vm.downloadProgress, 0)
  assert.equal(s.vm.downloadModelName, '')
  assert.equal(s.vm.activeDownloadModelName, '')
})

test('unmount cancels the already scheduled next progress timer', async t => {
  const s = await setup(t)
  await s.settleMount()
  const { done } = await s.startDownload('llama3')
  await s.resolveDownload()
  await s.tickPoll()
  assert.equal(s.progressPending.length, 1)
  await s.resolveProgress({ status: 'downloading', progress: 25 })
  assert.equal(s.progressPending.length, 0)
  s.close()
  t.mock.timers.tick(2000)
  await flush()
  await done
  assert.equal(s.progressPending.length, 0)
  assert.equal(s.progressStarts.length, 1)
  assert.deepEqual(s.errorMessages, [])
})

test('next progress poll fires exactly 1000ms after the previous poll settles', async t => {
  const s = await setup(t)
  await s.settleMount()
  await s.startDownload('llama3')
  await s.resolveDownload()
  await s.tickPoll()
  await s.resolveProgress({ status: 'downloading', progress: 25 })
  assert.equal(s.progressPending.length, 0)
  t.mock.timers.tick(999)
  await flush()
  assert.equal(s.progressPending.length, 0, 'must not poll at 999ms')
  t.mock.timers.tick(1)
  await flush()
  assert.equal(s.progressPending.length, 1, 'must poll at 1000ms')
})

test('slow mount initOllamaBaseUrl cannot overwrite a newer testConnection', async t => {
  const s = await setup(t, { holdStatus: true, holdModels: true })
  await flush()
  assert.equal(s.statusPending.length, 1, 'mount init holds status')
  const testing = await s.startTestConnection()
  assert.equal(s.statusPending.length, 2)
  assert.equal(s.vm.testing, true)

  s.statusPending[1].resolve({ available: true, baseUrl: 'http://newer:11434' })
  await testing.done
  // refreshModels from successful testConnection is held
  assert.equal(s.vm.connectionStatus, true)
  assert.equal(s.vm.localBaseUrl, 'http://newer:11434')
  assert.equal(s.vm.testing, false)

  s.statusPending[0].resolve({ available: false, baseUrl: 'http://stale:1', error: 'stale' })
  await flush()
  assert.equal(s.vm.connectionStatus, true)
  assert.equal(s.vm.localBaseUrl, 'http://newer:11434')
  assert.equal(s.vm.testing, false)
  assert.ok(!s.errorMessages.includes('stale'))
})

test('out-of-order refreshModels responses and stale errors preserve newer state', async t => {
  const s = await setup(t, { holdModels: true })
  await flush()
  while (s.modelsPending.length) {
    s.modelsPending.shift()!.resolve([{ name: 'seed', size: 1, digest: 'x', modified_at: '' }])
    await flush()
  }
  s.vm.downloadedModels = [{ name: 'seed', size: 1, digest: 'x', modified_at: '' }]

  const first = await s.startRefresh()
  const second = await s.startRefresh()
  assert.equal(s.modelsPending.length, 2)
  assert.equal(s.vm.loadingModels, true)

  const staleModels = s.modelsPending.shift()!
  const freshModels = s.modelsPending.shift()!
  freshModels.resolve([{ name: 'fresh', size: 2, digest: 'y', modified_at: '' }])
  await second.done
  assert.equal(s.vm.downloadedModels[0].name, 'fresh')
  assert.equal(s.vm.loadingModels, false)

  staleModels.resolve([{ name: 'stale', size: 3, digest: 'z', modified_at: '' }])
  await first.done
  assert.equal(s.vm.downloadedModels[0].name, 'fresh')
  assert.equal(s.vm.loadingModels, false)

  const errFirst = await s.startRefresh()
  const errSecond = await s.startRefresh()
  const staleErr = s.modelsPending.shift()!
  const latestModels = s.modelsPending.shift()!
  latestModels.resolve([{ name: 'latest', size: 4, digest: 'l', modified_at: '' }])
  await errSecond.done
  staleErr.reject(new Error('stale list failure'))
  await errFirst.done
  assert.equal(s.vm.downloadedModels[0].name, 'latest')
  assert.equal(s.vm.loadingModels, false)
  assert.ok(!s.errorMessages.includes('stale list failure'))
})

test('unmount drops late testConnection and initOllamaBaseUrl responses', async t => {
  const s = await setup(t, { holdStatus: true, holdModels: true })
  await flush()
  assert.equal(s.statusPending.length, 1)
  const initStatus = s.statusPending[0]

  const conn = await s.startTestConnection()
  assert.equal(s.statusPending.length, 2)
  const connStatus = s.statusPending[1]
  s.close()

  connStatus.resolve({ available: true, baseUrl: 'http://late-conn:11434' })
  await conn.done
  initStatus.resolve({ available: false, baseUrl: 'http://late-init:1' })
  await flush()
  assert.equal(s.vm.connectionStatus, null)
  assert.notEqual(s.vm.localBaseUrl, 'http://late-conn:11434')
  assert.notEqual(s.vm.localBaseUrl, 'http://late-init:1')
  assert.equal(s.vm.testing, true)
  assert.deepEqual(s.successMessages, [])
  assert.deepEqual(s.errorMessages, [])
})

test('unmount drops late refreshModels responses without mutating state', async t => {
  const s = await setup(t, { holdModels: true })
  await flush()
  while (s.modelsPending.length) {
    s.modelsPending.shift()!.resolve([])
    await flush()
  }
  const refresh = await s.startRefresh()
  assert.equal(s.modelsPending.length, 1)
  const pendingModels = s.modelsPending[0]
  const before = s.vm.downloadedModels.slice()
  s.close()
  pendingModels.resolve([{ name: 'late-model', size: 1, digest: 'd', modified_at: '' }])
  await refresh.done
  assert.deepEqual(
    Array.from(s.vm.downloadedModels, (m: any) => m.name),
    Array.from(before, (m: any) => m.name),
  )
  assert.equal(s.vm.loadingModels, true)
})

test('unmount drops late initOllamaBaseUrl errors without toasts', async t => {
  const s = await setup(t, { holdStatus: true })
  await flush()
  const lateErr = s.statusPending[0]
  s.close()
  lateErr.reject(new Error('init failed after unmount'))
  await flush()
  assert.deepEqual(s.errorMessages, [])
})

for (const mode of ['resolve', 'reject'] as const) {
  test(`older testConnection settling first (${mode}) keeps testing true until the newer call settles`, async t => {
    const s = await setup(t, { holdStatus: true, holdModels: true })
    await flush()
    assert.equal(s.statusPending.length, 1, 'mount init holds status')

    const first = await s.startTestConnection()
    const second = await s.startTestConnection()
    assert.equal(s.statusPending.length, 3)
    assert.equal(s.vm.testing, true)

    // The older mount init settles first: it must not touch testing.
    s.statusPending[0].resolve({ available: false, baseUrl: 'http://init:1' })
    await flush()
    assert.equal(s.vm.testing, true)

    if (mode === 'resolve') {
      s.statusPending[1].resolve({ available: false, error: 'older failure' })
    } else {
      s.statusPending[1].reject(new Error('older failure'))
    }
    await first.done
    assert.equal(s.vm.testing, true, 'older settle must not clear testing while newer call is pending')
    assert.ok(!s.errorMessages.includes('older failure'))

    s.statusPending[2].resolve({ available: false, error: 'newer failure' })
    await second.done
    assert.equal(s.vm.testing, false)
    assert.deepEqual(s.errorMessages, ['newer failure'])
  })

  test(`older refreshModels settling first (${mode}) keeps loadingModels true until the newer call settles`, async t => {
    const s = await setup(t, { holdModels: true })
    await flush()
    while (s.modelsPending.length) {
      s.modelsPending.shift()!.resolve([])
      await flush()
    }

    const first = await s.startRefresh()
    const second = await s.startRefresh()
    assert.equal(s.modelsPending.length, 2)
    assert.equal(s.vm.loadingModels, true)

    const older = s.modelsPending.shift()!
    const newer = s.modelsPending.shift()!
    if (mode === 'resolve') {
      older.resolve([{ name: 'older', size: 1, digest: 'o', modified_at: '' }])
    } else {
      older.reject(new Error('older list failure'))
    }
    await first.done
    assert.equal(s.vm.loadingModels, true, 'older settle must not clear loadingModels while newer call is pending')
    assert.equal(s.vm.downloadedModels.length, 0)
    assert.ok(!s.errorMessages.includes('older list failure'))

    newer.resolve([{ name: 'newer', size: 2, digest: 'n', modified_at: '' }])
    await second.done
    assert.equal(s.vm.loadingModels, false)
    assert.equal(s.vm.downloadedModels[0].name, 'newer')
  })
}
