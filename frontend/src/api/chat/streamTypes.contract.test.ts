import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'
import {
  BACKEND_STREAM_RESPONSE_TYPES,
  EXTRA_WIRE_STREAM_RESPONSE_TYPES,
  STREAM_RESPONSE_TYPES,
  type ChatMessage,
  type ChatStreamEvent,
  type StreamResponseType,
} from './streamTypes.ts'
import * as finalContent from '../../utils/finalArtifactContent.ts'
import * as history from '../../utils/rag-pipeline-history.ts'
import * as timestamps from '../../utils/messageTimestamp.ts'
import * as steering from '../../utils/steerStreamFork.ts'
import * as dataChange from '../../utils/assistantDataChange.ts'
import * as thinkBlocks from '../../utils/thinkBlocks.ts'
import * as hostApproval from '../../views/chat/components/hostApproval.ts'
import type { useChatStreamHandler as StreamHandler } from '../../composables/useChatStreamHandler.ts'

const repoRootDir = fileURLToPath(new URL('../../../../', import.meta.url))
const goTypesDir = join(repoRootDir, 'internal', 'types')
const goChatTypesSource = readFileSync(join(goTypesDir, 'chat.go'), 'utf8')
const tsStreamTypesSource = readFileSync(
  new URL('./streamTypes.ts', import.meta.url),
  'utf8',
)

function stripGoComments(source: string): string {
  return source
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/\/\/[^\n]*/g, '')
}

/**
 * Extracts every Go `ResponseType` constant across `internal/types/*.go`,
 * including both explicit (`Name ResponseType = "x"`) and type-inherited
 * (`Name = "x"`) entries inside the `ResponseType` `const (...)` block.
 */
function extractBackendResponseTypes(): string[] {
  const values: string[] = []
  const seen = new Set<string>()
  const add = (value: string) => {
    if (!seen.has(value)) {
      seen.add(value)
      values.push(value)
    }
  }

  // 1. Parse the primary `const (...)` block immediately following `type ResponseType string`.
  const cleanedChat = stripGoComments(goChatTypesSource)
  const typeBlockMatch = cleanedChat.match(/type\s+ResponseType\s+string\s+const\s*\(([\s\S]*?)\)/)
  assert.ok(typeBlockMatch, 'failed to locate `type ResponseType string` const block in internal/types/chat.go')
  const blockConstPattern = /^\s*(\w+)(?:\s+ResponseType)?\s*=\s*"([^"]+)"/gm
  let match: RegExpExecArray | null
  while ((match = blockConstPattern.exec(typeBlockMatch[1])) !== null) {
    add(match[2])
  }

  // 2. Also scan all `internal/types/*.go` files for any `ResponseType`-typed constant declared elsewhere.
  for (const entry of readdirSync(goTypesDir)) {
    if (!entry.endsWith('.go') || entry.endsWith('_test.go')) continue
    const cleaned = stripGoComments(readFileSync(join(goTypesDir, entry), 'utf8'))
    const explicitPattern = /\b\w+\s+ResponseType\s*=\s*"([^"]+)"/g
    while ((match = explicitPattern.exec(cleaned)) !== null) {
      add(match[1])
    }
  }
  return values
}

function listNonTestGoFiles(dir: string): string[] {
  const files: string[] = []
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name)
    if (entry.isDirectory()) {
      files.push(...listNonTestGoFiles(full))
    } else if (entry.name.endsWith('.go') && !entry.name.endsWith('_test.go')) {
      files.push(full)
    }
  }
  return files
}

/**
 * Scans Go handler/service SSE emitters for literal `response_type` strings
 * emitted outside the `internal/types/chat.go` constant block
 * (e.g. `types.ResponseType("...")`, `ResponseType: "..."`, `"response_type": "..."`).
 */
function extractGoWireLiteralResponseTypes(): string[] {
  const dirs = [
    join(repoRootDir, 'internal', 'handler'),
    join(repoRootDir, 'internal', 'application', 'service'),
  ]
  const found = new Set<string>()
  const patterns = [
    /\btypes\.ResponseType\("([^"]+)"\)/g,
    /\bResponseType:\s*"([^"]+)"/g,
    /"response_type":\s*"([^"]+)"/g,
  ]
  for (const dir of dirs) {
    for (const file of listNonTestGoFiles(dir)) {
      const cleaned = stripGoComments(readFileSync(file, 'utf8'))
      for (const pattern of patterns) {
        pattern.lastIndex = 0
        let match: RegExpExecArray | null
        while ((match = pattern.exec(cleaned)) !== null) {
          found.add(match[1])
        }
      }
    }
  }
  return [...found].sort()
}

