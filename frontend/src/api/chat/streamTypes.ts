import type { ArtifactMeta } from './index'
import type { ShellJobPayload } from './background-work'
import type { MessageSuggestionSet } from '@/api/message-suggestion'
import type { MentionRequestItem } from '@/types/mention'
import type { ChatRequestDebugInfo } from '@/utils/chatRequestDebug'
import type { PageActionPrompt } from '@/utils/pageActionResponder'
import type { KnowledgeReferenceLike } from '@/utils/referenceSources'

/**
 * All 30 backend `ResponseType` constants declared in `internal/types/chat.go`.
 * Verified against Go source by `streamTypes.contract.test.ts`.
 */
export const BACKEND_STREAM_RESPONSE_TYPES = [
  'answer',
  'references',
  'thinking',
  'progress',
  'tool_call',
  'tool_result',
  'install_output',
  'command_output',
  'work_started',
  'work_event',
  'work_finished',
  'error',
  'reflection',
  'session_title',
  'agent_query',
  'complete',
  'artifacts_pending',
  'run_suspended',
  'run_resumed',
  'tool_approval_required',
  'tool_approval_resolved',
  'agent_prompt_required',
  'agent_prompt_resolved',
  'mcp_oauth_required',
  'mcp_oauth_resolved',
  'memory_recalled',
  'steer',
  'user_message_injected',
  'context_compacted',
  'install_prompt',
] as const

export type BackendStreamResponseType = (typeof BACKEND_STREAM_RESPONSE_TYPES)[number]

/**
 * Additional wire/transport `response_type` values emitted outside the
 * `internal/types/chat.go` constant block:
 * - `collaboration_status`: `internal/application/service/agent_collaboration_status.go`
 * - `stop`: `internal/handler/session/stream.go` (`event.EventStop`)
 * - `heartbeat`: `internal/handler/session/stream.go` (SSE keep-alive frame, filtered by `useStream`)
 */
export const EXTRA_WIRE_STREAM_RESPONSE_TYPES = [
  'collaboration_status',
  'stop',
  'heartbeat',
] as const

export type ExtraWireStreamResponseType = (typeof EXTRA_WIRE_STREAM_RESPONSE_TYPES)[number]

export const STREAM_RESPONSE_TYPES = [
  ...BACKEND_STREAM_RESPONSE_TYPES,
  ...EXTRA_WIRE_STREAM_RESPONSE_TYPES,
] as const

export type StreamResponseType = BackendStreamResponseType | ExtraWireStreamResponseType

// ---------------------------------------------------------------------------
// Shared wire primitives (aligned with `internal/types/` & `internal/event/`)
// ---------------------------------------------------------------------------

export type PromptCacheStatus = 'unsupported' | 'unreported' | 'miss' | 'hit'

export interface TokenUsage {
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  cached_tokens?: number
  cache_read_tokens?: number
  cache_write_tokens?: number
  cache_miss_tokens?: number
  cache_reported?: boolean
  cache_status?: PromptCacheStatus
  context_token_scale?: number
}

export interface LLMFunctionCall {
  name: string
  arguments: string
}

export interface LLMToolCall {
  id: string
  type: string
  function: LLMFunctionCall
  provider_metadata?: Record<string, unknown>
}

export interface MatchedImage {
  chunk_id: string
  knowledge_base_id?: string
  url: string
}

/** Wire shape of `types.SearchResult` on `knowledge_references` / `references.data.references`. */
export interface StreamKnowledgeReference extends KnowledgeReferenceLike {
  start_at?: number
  end_at?: number
  seq?: number
  score?: number
  match_type?: number | string
  sub_chunk_id?: string[] | null
  parent_chunk_id?: string
  image_info?: string
  matched_images?: MatchedImage[]
  evidence_handles?: string[]
  knowledge_channel?: string
  chunk_metadata?: unknown
  matched_content?: string
  knowledge_description?: string
  knowledge_custom_metadata?: string
}

export interface UsedMemory {
  id: string
  kind: string
  content: string
}

