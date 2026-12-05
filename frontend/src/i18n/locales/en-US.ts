import common from './en-US/common.ts'
import auth from './en-US/auth.ts'
import chat from './en-US/chat.ts'
import agent from './en-US/agent.ts'
import knowledge from './en-US/knowledge.ts'
import datasource from './en-US/datasource.ts'
import model from './en-US/model.ts'
import settings from './en-US/settings.ts'
import system from './en-US/system.ts'

export default {
  wikiRecovery: {
    "failureDetails": "Failure details · {count} attempts",
    "selectPage": "Select failed documents on this page",
    "documents": "Document Wiki results",
    "description": "Source ingestion and Wiki construction have separate results. Retry Wiki reuses existing chunks, indexes and pages.",
    "refresh": "Refresh",
    "retrySelected": "Retry selected ({count})",
    "sourceStatus": "Source ingestion",
    "relatedPages": "Related Wiki pages",
    "retry": "Retry Wiki",
    "empty": "No matching documents",
    "noPages": "No associated Wiki pages",
    "failed": "Wiki failed",
    "all": "All documents",
    "pending": "Queued",
    "running": "Building",
    "completed": "Completed",
    "skipped": "Skipped",
    "not_started": "Not started",
    "loadFailed": "Could not load Wiki results",
    "retryFailed": "Could not retry Wiki",
    "queued": "Queued {count} documents for Wiki construction"
  },
  ...common,
  ...auth,
  ...chat,
  ...agent,
  ...knowledge,
  ...datasource,
  ...model,
  ...settings,
  ...system,
}