test('frontend BACKEND_STREAM_RESPONSE_TYPES matches every Go ResponseType constant in internal/types', () => {
  const backendTypes = extractBackendResponseTypes()
  assert.ok(
    backendTypes.length >= 30,
    `expected at least 30 Go ResponseType constants in internal/types/chat.go, found ${backendTypes.length}`,
  )

  const backendSet = new Set(backendTypes)
  const frontendSet = new Set<string>(BACKEND_STREAM_RESPONSE_TYPES)

  assert.equal(
    backendSet.size,
    backendTypes.length,
    'duplicate ResponseType values found in internal/types',
  )
  assert.equal(
    frontendSet.size,
    BACKEND_STREAM_RESPONSE_TYPES.length,
    'duplicate entries found in BACKEND_STREAM_RESPONSE_TYPES',
  )

  const missingInFrontend = backendTypes.filter((t) => !frontendSet.has(t))
  const extraInFrontend = [...frontendSet].filter((t) => !backendSet.has(t))

  assert.deepEqual(
    missingInFrontend,
    [],
    `Go internal/types defines ResponseType constant(s) missing from frontend/src/api/chat/streamTypes.ts: ${missingInFrontend.join(', ')}`,
  )
  assert.deepEqual(
    extraInFrontend,
    [],
    `frontend/src/api/chat/streamTypes.ts lists backend ResponseType(s) no longer present in internal/types: ${extraInFrontend.join(', ')}`,
  )
  assert.equal(BACKEND_STREAM_RESPONSE_TYPES.length, backendTypes.length)
})

test('EXTRA_WIRE_STREAM_RESPONSE_TYPES matches extra literal response_type values emitted by Go handlers/services', () => {
  const backendSet = new Set<string>(BACKEND_STREAM_RESPONSE_TYPES)
  const overlap = EXTRA_WIRE_STREAM_RESPONSE_TYPES.filter((t) => backendSet.has(t))
  assert.deepEqual(
    overlap,
    [],
    `wire extra event(s) are now declared in internal/types/chat.go and should move into BACKEND_STREAM_RESPONSE_TYPES: ${overlap.join(', ')}`,
  )
  const goExtraWireLiterals = extractGoWireLiteralResponseTypes().filter((t) => !backendSet.has(t))
  assert.deepEqual(
    [...EXTRA_WIRE_STREAM_RESPONSE_TYPES].sort(),
    goExtraWireLiterals,
    'EXTRA_WIRE_STREAM_RESPONSE_TYPES must match non-constant literal response_type strings emitted by Go handlers/services',
  )
  assert.equal(
    STREAM_RESPONSE_TYPES.length,
    BACKEND_STREAM_RESPONSE_TYPES.length + EXTRA_WIRE_STREAM_RESPONSE_TYPES.length,
  )
})

test('every StreamResponseType has a dedicated discriminated union variant in streamTypes.ts', () => {
  const variantPattern = /response_type:\s*'([^']+)'/g
  const declaredVariants = new Set<string>()
  let match: RegExpExecArray | null
  while ((match = variantPattern.exec(tsStreamTypesSource)) !== null) {
    declaredVariants.add(match[1])
  }

  const missingVariants = STREAM_RESPONSE_TYPES.filter((t) => !declaredVariants.has(t))
  assert.deepEqual(
    missingVariants,
    [],
    `StreamResponseType(s) missing a dedicated ChatStreamEvent variant: ${missingVariants.join(', ')}`,
  )
})