export interface PromptSuspension {
  pending_id: string
  kind: string
  expires_at?: string | null
}

/** Public redacted artifact view emitted on `complete.data.artifacts` (compatible with `ArtifactMeta`). */
export interface StreamArtifactView extends Partial<ArtifactMeta> {
  file_name: string
  /** Historical `Message.Artifacts` rows carry `url` instead of `handle`. */
  url?: string
}

export interface HostApprovalScript {
  path: string
  content: string
}

export interface HostApprovalStreamPayload {
  reason: string
  reviewer?: 'user' | 'model'
  risk_level?: string
  tool?: string
  command?: string
  cwd?: string
  grant_path?: string
  grant_access?: string
  denial_snippet?: string
  first_attempt_ran?: boolean
  allow_session?: boolean
  session_rules?: string[]
  file_path?: string
  write_mode?: 'overwrite' | 'append' | 'edit'
  write_bytes?: number
  write_preview?: string
  env?: Record<string, string>
  skill_name?: string
  stdin?: string
  scripts?: HostApprovalScript[]
}

/** Current state of a delegated run, independent of its parent answer. */
export interface CollaborationProgress {
  phase?: string
  tool_name?: string
  tool_call_id?: string
  iteration?: number
  updated_at?: string
}

export interface CollaborationTaskStatus {
  id: string
  name: string
  display_name?: string
  agent_id: string
  session_id: string
  run_id: string
  status: string
  progress?: CollaborationProgress | null
  prompt_id?: string
  latest_message?: string
}

export interface CollaborationStatus {
  group_id: string
  revision: number
  tasks: CollaborationTaskStatus[]
}

/** An explicit protocol correction replaces only this answer segment. */
export interface AnswerStreamMetadata {
  event_id: string
  replace?: boolean
  truncated?: boolean
  is_fallback?: boolean
}

// ---------------------------------------------------------------------------
// Per-event `data` payload interfaces
// ---------------------------------------------------------------------------

export interface AnswerEventData {
  event_id?: string
  replace?: boolean
  truncated?: boolean
  is_fallback?: boolean
  duration_ms?: number
  completed_at?: number
}

export interface ReferencesEventData {
  references?: StreamKnowledgeReference[]
  knowledge_references?: StreamKnowledgeReference[]
}

export interface ThinkingEventData {
  event_id?: string
  duration_ms?: number
  completed_at?: number
  iteration?: number
}

export interface ProgressEventData {
  event_id?: string
  id?: string
  iteration?: number
}

export interface ToolCallEventData {
  tool_call_id?: string
  tool_name?: string
  arguments?: Record<string, unknown> | unknown
  iteration?: number
  hint?: string
}

export interface ToolResultEventData {
  tool_call_id?: string
  tool_name?: string
  success?: boolean
  output?: string
  error?: string
  duration_ms?: number
  duration?: number
  display_type?: string
  data_change?: unknown
  [key: string]: unknown
}

export interface InstallOutputEventData {
  tool_call_id?: string
  command: string
  started_at: string
  output: string
  done: boolean
}

export interface CommandOutputEventData {
  tool_call_id?: string
  command?: string
  started_at?: string
  output?: string
  done?: boolean
}

export interface WorkStartedEventData {
  work_id?: string
  kind?: string
  title?: string
  state?: string
  parent_tool_call_id?: string
  started_at?: string
  payload?: unknown
}

export interface WorkEventInnerPayload {
  response_type?: string
  data?: CommandOutputEventData
}

export interface WorkEventData {
  work_id?: string
  kind?: string
  inner?: WorkEventInnerPayload
}

export interface WorkFinishedEventData {
  work_id?: string
  kind?: string
  title?: string
  state?: string
  payload?: ShellJobPayload | Record<string, unknown> | null
}

