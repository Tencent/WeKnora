import type { RuntimeTask, RuntimeTasksResponse } from '@/api/system'

type Reader = (queue: string, cursor: string) => Promise<RuntimeTasksResponse>

// Snapshot all queue pages before mutation so cancellation cannot invalidate cursors.
export async function cancelPendingSnapshot(queues: string[], read: Reader,
  cancel: (queue: string, id: string) => Promise<void>,
  progress: (phase: 'reading' | 'cancel', done: number, total: number) => void,
  stopped: () => boolean) {
  const tasks = new Map<string, RuntimeTask>()
  for (const queue of queues) {
    let cursor = ''
    const seen = new Set<string>()
    do {
      if (stopped()) return { stopped: true, succeeded: 0, skipped: 0, grouped: 0, failures: [], total: tasks.size }
      const page = await read(queue, cursor)
      if (!page.available) throw new Error('Task queue is unavailable')
      for (const task of page.tasks) tasks.set(`${queue}\0${task.id}`, task)
      progress('reading', tasks.size, 0)
      if (!page.has_more) break
      if (!page.next_cursor || seen.has(page.next_cursor)) throw new Error('Invalid task continuation cursor')
      cursor = page.next_cursor
      seen.add(cursor)
    } while (true)
  }
  const all = [...tasks.values()]
  const knowledge = new Set<string>()
  let succeeded = 0
  let skipped = 0
  let grouped = 0
  const failures: Array<{ queue: string; id: string; reason: string }> = []
  for (const [index, task] of all.entries()) {
    if (stopped()) return { stopped: true, succeeded, skipped, grouped, failures, total: all.length }
    const key = `${task.tenant_id}\0${task.knowledge_id}`
    if (!task.allowed_actions.includes('cancel') || !task.tenant_id || !task.knowledge_id) {
      skipped++
    } else if (knowledge.has(key)) {
      grouped++
    } else {
      try {
        await cancel(task.queue, task.id)
        knowledge.add(key)
        succeeded++
      } catch (err: any) {
        failures.push({ queue: task.queue, id: task.id, reason: err?.message || String(err) })
      }
    }
    progress('cancel', index + 1, all.length)
  }
  return { stopped: false, succeeded, skipped, grouped, failures, total: all.length }
}