// Load the full production useChatStreamHandler module to exercise end-to-end
// typed SSE event dispatch without mocking internal handler helpers.
const handlerSource = readFileSync(
  new URL('../../composables/useChatStreamHandler.ts', import.meta.url),
  'utf8',
)
const compiledHandler = ts.transpileModule(handlerSource, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const handlerModules: Record<string, unknown> = {
  vue,
  'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
  '@/utils/finalArtifactContent': finalContent,
  '@/utils/rag-pipeline-history': history,
  '@/utils/messageTimestamp': timestamps,
  '@/utils/steerStreamFork': steering,
  '@/utils/assistantDataChange': dataChange,
  '@/utils/thinkBlocks': thinkBlocks,
  '@/views/chat/components/hostApproval': hostApproval,
}
const handlerExports: { useChatStreamHandler?: typeof StreamHandler } = {}
vm.runInNewContext(compiledHandler, {
  exports: handlerExports,
  module: { exports: handlerExports },
  console,
  setTimeout,
  clearTimeout,
  require: (id: string) => {
    if (id in handlerModules) return handlerModules[id]
    throw new Error(`unexpected require in useChatStreamHandler: ${id}`)
  },
})
const useChatStreamHandler = handlerExports.useChatStreamHandler!

function createHandlerFixture(isAgentMode: boolean) {
  const messagesList = vue.reactive<ChatMessage[]>([])
  const loading = vue.ref(true)
  const isReplying = vue.ref(true)
  const currentAssistantMessageId = vue.ref('')
  const fullContent = vue.ref('')
  const errors: string[] = []
  const completedTurns: ChatMessage[] = []
  const replyTexts: string[] = []
  let stoppedCount = 0

  const handler = useChatStreamHandler({
    messagesList,
    loading,
    isReplying,
    currentAssistantMessageId,
    fullContent,
    isAgentStreamSession: () => isAgentMode,
    scrollToBottom: () => undefined,
    onError: (msg) => errors.push(msg),
    onTurnComplete: (msg) => completedTurns.push(msg),
    onReplyComplete: (content) => replyTexts.push(content),
    onGenerationStopped: () => { stoppedCount += 1 },
  })

  return {
    handler,
    messagesList,
    loading,
    isReplying,
    currentAssistantMessageId,
    fullContent,
    errors,
    completedTurns,
    replyTexts,
    get stoppedCount() {
      return stoppedCount
    },
  }
}

test('typed agent SSE lifecycle dispatches core events end to end', () => {
  const f = createHandlerFixture(true)
  const events: ChatStreamEvent[] = [
    {
      response_type: 'agent_query',
      id: 'req-1',
      assistant_message_id: 'msg-1',
      session_id: 'sess-1',
      data: {
        session_id: 'sess-1',
        assistant_message_id: 'msg-1',
        request_id: 'req-1',
      },
    },
    {
      response_type: 'heartbeat',
    },
    {
      response_type: 'session_title',
      id: 'req-1',
      content: 'Type Safety PR',
      data: { session_id: 'sess-1', title: 'Type Safety PR' },
    },
    {
      response_type: 'thinking',
      id: 'req-1',
      content: 'Planning steps',
      done: false,
      data: { event_id: 'think-1', iteration: 0 },
    },
    {
      response_type: 'thinking',
      id: 'req-1',
      content: '',
      done: true,
      data: { event_id: 'think-1', duration_ms: 420 },
    },
    {
      response_type: 'progress',
      id: 'req-1',
      content: 'Reading docs',
      done: true,
      data: { event_id: 'prog-1', iteration: 0 },
    },
    {
      response_type: 'references',
      id: 'req-1',
      data: {
        references: [
          {
            id: 'chunk-1',
            knowledge_id: 'kb-doc-1',
            knowledge_title: 'SSE Spec',
            content: 'ResponseType list',
          },
        ],
      },
    },
    {
      response_type: 'tool_call',
      id: 'req-1',
      data: {
        tool_call_id: 'tc-1',
        tool_name: 'shell_exec',
        arguments: { command: 'echo ok' },
      },
    },
    {
      response_type: 'command_output',
      id: 'req-1',
      data: {
        tool_call_id: 'tc-1',
        command: 'echo ok',
        output: 'ok\n',
        done: true,
      },
    },
    {
      response_type: 'tool_result',
      id: 'req-1',
      data: {
        tool_call_id: 'tc-1',
        tool_name: 'shell_exec',
        success: true,
        output: 'ok\n',
        duration_ms: 85,
      },
    },
    {
      response_type: 'agent_prompt_required',
      id: 'req-1',
      data: {
        pending_id: 'prompt-1',
        kind: 'ask_user',
        suspendable: true,
        request: { question: 'Proceed?', options: ['Yes', 'No'] },
      },
    },
    {
      response_type: 'run_suspended',
      id: 'req-1',
      data: {
        pending_id: 'prompt-1',
        kind: 'ask_user',
        expires_at: null,
      },
    },
    {
      response_type: 'agent_prompt_resolved',
      id: 'req-1',
      data: {
        pending_id: 'prompt-1',
        kind: 'ask_user',
        answered: true,
        response: { selected: ['Yes'] },
      },
    },
    {
      response_type: 'run_resumed',
      id: 'req-1',
      data: { pending_id: 'prompt-1' },
    },
    {
      response_type: 'collaboration_status',
      id: 'req-1',
      data: {
        group_id: 'grp-1',
        revision: 2,
        tasks: [
          {
            id: 't1',
            name: 'auditor',
            agent_id: 'a1',
            session_id: 'child-1',
            run_id: 'run-1',
            status: 'succeeded',
          },
        ],
      },
    },
    {
      response_type: 'artifacts_pending',
      id: 'req-1',
      data: { count: 1 },
    },
    {
      response_type: 'answer',
      id: 'req-1',
      content: 'All 30 events aligned.',
      done: true,
      data: { event_id: 'ans-1' },
    },
    {
      response_type: 'complete',
      id: 'req-1',
      done: true,
      data: {
        total_steps: 1,
        total_duration_ms: 1500,
        final_content: 'All 30 events aligned.',
        artifacts: [{ file_name: 'report.md', file_type: '.md', file_size: 128 }],
        usage: { prompt_tokens: 100, completion_tokens: 20, total_tokens: 120 },
      },
    },
  ]

  for (const event of events) {
    f.handler.processStreamChunk(event)
  }

  assert.equal(f.messagesList.length, 1)
  const msg = f.messagesList[0]
  assert.equal(msg.id, 'msg-1')
  assert.equal(msg.isAgentMode, true)
  assert.equal(msg.is_completed, true)
  assert.equal(msg.run_state, '')
  assert.equal(msg.content, 'All 30 events aligned.')
  assert.equal(msg.knowledge_references?.length, 1)
  assert.equal(msg.knowledge_references?.[0].knowledge_title, 'SSE Spec')
  assert.equal(msg.collaborationStatus?.revision, 2)
  assert.equal(msg.artifacts?.length, 1)
  assert.equal(msg.artifacts?.[0].file_name, 'report.md')
  assert.equal(msg.artifactsCollecting, false)
  assert.equal(msg.usage?.total_tokens, 120)

  const timeline = msg.agentEventStream || []
  assert.equal(timeline.find((e) => e.type === 'thinking')?.duration_ms, 420)
  assert.equal(timeline.find((e) => e.type === 'progress')?.content, 'Reading docs')
  const toolEvent = timeline.find((e) => e.type === 'tool_call')
  assert.equal(toolEvent?.pending, false)
  assert.equal(toolEvent?.success, true)
  assert.equal(toolEvent?.output, 'ok\n')
  assert.equal(toolEvent?.command_output?.output, 'ok\n')
  const promptEvent = timeline.find((e) => e.type === 'agent_prompt_required')
  assert.equal(promptEvent?.resolved, true)
  assert.equal(promptEvent?.answered, true)
  assert.equal(promptEvent?.suspended, true)

  assert.equal(f.isReplying.value, false)
  assert.equal(f.loading.value, false)
  assert.equal(f.completedTurns.length, 1)
  assert.equal(f.replyTexts[0], 'All 30 events aligned.')
  assert.deepEqual(f.errors, [])
})

test('typed error and stop events settle agent and quick-answer runs cleanly', () => {
  const agent = createHandlerFixture(true)
  agent.handler.processStreamChunk({
    response_type: 'agent_query',
    id: 'req-err',
    assistant_message_id: 'msg-err',
  })
  agent.handler.processStreamChunk({
    response_type: 'error',
    id: 'req-err',
    content: 'Provider timeout',
    done: true,
    data: { stage: 'agent_execution', error: 'Provider timeout' },
  })
  assert.equal(agent.errors.length, 1)
  assert.equal(agent.errors[0], 'Provider timeout')
  assert.equal(agent.isReplying.value, false)
  assert.equal(agent.loading.value, false)

  const quick = createHandlerFixture(false)
  quick.handler.processStreamChunk({
    response_type: 'references',
    id: 'req-qa',
    knowledge_references: [{ id: 'c1', knowledge_title: 'FAQ', content: 'Answer body' }],
  })
  quick.handler.processStreamChunk({
    response_type: 'answer',
    id: 'req-qa',
    content: 'Quick reply',
    done: false,
  })
  quick.handler.processStreamChunk({
    response_type: 'stop',
    id: 'req-qa',
    done: true,
    data: { session_id: 'sess-qa', message_id: 'req-qa', reason: 'user_stop' },
  })
  assert.equal(quick.messagesList.length, 1)
  assert.equal(quick.messagesList[0].content, 'Quick reply')
  assert.equal(quick.messagesList[0].knowledge_references?.length, 1)
  assert.equal(quick.messagesList[0].is_completed, true)
  assert.equal(quick.stoppedCount, 1)
  assert.equal(quick.isReplying.value, false)
  assert.equal(quick.loading.value, false)
})

// Compile-time check that StreamResponseType accepts every backend + wire event literal.
const _checkedResponseTypes: readonly StreamResponseType[] = STREAM_RESPONSE_TYPES
assert.ok(_checkedResponseTypes.length >= 33)
