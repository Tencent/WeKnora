import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'
import * as finalContent from '../utils/finalArtifactContent.ts'
import * as history from '../utils/rag-pipeline-history.ts'
import * as timestamps from '../utils/messageTimestamp.ts'
import * as steering from '../utils/steerStreamFork.ts'
import * as dataChange from '../utils/assistantDataChange.ts'
import * as thinkBlocks from '../utils/thinkBlocks.ts'
import * as hostApproval from '../views/chat/components/hostApproval.ts'
import type { useChatStreamHandler as StreamHandler } from './useChatStreamHandler.ts'

// Regression test for the mid-answer agent switch: the display layout
// (reasoning timeline vs quick-answer) is pinned when the question is sent
// and must not flip when the user selects another agent while the answer
// streams in — switching used to collapse the reasoning/tool timeline until
// a refresh.
const source = readFileSync(new URL('./useChatStreamHandler.ts', import.meta.url), 'utf8')
const compiled = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const modules: Record<string, unknown> = {
  vue, 'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
  '@/utils/finalArtifactContent': finalContent,
  '@/utils/rag-pipeline-history': history,
  '@/utils/messageTimestamp': timestamps,
  '@/utils/steerStreamFork': steering,
  '@/utils/assistantDataChange': dataChange,
  '@/utils/thinkBlocks': thinkBlocks,
  '@/views/chat/components/hostApproval': hostApproval,
}
const exports: { useChatStreamHandler?: typeof StreamHandler } = {}
vm.runInNewContext(compiled, {
  exports, console,
  require: (id: string) => {
    assert.ok(id in modules, `unexpected import ${id}`)
    return modules[id]
  },
})
const useChatStreamHandler = exports.useChatStreamHandler!

test('switching agents mid-answer keeps the pinned display mode', () => {
  let agentStream = true
  const messagesList = vue.reactive<Record<string, any>[]>([])
  const handler = useChatStreamHandler({
    messagesList, loading: vue.ref(false), isReplying: vue.ref(false),
    currentAssistantMessageId: vue.ref(''), fullContent: vue.ref(''),
    isAgentStreamSession: () => agentStream, scrollToBottom() {},
  })

  // sendMsg pins the question's mode, then the user switches agents before
  // the next stream event arrives.
  handler.prepareForNewOutgoingMessage()
  handler.pinOutgoingStreamMode(agentStream)
  agentStream = false

  handler.processStreamChunk({
    id: 'r1', response_type: 'answer', content: 'partial answer', done: false, data: {},
  })

  const row = [...messagesList].reverse().find((m) => m.role === 'assistant')
  assert.ok(row, 'an assistant row was created')
  // Pinned reasoning question stays on the reasoning layout even though the
  // currently selected agent is now a quick-answer one.
  assert.equal(row.isRagMode, false)
})