export interface ErrorEventData {
  stage?: string
  error?: string
  error_code?: string
  final_content?: string
  session_id?: string
  assistant_message_id?: string
  /** Legacy tool-error fallback fields handled alongside `tool_result`. */
  tool_call_id?: string
  tool_name?: string
  output?: string
  success?: boolean
  duration_ms?: number
  duration?: number
  display_type?: string
  data_change?: unknown
  [key: string]: unknown
}

export interface ReflectionEventData {
  event_id?: string
  tool_call_id?: string
  iteration?: number
}

export interface SessionTitleEventData {
  session_id?: string
  title?: string
}

export interface AgentQueryEventData {
  session_id?: string
  assistant_message_id?: string
  user_message_id?: string
  user_created_at?: string
  assistant_created_at?: string
  created_at?: string
  query?: string
  request_id?: string
  resume_pending_id?: string
  resume_tool_call_id?: string
}

export interface CompleteEventData {
  total_steps?: number
  total_duration_ms?: number
  final_content?: string
  artifacts?: StreamArtifactView[]
  usage?: TokenUsage
  model_id?: string
  suspended?: PromptSuspension
  /** Present when an interrupted collaboration parent emits a terminal recovery frame. */
  error?: string
  session_id?: string
  assistant_message_id?: string
}

export interface ArtifactsPendingEventData {
  count?: number
}

export interface RunSuspendedEventData {
  pending_id?: string
  kind?: string
  expires_at?: string | null
}

export interface RunResumedEventData {
  pending_id?: string
}

export interface ToolApprovalRequiredEventData {
  pending_id?: string
  tenant_id?: number
  session_id?: string
  assistant_message_id?: string
  service_id?: string
  service_name?: string
  mcp_tool_name?: string
  registered_tool_name?: string
  description?: string
  args?: unknown
  args_json?: string
  timeout_seconds?: number
  hot_wait_seconds?: number
  suspendable?: boolean
  suspended?: boolean
  expires_at?: string | null
  requested_at?: number
  tool_call_id?: string
  request_id?: string
  grant_scope?: string
  grant_lapsed?: string
  kind?: string
  host?: HostApprovalStreamPayload
  delegated_task?: string
  delegated?: boolean
}

export interface ToolApprovalResolvedEventData {
  pending_id?: string
  approved?: boolean
  reason?: string
  timed_out?: boolean
  canceled?: boolean
  scope?: string
  risk_level?: string
  kind?: string
  answered?: boolean
  session_id?: string
  assistant_message_id?: string
  delegated_task?: string
  delegated?: boolean
  suspended?: boolean
}

export interface AgentPromptRequestPayload {
  /** ask_user prompt fields (`internal/types/ask_user.go`) */
  question?: string
  options?: string[]
  multi_select?: boolean
  fields?: Array<{
    name: string
    label?: string
    type: string
    required?: boolean
    options?: string[]
  }>
  allow_free_text?: boolean
  /** secure_form prompt fields (`internal/types/secure_form.go`) */
  title?: string
  kind?: string
  site?: string
  domains?: string[]
  parts?: string[]
  prefill?: { username?: string }
  extra?: Array<{
    name: string
    label?: string
    type: string
    required?: boolean
  }>
  allow_save?: boolean
  observed_origin?: string
  /** page_action prompt fields (`internal/types/page_action.go`) */
  action?: NonNullable<PageActionPrompt['request']>['action']
  ref?: NonNullable<PageActionPrompt['request']>['ref']
  start_line?: NonNullable<PageActionPrompt['request']>['start_line']
  line_count?: NonNullable<PageActionPrompt['request']>['line_count']
  changes?: NonNullable<PageActionPrompt['request']>['changes']
  target?: NonNullable<PageActionPrompt['request']>['target']
}

/** `internal/types/ask_user.go` `AskUserPromptResponse`. */
export interface AskUserPromptResponse {
  selected?: string[]
  values?: Record<string, unknown>
  text?: string
  declined?: boolean
}

/** `internal/types/secure_form.go` `SecureFormPromptResponse`. */
export interface SecureFormPromptResponse {
  declined?: boolean
  handle?: string
  fields?: string[]
  username?: string
  saved?: boolean
}

