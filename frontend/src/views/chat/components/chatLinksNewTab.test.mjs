import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import { createMemoryHistory, createRouter } from 'vue-router'
import { pageLinkLocation } from '../../../utils/assistantPageLink.ts'
import { renderChatMarkdown, createChatMarkdownRenderer } from '../../../utils/chatMarkdownRenderer.ts'

const referenceDrawer = readFileSync(
  new URL('../../../components/ChatReferencesDrawer.vue', import.meta.url),
  'utf8',
)
const legacyReferences = readFileSync(new URL('./docInfo.vue', import.meta.url), 'utf8')
const agentStream = readFileSync(new URL('./AgentStreamDisplay.vue', import.meta.url), 'utf8')
const chatView = readFileSync(new URL('../index.vue', import.meta.url), 'utf8')

test('plain chat opens wiki links only for a unique message or request knowledge base', () => {
  const source = readFileSync(new URL('./botmsg.vue', import.meta.url), 'utf8')
  const start = source.indexOf('const handleWikiClick =')
  const end = source.indexOf('const handleMarkdownImageClick =', start)
  assert.ok(start >= 0 && end > start)
  assert.match(source, /@click="handleWikiClick"/)
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/platform/knowledge-bases/:kbId', component: {} },
  ] })
  const opens = []
  const props = { sessionId: 'current' }
  class Element {
    constructor(slug) { this.slug = slug }
    closest(selector) { return selector === 'a.citation-wiki' ? this : null }
    getAttribute(name) { return name === 'data-slug' ? this.slug : null }
  }
  const code = ts.transpile(source.slice(start, end), { target: ts.ScriptTarget.ES2022 })
  const click = vm.runInNewContext(code + '\nhandleWikiClick', {
    props, router, pageLinkLocation, Element,
    window: { open: (...args) => opens.push(args) },
    MessagePlugin: { warning() {} }, t: key => key,
  })
  const request = (ids, scope = {}) => ({
    sessionId: 'current', method: 'POST', body: { knowledge_base_ids: ids, ...scope },
  })
  const ref = knowledge_base_id => ({ knowledge_base_id })
  const uuid = '12345678-0000-4000-8000-123456789012'
  const html = renderChatMarkdown(
    `\`[[products]]\` [[guide/setup|配置说明]]\n\n| 文档 | 版本 |\n| --- | --- |\n| [[articles/${uuid}|Wiki]] | 2026 |`,
    { renderer: createChatMarkdownRenderer(), escapeMarkdown: String, sanitizeHtml: String },
  )
  const slugs = [...html.matchAll(/data-slug="([^"]+)"/g)].map(m => m[1])
  assert.deepEqual(slugs, ['guide/setup', 'articles/' + uuid])
  function follow(session, slug, embeddedMode = false) {
    Object.assign(props, { session, embeddedMode })
    let prevented = false
    click({ target: new Element(slug), preventDefault() { prevented = true }, stopPropagation() {} })
    assert.equal(prevented, true)
    return opens.splice(0)
  }
  assert.deepEqual(follow({ debugRequest: request(['a']) }, slugs[0]), [
    ['/platform/knowledge-bases/a?tab=wiki&slug=guide/setup', '_blank', 'noopener,noreferrer'],
  ])
  assert.deepEqual(follow({ knowledge_references: [ref('a'), ref('a')] }, slugs[1]), [
    ['/platform/knowledge-bases/a?tab=wiki&slug=articles/' + uuid, '_blank', 'noopener,noreferrer'],
  ])
  assert.deepEqual(follow({ mentioned_items: [{ type: 'kb', id: 'a' }] }, slugs[0]), [
    ['/platform/knowledge-bases/a?tab=wiki&slug=guide/setup', '_blank', 'noopener,noreferrer'],
  ])
  // History may lack a request snapshot or a library ID on one document.
  const guide = { chunk_type: 'text', knowledge_id: 'g1-doc', knowledge_base_id: 'g1-kb' }
  const file = { chunk_type: 'text', knowledge_id: 'file-2' }
  for (const slug of slugs) {
    for (const other of [file, { ...file, knowledge_base_id: '  ' }, { ...file, knowledge_base_id: 'kb-b' }]) {
      assert.deepEqual(follow({ knowledge_references: [guide, other] }, slug), [])
    }
    for (const other of [{ ...file, knowledge_base_id: 'g1-kb' }, { chunk_type: 'web_search' }]) {
      assert.deepEqual(follow({ knowledge_references: [guide, other] }, slug), [
        [`/platform/knowledge-bases/g1-kb?tab=wiki&slug=${slug}`, '_blank', 'noopener,noreferrer'],
      ])
    }
  }
  // The composer puts mentions on the outgoing request, not the assistant row.
  for (const [type, field] of [['tag', 'tag_ids'], ['file', 'knowledge_ids']]) {
    const item = { type, id: 'selected', kb_id: 'b' }
    const scope = { [field]: [item.id], mentioned_items: [item] }
    for (const ids of [undefined, ['b']]) {
      assert.deepEqual(follow({ debugRequest: request(ids, scope) }, slugs[0]), [
        ['/platform/knowledge-bases/b?tab=wiki&slug=guide/setup', '_blank', 'noopener,noreferrer'],
      ])
    }
    assert.deepEqual(follow({ debugRequest: request(['a'], scope) }, slugs[0]), [])
    for (const extra of [
      { [field]: ['selected'] },
      { ...scope, [field]: ['selected', 'unmapped'] },
      { ...scope, mentioned_items: [{ ...item, kb_id: undefined }] },
      { ...scope, mentioned_items: [{ ...item, type: type === 'tag' ? 'file' : 'tag' }] },
      { ...scope, mentioned_items: [item, { ...item, kb_id: 'a' }] },
    ]) assert.deepEqual(follow({ debugRequest: request(['b'], extra) }, slugs[0]), [])
  }
  for (const session of [
    {}, { debugRequest: { ...request(['a']), sessionId: 'other' } },
    { debugRequest: request(['a', 'b']) },
    { knowledge_references: [ref('a'), ref('b')] },
    { knowledge_references: [ref('a')], debugRequest: request(['b']) },
    { knowledge_references: [ref('a')], mentioned_items: [{ type: 'file', id: 'doc', kb_id: 'b' }] },
    { knowledge_references: [{ ...ref('a'), chunk_type: 'web_search' }] },
  ]) assert.deepEqual(follow(session, slugs[0]), [])
  assert.deepEqual(follow({ knowledge_references: [ref('a')] }, slugs[0], true), [])
})

