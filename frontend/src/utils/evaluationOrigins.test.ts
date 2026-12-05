import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { EvaluationItem } from '../api/evaluation.ts'
import { passageIdentityObservation } from './evaluationOrigins.ts'

function fixture() {
  const dataset = 'jsonl:identity-fixture:' + 'a'.repeat(64)
  const scope = { runId: 'run', itemRunId: 'run', tenantId: 7, datasetId: dataset }
  const entries = ['noise', 'gold'].map((id, ordinal) => ({ chunk_id: 'chunk-' + id, origin: {
    contract: 'evaluation-passage-origin-v1', dataset_reference: dataset, dataset_version: 'a'.repeat(64),
    ordinal, passage_id: id, original_sha256: 'b'.repeat(64), stored_sha256: 'b'.repeat(64),
  } }))
  const manifest = { contract: 'evaluation-passage-origin-v1', run_id: 'run', tenant_id: 7,
    dataset_reference: dataset, knowledge_base_id: 'isolated', knowledge_id: 'document', entries }
  const item: EvaluationItem = { index: 0, run_id: 'run', state: 'completed', latency_ms: 1,
    input: { standard_evidence: { kind: 'answerable', expected_access: 'allow', relevant_passage_ids: ['gold'] } },
    outcome: { origin_contract: manifest.contract, search_errors_required: true,
      search: entries.map(entry => ({ id: entry.chunk_id, knowledge_base_id: 'isolated', knowledge_id: 'document', content: 'identical text' })),
      search_origins: entries.map((entry, index) => ({ status: 'verified_stored_chunk', chunk_id: entry.chunk_id, manifest_entry: index })),
    } }
  return { item, manifest, scope }
}
test('identical text from the wrong Passage ID does not earn relevance credit', () => {
  const f = fixture()
  assert.deepEqual(passageIdentityObservation(f.item, f.manifest, f.scope, 'search'), {
    contract_version: 'declared-passage-id-relevance-v1', status: 'evaluated', returned_slots: 2, relevant_passage_count: 1, unique_relevant_hits: 1,
    precision: .5, recall: 1, reciprocal_first_match: .5,
  })
})
test('duplicate hits consume slots without multiplying relevant evidence', () => {
  const f = fixture(), outcome = f.item.outcome as any
  outcome.search = [outcome.search[1], outcome.search[1]]
  outcome.search_origins = [outcome.search_origins[1], outcome.search_origins[1]]
  const result = passageIdentityObservation(f.item, f.manifest, f.scope, 'search')
  assert.equal(result.precision, .5); assert.equal(result.recall, 1); assert.equal(result.unique_relevant_hits, 1)
})
test('unverified slots preserve unknown outcomes instead of producing zero or inflated metrics', () => {
  for (const damage of [(o: any) => { o.search[0] = null }, (o: any) => { o.search_origins[0].status = 'expanded_or_changed_body' },
    (o: any) => { o.search_origins[0].manifest_entry = 999 }, (o: any) => { o.search[0].knowledge_id = 'other' }]) {
    const f = fixture(); damage(f.item.outcome)
    const result = passageIdentityObservation(f.item, f.manifest, f.scope, 'search')
    assert.equal(result.status, 'not_evaluated'); assert.equal(result.unverified_slots, 1)
    assert.equal(result.precision, undefined); assert.equal(result.reciprocal_first_match, undefined)
  }
})
test('source metrics refuse wrong run, workspace, dataset and incomplete manifests', () => {
  for (const damage of [(f: any) => { f.scope.runId = 'other' }, (f: any) => { f.scope.tenantId = 8 },
    (f: any) => { f.scope.datasetId = 'other' }, (f: any) => { f.item.run_id = 'other' },
    (f: any) => { f.manifest.entries[0].origin.ordinal = 1 }, (f: any) => { f.manifest.entries[0].origin.passage_id = 'gold' },
    (f: any) => { f.manifest.entries[0].origin.dataset_version = 'c'.repeat(64) },
    (f: any) => { f.manifest.entries[0].origin.stored_sha256 = '' }]) {
    const f = fixture(); damage(f)
    const result = passageIdentityObservation(f.item, f.manifest, f.scope, 'search')
    assert.equal(result.status, 'not_evaluated'); assert.equal(result.recall, undefined)
  }
})
test('completed empty recall is different from an absent historical ranking or failed call', () => {
  const f = fixture(), outcome = f.item.outcome as any
  outcome.search = []; outcome.search_origins = []
  assert.equal(passageIdentityObservation(f.item, f.manifest, f.scope, 'search').recall, 0)
  delete outcome.search
  assert.equal(passageIdentityObservation(f.item, f.manifest, f.scope, 'search').reason, 'ranking_not_recorded')
  f.item.state = 'unknown'
  assert.equal(passageIdentityObservation(f.item, f.manifest, f.scope, 'search').reason, 'unconfirmed_question')
})
test('missing standards, no-answer cases and missing Rerank observations do not become zero scores', () => {
  const f = fixture()
  assert.equal(passageIdentityObservation(f.item, f.manifest, f.scope, 'rerank').reason, 'ranking_not_recorded')
  const standard = (f.item.input as any).standard_evidence
  standard.relevant_passage_ids = ['absent']
  assert.equal(passageIdentityObservation(f.item, f.manifest, f.scope, 'search').reason, 'standard_passage_missing_from_corpus')
  standard.kind = 'no-answer'
  assert.equal(passageIdentityObservation(f.item, f.manifest, f.scope, 'search').status, 'not_applicable')
  standard.kind = 'answerable'; standard.expected_access = 'deny'
  assert.equal(passageIdentityObservation(f.item, f.manifest, f.scope, 'search').reason, 'access_expectation_not_recorded')
})
