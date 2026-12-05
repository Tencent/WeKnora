import common from './ru-RU/common.ts'
import auth from './ru-RU/auth.ts'
import chat from './ru-RU/chat.ts'
import agent from './ru-RU/agent.ts'
import knowledge from './ru-RU/knowledge.ts'
import datasource from './ru-RU/datasource.ts'
import model from './ru-RU/model.ts'
import settings from './ru-RU/settings.ts'
import system from './ru-RU/system.ts'

export default {
  wikiRecovery: {
    "failureDetails": "Подробности ошибки · попыток: {count}",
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
