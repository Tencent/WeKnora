import assert from 'node:assert/strict'
import test from 'node:test'

import { sanitizeAgentDisplayText } from './agentDisplayText'

const TOOL_NAME_KEYS = {
  web_search: 'agentStream.tools.webSearch',
  read_file: 'agentStream.tools.readFile',
  shell_exec: 'agentStream.tools.shellExec',
  shell_exec_async: 'agentStream.tools.shellExecAsync',
  thinking: 'agentStream.tools.thinking',
}
const translate = (key: string) => `[${key.split('.').pop()}]`
const sanitize = (text: string) => sanitizeAgentDisplayText(text, TOOL_NAME_KEYS, translate)

const UUID = '123e4567-e89b-12d3-a456-426614174000'

test('code blocks and inline code are shown as written', () => {
  const answer = [
    'Call `main()` and `uuid.uuid4()` here:',
    '',
    '```python',
    'def read_file():',
    `    return "${UUID}"`,
    '',
    'read_file()',
    '```',
  ].join('\n')

  assert.equal(sanitize(answer), answer)
})

test('a fence that is still streaming is not rewritten', () => {
  const partial = '```js\nconst id = web_search()\n'

  assert.equal(sanitize(partial), partial)
})

test('prose still hides internal identifiers', () => {
  assert.equal(
    sanitize(`I ran web_search (chunk_id: ${UUID}) and kept ${UUID} out.`),
    'I ran [webSearch]  and kept  out.',
  )
  assert.equal(sanitize(`Source: \`chunk_id: ${UUID}\``), 'Source: ')
})

test('tool names are matched as whole identifiers', () => {
  assert.equal(sanitize('Ran shell_exec_async, then shell_exec.'), 'Ran [shellExecAsync], then [shellExec].')
  assert.equal(sanitize('See my_web_search_tool.'), 'See my_web_search_tool.')
})

test('ordinary words and brackets in prose are left alone', () => {
  assert.equal(sanitize('Critical thinking: call init() first.'), 'Critical thinking: call init() first.')
})