/** `internal/types/page_action.go` `PageActionPromptResponse`. */
export interface PageActionPromptResponse {
  declined?: boolean
  error?: string
  location?: string
  snapshot?: string
  applied?: Array<{ ref: string; label?: string; summary?: string }>
  stayed?: boolean
  return_path?: string
}

export type AgentPromptResponsePayload =
  | AskUserPromptResponse
  | SecureFormPromptResponse
  | PageActionPromptResponse

export interface AgentPromptRequiredEventData {
  pending_id?: string
  kind?: string
  session_id?: string
  assistant_message_id?: string
  request?: AgentPromptRequestPayload
  timeout_seconds?: number
  hot_wait_seconds?: number
  suspendable?: boolean
  suspended?: boolean
  expires_at?: string | null
  requested_at?: number
  tool_call_id?: string
  request_id?: string
  delegated_task?: string
  delegated?: boolean
}

export interface AgentPromptResolvedEventData {
  pending_id?: string
  kind?: string
  answered?: boolean
  response?: AgentPromptResponsePayload
  reason?: string
  timed_out?: boolean
  canceled?: boolean
  approved?: boolean
  session_id?: string
  assistant_message_id?: string
  delegated_task?: string
  delegated?: boolean
  suspended?: boolean
}

export interface MCPOAuthRequiredEventData {
  pending_id?: string
  tenant_id?: number
  session_id?: string
  assistant_message_id?: string
  service_id?: string
  service_name?: string
  mcp_tool_name?: string
  timeout_seconds?: number
  requested_at?: number
  tool_call_id?: string
  request_id?: string
  delegated_task?: string
  delegated?: boolean
  suspended?: boolean
}

export interface MCPOAuthResolvedEventData {
  pending_id?: string
  service_id?: string
  authorized?: boolean
  reason?: string
  timed_out?: boolean
  canceled?: boolean
  session_id?: string
  assistant_message_id?: string
  delegated_task?: string
  delegated?: boolean
  suspended?: boolean
}

export interface MemoryRecalledEventData {
  memories?: UsedMemory[]
}

export interface SteerEventData {
  steer_id?: string
  channel?: string
  delivery?: 'inject' | 'after' | string
  mentioned_items?: unknown[]
}

export interface UserMessageInjectedEventData {
  steer_id?: string
  message_id?: string
  content?: string
  user_message_id?: string
}

export interface ContextCompactedEventData {
  reason?: string
  round?: number
  tokens_before?: number
  tokens_after?: number
  messages_before?: number
  messages_after?: number
  summary?: string
  degraded?: boolean
  split_turn?: boolean
}

export interface StopEventData {
  session_id?: string
  message_id?: string
  reason?: string
  source?: string
}

// ---------------------------------------------------------------------------
// SSE wire frame envelope + discriminated union (`ChatStreamEvent`)
// ---------------------------------------------------------------------------

export interface StreamEventBase {
  id?: string
  content?: string
  done?: boolean
  session_id?: string
  assistant_message_id?: string
  knowledge_references?: StreamKnowledgeReference[]
  tool_calls?: LLMToolCall[]
  usage?: TokenUsage
  finish_reason?: string
  /** Optional fields carried by synthetic/replayed or legacy frames. */
  created_at?: string
  type?: string
}

export interface AnswerStreamEvent extends StreamEventBase {
  response_type: 'answer'
  data?: AnswerEventData
}

export interface ReferencesStreamEvent extends StreamEventBase {
  response_type: 'references'
  data?: ReferencesEventData
}

export interface ThinkingStreamEvent extends StreamEventBase {
  response_type: 'thinking'
  data?: ThinkingEventData
}

export interface ProgressStreamEvent extends StreamEventBase {
  response_type: 'progress'
  data?: ProgressEventData
}

export interface ToolCallStreamEvent extends StreamEventBase {
  response_type: 'tool_call'
  data?: ToolCallEventData
}

