import type { RuntimeTask, RuntimeTasksResponse } from '@/api/system'

type PageReader = (queue: string, cursor: string) => Promise<RuntimeTasksResponse>
type RetryTask = (queue: string, id: string) => Promise<void>

// Read every page before mutating: deleting cursor anchors while paging can skip tasks.
export async function retryArchivedSnapshot(queue: string, read: PageReader, retry: RetryTask,
  progress: (done: number, total: number) => void, shouldStop: () => boolean = () => false,
  onFailure: (failure: { id: string; reason: string }) => void = () => {}) {
  const targets = new Map<string, RuntimeTask>()
  const cursors = new Set<string>()
  let cursor = ''
  do {
    if (shouldStop()) throw new Error('Task collection interrupted; no tasks retried')
    const page = await read(queue, cursor)
    if (!page.available) throw new Error('Task queue is unavailable')
    for (const task of page.tasks) targets.set(task.id, task)
    if (!page.has_more) break
    if (!page.next_cursor || cursors.has(page.next_cursor)) throw new Error('Invalid task continuation cursor')
    cursor = page.next_cursor
    cursors.add(cursor)
  } while (true)
  let succeeded = 0
  const failures: Array<{ id: string; reason: string }> = []
  const tasks = [...targets.values()]
  for (const task of tasks) {
    if (shouldStop()) return { succeeded, failures, total: tasks.length, stopped: true }
    if (!task.allowed_actions.includes('run_now')) {
      const failure = { id: task.id, reason: 'run_now unavailable' }
      failures.push(failure)
      onFailure(failure)
    } else {
      try { await retry(queue, task.id); succeeded++ }
      catch (error: any) {
        const failure = { id: task.id, reason: error?.message || String(error) }
        failures.push(failure)
        onFailure(failure)
      }
    }
    progress(succeeded + failures.length, tasks.length)
  }
  return { succeeded, failures, total: tasks.length, stopped: false }
}
