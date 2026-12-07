import type { ProcessingExecution } from './knowledgeProcessingStall'

// A pending database row can be blocked before it ever enters the worker queue.
export function knowledgeExecutionLabel(execution?: ProcessingExecution): string | undefined {
  if (execution?.state === 'retrying') return 'knowledgeStages.execution.retrying'
  if (execution?.state !== 'blocked') return undefined
  if (execution.reason === 'document_format_unsupported') return 'knowledgeStages.execution.format'
  if (execution.reason === 'source_authorization_required') return 'knowledgeStages.execution.authorization'
  return 'knowledgeStages.execution.verification'
}