export interface ToolResultStreamEvent extends StreamEventBase {
  response_type: 'tool_result'
  data?: ToolResultEventData
}

export interface InstallOutputStreamEvent extends StreamEventBase {
  response_type: 'install_output'
  data?: InstallOutputEventData
}

export interface CommandOutputStreamEvent extends StreamEventBase {
  response_type: 'command_output'
  data?: CommandOutputEventData
}

export interface WorkStartedStreamEvent extends StreamEventBase {
  response_type: 'work_started'
  data?: WorkStartedEventData
}

export interface WorkEventStreamEvent extends StreamEventBase {
  response_type: 'work_event'
  data?: WorkEventData
}

export interface WorkFinishedStreamEvent extends StreamEventBase {
  response_type: 'work_finished'
  data?: WorkFinishedEventData
}

export interface ErrorStreamEvent extends StreamEventBase {
  response_type: 'error'
  data?: ErrorEventData
}

export interface ReflectionStreamEvent extends StreamEventBase {
  response_type: 'reflection'
  data?: ReflectionEventData
}

export interface SessionTitleStreamEvent extends StreamEventBase {
  response_type: 'session_title'
  data?: SessionTitleEventData
}

export interface AgentQueryStreamEvent extends StreamEventBase {
  response_type: 'agent_query'
  data?: AgentQueryEventData
}

export interface CompleteStreamEvent extends StreamEventBase {
  response_type: 'complete'
  data?: CompleteEventData
}

export interface ArtifactsPendingStreamEvent extends StreamEventBase {
  response_type: 'artifacts_pending'
  data?: ArtifactsPendingEventData
}

export interface RunSuspendedStreamEvent extends StreamEventBase {
  response_type: 'run_suspended'
  data?: RunSuspendedEventData
}

export interface RunResumedStreamEvent extends StreamEventBase {
  response_type: 'run_resumed'
  data?: RunResumedEventData
}

export interface ToolApprovalRequiredStreamEvent extends StreamEventBase {
  response_type: 'tool_approval_required'
  data?: ToolApprovalRequiredEventData
}

export interface ToolApprovalResolvedStreamEvent extends StreamEventBase {
  response_type: 'tool_approval_resolved'
  data?: ToolApprovalResolvedEventData
}

export interface AgentPromptRequiredStreamEvent extends StreamEventBase {
  response_type: 'agent_prompt_required'
  data?: AgentPromptRequiredEventData
}

export interface AgentPromptResolvedStreamEvent extends StreamEventBase {
  response_type: 'agent_prompt_resolved'
  data?: AgentPromptResolvedEventData
}

export interface MCPOAuthRequiredStreamEvent extends StreamEventBase {
  response_type: 'mcp_oauth_required'
  data?: MCPOAuthRequiredEventData
}

export interface MCPOAuthResolvedStreamEvent extends StreamEventBase {
  response_type: 'mcp_oauth_resolved'
  data?: MCPOAuthResolvedEventData
}

export interface MemoryRecalledStreamEvent extends StreamEventBase {
  response_type: 'memory_recalled'
  /** Legacy top-level fallback accepted by `useChatStreamHandler`. */
  memories?: UsedMemory[]
  data?: MemoryRecalledEventData
}

/**
 * Internal control event stored in `StreamManager`'s dedicated steer sub-list
 * (not emitted on user-visible SSE streams; modeled for full parity with Go `ResponseType`).
 */
export interface SteerStreamEvent extends StreamEventBase {
  response_type: 'steer'
  data?: SteerEventData
}

export interface UserMessageInjectedStreamEvent extends StreamEventBase {
  response_type: 'user_message_injected'
  data?: UserMessageInjectedEventData
}

export interface ContextCompactedStreamEvent extends StreamEventBase {
  response_type: 'context_compacted'
  data?: ContextCompactedEventData
}

export interface InstallPromptStreamEvent extends StreamEventBase {
  response_type: 'install_prompt'
  data?: Record<string, unknown>
}

