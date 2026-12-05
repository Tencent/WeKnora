import common from './ko-KR/common.ts'
import auth from './ko-KR/auth.ts'
import chat from './ko-KR/chat.ts'
import agent from './ko-KR/agent.ts'
import knowledge from './ko-KR/knowledge.ts'
import datasource from './ko-KR/datasource.ts'
import model from './ko-KR/model.ts'
import settings from './ko-KR/settings.ts'
import system from './ko-KR/system.ts'

export default {
  wikiRecovery: {
    "failureDetails": "실패 세부 정보 · {count}회",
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
