/**
 * Maps an Asynq task type to the key that labels it in the runtime task views.
 *
 * This is the single source of truth for the mapping. The runtime view reads it
 * to render a task type, and the locale audit test reads it to require a label
 * in every locale. Before this existed the two were separate hardcoded lists
 * that nothing cross-checked, so a task type added to one and not the other
 * rendered as a raw type string with a green test run.
 */
export const RUNTIME_TASK_TYPE_LOCALE_KEYS: Record<string, string> = {
  'document:process': 'documentProcess',
  'manual:process': 'manualProcess',
  'temporary_document:process': 'temporaryDocumentProcess',
  'knowledge:post_process': 'postProcess',
  'summary:generation': 'summary',
  'datatable:summary': 'tableSummary',
  'question:generation': 'question',
  'image:multimodal': 'multimodal',
  'chunk:extract': 'graph',
  'datasource:sync': 'sync',
  'faq:import': 'faqImport',
  'knowledge:list_reparse': 'batchReparse',
  'knowledge:list_delete': 'batchDelete',
  'knowledge:move': 'move',
  'index:delete': 'indexDelete',
  'kb:clone': 'kbClone',
  'kb:delete': 'kbDelete',
  'wiki:ingest': 'wikiIngest',
  'wiki:finalize': 'wikiFinalize',
  'knowledge:task_cleanup': 'taskCleanup',
}

/**
 * Locale keys of every labelled task type, derived from the mapping so a new
 * type cannot be added without extending the locale requirement with it.
 */
export const RUNTIME_TASK_TYPE_LOCALE_KEY_NAMES: string[] = Object.values(RUNTIME_TASK_TYPE_LOCALE_KEYS)