export interface CollaborationStatusStreamEvent extends StreamEventBase {
  response_type: 'collaboration_status'
  data?: CollaborationStatus
}

export interface StopStreamEvent extends StreamEventBase {
  response_type: 'stop'
  data?: StopEventData
}

export interface HeartbeatStreamEvent extends StreamEventBase {
  response_type: 'heartbeat'
  data?: Record<string, unknown>
}

/** Complete discriminated union covering all 30 backend `ResponseType` events + 3 wire/transport events. */
export type ChatStreamEvent =
  | AnswerStreamEvent
  | ReferencesStreamEvent
  | ThinkingStreamEvent
  | ProgressStreamEvent
  | ToolCallStreamEvent
  | ToolResultStreamEvent
  | InstallOutputStreamEvent
  | CommandOutputStreamEvent
  | WorkStartedStreamEvent
  | WorkEventStreamEvent
  | WorkFinishedStreamEvent
  | ErrorStreamEvent
  | ReflectionStreamEvent
  | SessionTitleStreamEvent
  | AgentQueryStreamEvent
  | CompleteStreamEvent
  | ArtifactsPendingStreamEvent
  | RunSuspendedStreamEvent
  | RunResumedStreamEvent
  | ToolApprovalRequiredStreamEvent
  | ToolApprovalResolvedStreamEvent
  | AgentPromptRequiredStreamEvent
  | AgentPromptResolvedStreamEvent
  | MCPOAuthRequiredStreamEvent
  | MCPOAuthResolvedStreamEvent
  | MemoryRecalledStreamEvent
  | SteerStreamEvent
  | UserMessageInjectedStreamEvent
  | ContextCompactedStreamEvent
  | InstallPromptStreamEvent
  | CollaborationStatusStreamEvent
  | StopStreamEvent
  | HeartbeatStreamEvent

/** Legacy untyped SSE chunk without `response_type` (non-agent compatibility path). */
export interface LegacyUntypedStreamEvent extends StreamEventBase {
  response_type?: undefined
  data?: Record<string, unknown>
}

export type ChatStreamChunk = ChatStreamEvent | LegacyUntypedStreamEvent

// Compile-time exhaustiveness guard: fails `vue-tsc` if any `StreamResponseType`
// is omitted from the `ChatStreamEvent` discriminated union.
type AssertNever<T extends never> = T
type _AssertAllStreamResponseTypesCovered = AssertNever<
  Exclude<StreamResponseType, ChatStreamEvent['response_type']>
>
type _AssertNoUnknownEventResponseTypes = AssertNever<
  Exclude<ChatStreamEvent['response_type'], StreamResponseType>
>

// ---------------------------------------------------------------------------
// Persisted history & chat message UI view-model types shared across chat SFCs
// ---------------------------------------------------------------------------

/** Persisted agent step fields used when rebuilding the visible timeline. */
export interface AgentStepRecord extends Record<string, unknown> {
  iteration?: number
  thought?: string
  reasoning_content?: string
  progress?: string
  progress_event_id?: string
  intermediate_answer?: boolean
  truncated?: boolean
  duration?: number
  timestamp?: string | number
  approvals?: Record<string, unknown>[]
  tool_calls?: Record<string, unknown>[]
  user_messages_before?: string[]
}

export interface ChatMessageImage {
  url: string
  caption?: string
}

export interface ChatMessageAttachment {
  id?: string
  file_name: string
  file_size?: number
  file_type?: string
}

export interface ChatBackgroundWorkEntry {
  state?: unknown
  title?: unknown
  kind?: unknown
  payload?: unknown
}

