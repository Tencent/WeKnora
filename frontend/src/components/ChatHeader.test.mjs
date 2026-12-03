import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import ts from 'typescript'
import { buildSessionMarkdown, collectAllSessionMessages } from '../utils/sessionMarkdown.ts'

const source = readFileSync(new URL('./ChatHeader.vue', import.meta.url), 'utf8')

test('session header shows basename or temporary workspace, never the absolute path', () => {
  assert.match(source, /hostWorkspaceHeaderText/)
  assert.match(source, /chatHeader\.temporaryWorkspace/)
  assert.match(source, /workspaceLabel/)
  assert.doesNotMatch(source, /session\?\.host_workspace_dir\b/)
  assert.doesNotMatch(source, /\{\{\s*session\.host_workspace_dir/)
})

test('copy Markdown forwards the response envelope and opaque continuation to the collector', async () => {
  const start = source.indexOf('async function copyMarkdown(')
  const end = source.indexOf('async function submitDeleteSession(', start)
  const code = ts.transpileModule(source.slice(start, end), {
    compilerOptions: { target: ts.ScriptTarget.ES2022 },
  }).outputText
  const requests = [], notices = [], copied = []
  const context = {
    props: { session: { id: 'session', title: 'History' } },
    busyAction: { value: '' },
    collectAllSessionMessages,
    buildSessionMarkdown,
    getMessageList: async (query) => {
      requests.push(query)
      return {
        success: true,
        data: [{ id: String(requests.length), role: 'user', content: `page ${requests.length}`, created_at: 'same' }],
        next_cursor: requests.length === 1 ? 'opaque+/=' : '',
      }
    },
    t: (key) => key,
    copyText: async (text) => { copied.push(text) },
    MessagePlugin: { success: (key) => notices.push(key), error: (key) => notices.push(key) },
  }
  const copy = new Function(...Object.keys(context), `${code}; return copyMarkdown;`)(...Object.values(context))
  await copy()
  assert.equal(requests.length, 2)
  assert.equal(requests[1].cursor, 'opaque+/=')
  assert.equal(requests[1].created_at, '')
  assert.match(copied[0], /page 1/)
  assert.match(copied[0], /page 2/)
  assert.deepEqual(notices, ['chatHeader.markdownCopied'])
  assert.equal(context.busyAction.value, '')
})
