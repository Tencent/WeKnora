import type { RuntimeTask } from '@/api/system'

export const MAX_PENDING_TASK_SELECTION = 200

export function matchesPendingTaskScope(task: RuntimeTask, kbID = '', documentID = ''): boolean {
  return (!kbID.trim() || task.knowledge_base_id === kbID.trim())
    && (!documentID.trim() || task.knowledge_id === documentID.trim())
}

export function canSelectPendingTask(task: RuntimeTask): boolean {
  return task.state === 'pending' && task.allowed_actions.includes('cancel')
    && Boolean(task.tenant_id && task.knowledge_id)
}

// Derive the submitted IDs from the current filtered list, so stale or hidden
// selections cannot cancel work after a refresh or a scope change.
export function selectedPendingTaskIDs(tasks: RuntimeTask[], selection: string[]): string[] {
  const selected = new Set(selection)
  return [...new Set(tasks.filter(task => canSelectPendingTask(task) && selected.has(task.id))
    .map(task => task.id))].slice(0, MAX_PENDING_TASK_SELECTION)
}