export interface ChatTimelineEvent extends Record<string, unknown> {
  type?: string
  event_id?: string
  content?: string
  done?: boolean
  thinking?: boolean
  superseded?: boolean
  intermediate_answer?: boolean
  protocol_replaced?: boolean
  is_fallback?: boolean
  truncated?: boolean
  timestamp?: number
  duration?: number
  duration_ms?: number
  completed_at?: number
  startTime?: number
  iteration?: number
  pending?: boolean
  pending_id?: string
  tool_call_id?: string
  tool_name?: string
  arguments?: unknown
  success?: boolean
  output?: unknown
  error?: unknown
  display_type?: string
  tool_data?: Record<string, unknown>
  command_output?: CommandOutputEventData
  resolved?: boolean
  approved?: boolean
  answered?: boolean
  authorized?: boolean
  canceled?: boolean
  abandoned?: boolean
  timed_out?: boolean
  suspended?: boolean
  suspendable?: boolean
  expires_at?: string | null
  requested_at?: number
  timeout_seconds?: number
  hot_wait_seconds?: number
  resolve_reason?: string
  resolve_scope?: string
  risk_level?: string
  kind?: string
  host?: HostApprovalStreamPayload
  service_id?: string
  service_name?: string
  mcp_tool_name?: string
  description?: string
  delegated_task?: string
  args_json?: string
  grant_scope?: string
  grant_lapsed?: string
  request?: AgentPromptRequestPayload | Record<string, unknown>
  response?: AgentPromptResponsePayload | unknown
  reason?: string
  user_message_id?: string
  total_duration_ms?: number
  total_steps?: number
  usage?: TokenUsage
}

/**
 * Shared chat message row used by `useChatStreamHandler`, `chat/index.vue`,
 * `botmsg.vue`, `usermsg.vue`, `docInfo.vue`, `deepThink.vue`, and embed views.
 */
export interface ChatMessage {
  id?: string
  assistant_message_id?: string
  request_id?: string
  role?: 'user' | 'assistant' | string
  content?: string
  created_at?: string
  channel?: string
  is_completed?: boolean
  is_fallback?: boolean
  truncated?: boolean
  run_state?: string
  isAgentMode?: boolean
  isRagMode?: boolean
  hideContent?: boolean
  thinking?: boolean
  thinkContent?: string
  showThink?: boolean
  mentioned_items?: MentionRequestItem[]
  images?: ChatMessageImage[]
  attachments?: ChatMessageAttachment[]
  knowledge_references?: StreamKnowledgeReference[]
  used_memories?: UsedMemory[]
  artifacts?: StreamArtifactView[]
  artifactsCollecting?: boolean
  artifactsPendingCount?: number
  usage?: TokenUsage
  agent_steps?: AgentStepRecord[]
  agent_duration_ms?: number
  agentEventStream?: ChatTimelineEvent[]
  _eventMap?: Map<string, ChatTimelineEvent>
  _pendingToolCalls?: Map<string, ChatTimelineEvent>
  collaborationStatus?: CollaborationStatus
  collaboration_status?: CollaborationStatus
  background_work?: Record<string, ChatBackgroundWorkEntry>
  pending_prompt?: Record<string, unknown>
  prompt_history?: Record<string, unknown>[]
  delegated_prompts?: Record<string, unknown>[]
  pendingHostApproval?: ChatTimelineEvent | null
  persistence_error?: string
  debugRequest?: ChatRequestDebugInfo
  answerFullyRendered?: boolean
  suggestionSet?: MessageSuggestionSet | null
  suggestionLoading?: boolean
  suggestionsDismissed?: boolean
  steer_id?: string
  isSteer?: boolean
  steerForked?: boolean
  _steerPending?: boolean
  _steerFailed?: boolean
  _steerReplayPending?: boolean
  _resumeReplayId?: string
  _resumeReplayEvents?: ChatTimelineEvent[]
  [key: string]: unknown
}

export interface ChatHistoryMessage extends ChatMessage {
  collaboration_status?: CollaborationStatus
  agent_steps?: AgentStepRecord[]
}

export interface ChatSessionDetail {
  id: string
  title?: string
  description?: string
  kind?: string
  tenant_id?: number | string
  is_pinned?: boolean
  pinned_at?: string | null
  host_workspace_dir?: string
  last_request_state?: Record<string, unknown> | null
  created_at?: string
  updated_at?: string
}