test('reference document links open in a new tab', () => {
  assert.match(
    referenceDrawer,
    /:href="getDocumentHref\(item\)"[\s\S]*?target="_blank"[\s\S]*?rel="noopener noreferrer"/,
  )
  assert.match(
    legacyReferences,
    /:href="getDocumentHref\(group\)"[\s\S]*?target="_blank"[\s\S]*?rel="noopener noreferrer"/,
  )
})

test('wiki drawer navigation and citation fallbacks open in a new tab', () => {
  assert.match(
    agentStream,
    /:href="wikiGraphHref"[\s\S]*?target="_blank"[\s\S]*?rel="noopener noreferrer"/,
  )
  assert.match(agentStream, /window\.open\(href, '_blank', 'noopener,noreferrer'\)/)
  assert.doesNotMatch(agentStream, /router\.push\(/)
})

test('agent citations recover drawer references from retrieval tool events', () => {
  assert.match(
    agentStream,
    /const getReferencesForDrawer = \([\s\S]*?props\.session\?\.knowledge_references[\s\S]*?props\.session\?\.agentEventStream[\s\S]*?getToolReferenceItems\(event\)/,
  )
  assert.match(
    agentStream,
    /const refs = getReferencesForDrawer\(refsOverride\)[\s\S]*?referencesDrawer\.open\(/,
  )
  assert.match(
    agentStream,
    /chunk_ids: group\.chunks\.map\(\(chunk\) => chunk\.chunk_id\)\.filter\(Boolean\)/,
  )
  assert.equal(
    agentStream.match(/knowledgeReferences: getReferencesForDrawer\(\)|getReferencesForDrawer\(\),/g)?.length,
    3,
  )
  assert.match(
    referenceDrawer,
    /watch\(highlight,[\s\S]*?scrollToHighlight\(\)/,
  )
  assert.equal(
    agentStream.match(/documentTitle: title,[\s\S]*?knowledgeBaseId: kbId,/g)?.length,
    2,
  )
})

test('wiki tool results use the right-side references drawer', () => {
  assert.match(
    agentStream,
    /toolName === 'wiki_search' \|\| toolName === 'wiki_read_page'[\s\S]*?parseWikiToolReferences/,
  )
  assert.match(
    agentStream,
    /toolName === 'list_knowledge_chunks' \|\| toolName === 'wiki_read_source_doc'/,
  )
  assert.match(
    agentStream,
    /const isReferenceDrawerTool =[\s\S]*?toolName === 'wiki_search'[\s\S]*?toolName === 'wiki_read_page'[\s\S]*?toolName === 'wiki_read_source_doc'/,
  )
  assert.match(agentStream, /WIKI_EDIT_TOOL_NAMES\.has\(String\(toolName \|\| ''\)\)/)
  assert.match(agentStream, /WIKI_ISSUE_TOOL_NAMES\.has\(String\(toolName \|\| ''\)\)/)
})

test('citation highlighting waits for drawer entry and only scrolls its own body', () => {
  assert.match(referenceDrawer, /@after-enter="handlePanelAfterEnter"/)
  assert.match(referenceDrawer, /if \(!panelEntered\.value\) return/)
  assert.match(referenceDrawer, /container\.scrollTo\(\{ top: Math\.max\(0, nextTop\), behavior: 'smooth' \}\)/)
  assert.doesNotMatch(referenceDrawer, /el\.scrollIntoView\(/)
})

test('references drawer smoothly shifts the chat area while opening', () => {
  assert.match(referenceDrawer, /\.chat-references-panel \{[\s\S]*?position: fixed;/)
  assert.match(chatView, /'has-references-panel': referencesDrawerVisible/)
  assert.match(chatView, /transition: padding-right (?:0\.3s|var\(--app-motion-slow\)) cubic-bezier\(0\.22, 0\.61, 0\.36, 1\)/)
  // The panel widens while showing an original document; 420px is the list width.
  assert.match(chatView, /&\.has-references-panel:not\(\.is-embedded\)[\s\S]*?padding-right:\s*var\(--references-panel-width, 420px\)/)
})
