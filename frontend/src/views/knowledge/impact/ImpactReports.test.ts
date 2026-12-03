import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'

const view = readFileSync(new URL('./ImpactReports.vue', import.meta.url), 'utf8')
const host = readFileSync(new URL('../KnowledgeBase.vue', import.meta.url), 'utf8')
const api = readFileSync(new URL('../../../api/requirement-impact/index.ts', import.meta.url), 'utf8')

test('knowledge base exposes the impact tab and mounts the report view', () => {
  assert.match(host, /'impact'/)
  assert.match(host, /import ImpactReports from '\.\/impact\/ImpactReports\.vue'/)
  assert.match(host, /<ImpactReports v-if="activeKbTab === 'impact' && kbId"/)
  // the documents fallback must not swallow the impact tab on non-wiki KBs
  assert.match(host, /activeKbTab !== 'gallery' && activeKbTab !== 'impact'/)
})

test('needs_review is rendered as 范围待确认, never as no-regression', () => {
  assert.match(view, /statusNeedsReview/)
  assert.match(view, /itemNeedsReview/)
  assert.doesNotMatch(view, /无需回归/)
  assert.match(view, /noEvidence/)
})

test('reports show scan vs write volumes and version-pair evidence', () => {
  assert.match(view, /statsScan/)
  assert.match(view, /statsWrite/)
  assert.match(view, /versionBefore/)
  assert.match(view, /versionAfter/)
  assert.match(view, /e\.source/)
})

test('analysis offers both incremental and full-rebuild modes against the persisted API', () => {
  assert.match(view, /analyze\('incremental'\)/)
  assert.match(view, /analyze\('full'\)/)
  assert.match(api, /impact-analysis/)
  assert.match(api, /impact-reports/)
})

const workbench = readFileSync(new URL('./IterationWorkbench.vue', import.meta.url), 'utf8')

test('case workbench connects requirement selection and upload to generation and per-case evidence', () => {
  assert.match(host, /<IterationWorkbench v-if="activeKbTab === 'iteration'/)
  assert.match(workbench, /listKnowledgeFiles\(props.knowledgeBaseId/)
  assert.match(workbench, /uploadKnowledgeFile\(props.knowledgeBaseId, \{ file \}\)/)
  assert.match(workbench, /select\(doc.id\)/)
  assert.match(workbench, /generateIterationCases\(props.knowledgeBaseId, selected.value\)/)
  assert.match(api, /iteration-cases/)
  assert.match(workbench, /v-for="item in draft.cases"/)
  assert.match(workbench, /item.expected/)
  assert.match(workbench, /v-for="link in item.links"/)
  assert.match(workbench, /showEvidence\(link.target\)/)
})
