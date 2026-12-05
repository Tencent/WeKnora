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
    partial: "부분 완료",
    pages: "완료 {done}/{total}페이지",
    progress: "문서 재시도 {retries}회 · 페이지 재시도 {pageRetries}회",
    usage: "모델 호출 {calls}회 · {reported}회에서 보고된 토큰 {tokens}개",
    accounting: "공유 요청은 각 문서에 표시됩니다. 색인 갱신은 제외되며 합계는 청구 기준으로 사용할 수 없습니다.",
    "failureDetails": "실패 세부 정보",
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
