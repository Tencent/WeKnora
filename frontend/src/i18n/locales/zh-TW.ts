import common from './zh-TW/common.ts'
import auth from './zh-TW/auth.ts'
import chat from './zh-TW/chat.ts'
import agent from './zh-TW/agent.ts'
import knowledge from './zh-TW/knowledge.ts'
import datasource from './zh-TW/datasource.ts'
import model from './zh-TW/model.ts'
import settings from './zh-TW/settings.ts'
import system from './zh-TW/system.ts'

export default {
  wikiRecovery: {
    partial: "部分完成",
    pages: "已完成 {done}/{total} 頁",
    progress: "文件重試 {retries} 次 · 頁面重試 {pageRetries} 次",
    usage: "模型呼叫 {calls} 次，{reported} 次回報 Token，共 {tokens}",
    accounting: "共用請求會顯示在各參與文件中。用量不含知識庫索引更新，不能直接加總計費。",
    "failureDetails": "失敗詳情",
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
