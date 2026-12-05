import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { EvaluationRun, EvaluationItem } from '../api/evaluation.ts'
import { evaluationABReport } from './evaluationReport.ts'

function run(id: string, total = 21): EvaluationRun {
  return {
    id, state: 'succeeded', revision: 4, control: 'run', total, finished: total, created_at: '',
    pipeline_steps_started: total + 1, pipeline_step_budget: total + 1,
    config: {
      mode: 'hybrid', dataset_id: 'jsonl:spec:frozen', knowledge_base_id: '', top_k: 5,
      max_questions: 30, max_output_tokens: 256, model_config_hash: 'fixed',
      engine_revision: id, search_errors_required: true,
    },
    detail: { metric: { retrieval_metrics: { recall: id === 'baseline' ? .5 : 1 }, generation_metrics: {} } },
  }
}
function items(r: EvaluationRun): EvaluationItem[] {
  return Array.from({ length: r.total + 1 }, (_, n) => ({
    index: n - 1, run_id: r.id, invocation_id: r.id + '-' + n, state: 'completed', latency_ms: n * 10,
    input: n === 0 ? { corpus_sha256: 'a'.repeat(64) } : { question: 'spec ' + n, evidence: '001 and 12.50%' },
    outcome: { search: [{ id: 'chunk-' + n }], answer: 'retained ' + r.id, usage_observed: false },
  }))
}

test('A/B report exports every actual receipt over bounded serial pages with fixed provenance', async () => {
  const a = run('baseline'), b = run('candidate')
  const calls: [string, number][] = []
  const report = await evaluationABReport(a, b, async (id, offset) => {
    calls.push([id, offset])
    const r = id === a.id ? a : b
    return { data: r, items: items(r).slice(offset, offset + 20) }
  }, () => true)
  assert.deepEqual(calls, [['baseline', 0], ['baseline', 20], ['candidate', 0], ['candidate', 20]])
  assert.equal(report.baseline.items.length, 22)
  assert.equal(report.question_comparisons.length, 21)
  assert.equal(report.question_comparisons[20]?.index, 20)
  assert.equal(report.baseline.run.config.engine_revision, 'baseline')
  assert.equal(report.candidate.run.config.engine_revision, 'candidate')
  assert.deepEqual(report.metrics, [{ key: 'recall', baseline: .5, candidate: 1, delta: .5 }])
  assert.equal(report.limitations.business_acceptance, 'NOT_VERIFIED_BY_EXPORT')
})

test('source-ID observations use the current workspace and leave old unbound runs unscored', async () => {
  const a = run('baseline', 1), b = run('candidate', 1)
  a.config.dataset_id = b.config.dataset_id = 'jsonl:source-report:' + 'c'.repeat(64)
  const saved = (r: EvaluationRun) => {
    const rows = items(r)
    const entries = ['noise', 'gold'].map((id, ordinal) => ({ chunk_id: r.id + '-' + id, origin: {
      contract: 'evaluation-passage-origin-v1', dataset_reference: r.config.dataset_id,
      dataset_version: 'c'.repeat(64), passage_id: id, ordinal,
      original_sha256: 'b'.repeat(64), stored_sha256: 'b'.repeat(64),
    } }))
    rows[0]!.outcome = r.id === a.id ? { knowledge_id: 'legacy' } : { origin_manifest: {
      contract: 'evaluation-passage-origin-v1', run_id: r.id, tenant_id: 7,
      dataset_reference: r.config.dataset_id, knowledge_base_id: 'isolated', knowledge_id: 'doc', entries,
    } }
    rows[1]!.input = { standard_evidence: { kind: 'answerable', expected_access: 'allow', relevant_passage_ids: ['gold'] } }
    rows[1]!.outcome = {
      origin_contract: 'evaluation-passage-origin-v1', search_errors_required: true,
      search: entries.map(entry => ({ id: entry.chunk_id, knowledge_base_id: 'isolated', knowledge_id: 'doc', content: 'same text' })),
      search_origins: entries.map((entry, index) => ({ status: 'verified_stored_chunk', chunk_id: entry.chunk_id, manifest_entry: index })),
    }
    return rows
  }
  for (const tenant of [7, 8, undefined]) {
    let calls = 0
    const report = await evaluationABReport(a, b, async id => {
      calls++; const r = id === a.id ? a : b
      return { data: r, items: saved(r) }
    }, () => true, tenant)
    const pair = report.question_comparisons[0]!
    assert.equal(calls, 2)
    assert.equal(pair.baseline.source_rank_observations.search.status, 'not_evaluated')
    assert.equal(pair.baseline.source_rank_observations.search.precision, undefined)
    assert.equal(pair.candidate.source_rank_observations.search.status, tenant === 7 ? 'evaluated' : 'not_evaluated')
    assert.equal(pair.candidate.source_rank_observations.search.precision, tenant === 7 ? .5 : undefined)
    assert.equal(pair.candidate.source_rank_observations.rerank.reciprocal_first_match, undefined)
  }
})

test('matching dataset and model pins do not attribute a metric change to the engine version', async () => {
  for (const candidateRecall of [.25, 1]) {
    const a = run('baseline', 1), b = run('candidate', 1)
    b.detail!.metric!.retrieval_metrics.recall = candidateRecall
    const report = await evaluationABReport(a, b, async id => {
      const retained = id === a.id ? a : b
      return { data: retained, items: items(retained) }
    }, () => true)
    assert.equal(report.metrics[0]?.delta, candidateRecall - .5)
    assert.deepEqual(report.comparability, {
      basis: 'configuration_and_retained_input_only',
      shared_index_statistics: 'NOT_RECORDED',
      retrieval_quality_attribution: 'NOT_VERIFIED',
      latency_attribution: 'NOT_VERIFIED',
    })
    assert.match(report.limitations.temporary_corpus, /historical/)
  }
})

test('A/B report refuses incomplete, unknown, duplicate, cross-run and missing provenance receipts', async () => {
  for (const damage of [
    (rows: EvaluationItem[]) => { rows.pop() },
    (rows: EvaluationItem[]) => { rows[1]!.state = 'unknown' },
    (rows: EvaluationItem[]) => { rows[1]!.index = -1 },
    (rows: EvaluationItem[]) => { rows[1]!.run_id = 'another-run' },
    (rows: EvaluationItem[]) => { rows[1]!.invocation_id = '' },
    (rows: EvaluationItem[]) => { rows[1]!.outcome = null },
    (rows: EvaluationItem[]) => { rows[1]!.latency_ms = -1 },
  ]) {
    const a = run('baseline', 1), b = run('candidate', 1)
    await assert.rejects(evaluationABReport(a, b, async () => {
      const rows = items(a); damage(rows)
      return { data: a, items: rows }
    }, () => true), /回执|不完整/)
  }
})

test('A/B report refuses changed snapshot, config and standard evidence', async () => {
  const a = run('baseline'), b = run('candidate')
  await assert.rejects(evaluationABReport(a, b, async (id, offset) => ({
    data: { ...(id === a.id ? a : b), revision: offset ? 5 : 4 },
    items: items(id === a.id ? a : b).slice(offset, offset + 20),
  }), () => true), /快照已变化/)
  await assert.rejects(evaluationABReport(a, b, async () => ({
    data: { ...a, config: { ...a.config, model_config_hash: 'rotated' } }, items: items(a).slice(0, 20),
  }), () => true), /配置或结果已变化/)
  await assert.rejects(evaluationABReport(a, b, async (id, offset) => {
    const r = id === a.id ? a : b, rows = items(r)
    if (id === b.id) rows[1]!.input = { question: 'different' }
    return { data: r, items: rows.slice(offset, offset + 20) }
  }, () => true), /标准问题或证据不一致/)
})

test('A/B report stops before the next page when authorization epoch changes', async () => {
  const a = run('baseline'), b = run('candidate')
  let current = true, calls = 0
  await assert.rejects(evaluationABReport(a, b, async () => {
    calls++; current = false
    return { data: a, items: items(a).slice(0, 20) }
  }, () => current), /导出已失效/)
  assert.equal(calls, 1)
})

test('A/B report rejects incomparable or historical unverified runs before reading any receipts', async () => {
  const a = run('baseline'), b = run('candidate')
  for (const mutate of [
    (r: EvaluationRun) => { r.id = a.id },
    (r: EvaluationRun) => { r.config.search_errors_required = undefined },
    (r: EvaluationRun) => { r.config.mode = 'rerank'; r.config.rerank_diagnostics_required = false },
    (r: EvaluationRun) => { r.config.dataset_id = 'other' },
  ]) {
    const damaged = structuredClone(b); mutate(damaged)
    let calls = 0
    await assert.rejects(evaluationABReport(a, damaged, async () => {
      calls++; return { data: a, items: [] }
    }, () => true), /配置可比/)
    assert.equal(calls, 0)
  }
})

test('A/B report compares standard evidence by value independent of object key order', async () => {
  const a = run('baseline', 1), b = run('candidate', 1)
  const report = await evaluationABReport(a, b, async id => {
    const r = id === a.id ? a : b, rows = items(r)
    if (id === b.id) rows[1]!.input = { evidence: '001 and 12.50%', question: 'spec 1' }
    return { data: r, items: rows }
  }, () => true)
  assert.equal(report.question_comparisons.length, 1)
})

test('A/B report handles the 300-question boundary without exceeding existing API offset limits', async () => {
  const a = run('baseline', 300), b = run('candidate', 300)
  let calls = 0, maxOffset = 0
  const report = await evaluationABReport(a, b, async (id, offset) => {
    calls++; maxOffset = Math.max(maxOffset, offset)
    const r = id === a.id ? a : b
    return { data: r, items: items(r).slice(offset, offset + 20) }
  }, () => true)
  assert.equal(calls, 32)
  assert.equal(maxOffset, 300)
  assert.equal(report.question_comparisons.length, 300)
})

test('A/B report requires a known engine revision and a retained snapshot revision', async () => {
  for (const engine of ['', 'unknown']) {
    const a = run('baseline', 1), b = run('candidate', 1)
    a.config.engine_revision = engine
    await assert.rejects(evaluationABReport(a, b, async () => ({ data: a, items: items(a) }), () => true), /无法导出/)
  }
  const a = run('baseline', 1), b = run('candidate', 1)
  await assert.rejects(evaluationABReport(a, b, async () => ({
    data: { ...a, revision: undefined }, items: items(a),
  }), () => true), /配置或结果已变化/)
})

test('A/B report bounds aggregate UTF-8 reads and stops rather than retaining oversized answers', async () => {
  const a = run('baseline', 1), b = run('candidate', 1)
  let calls = 0
  await assert.rejects(evaluationABReport(a, b, async () => {
    calls++
    const rows = items(a)
    rows[1]!.outcome = { answer: '规'.repeat(6 * 1024 * 1024) }
    return { data: a, items: rows }
  }, () => true), /16 MiB/)
  assert.equal(calls, 1)
})

test('A/B report refuses a different retained corpus input despite identical dataset configuration', async () => {
  const a = run('baseline', 1), b = run('candidate', 1)
  await assert.rejects(evaluationABReport(a, b, async id => {
    const r = id === a.id ? a : b, rows = items(r)
    rows[0]!.input = { corpus_sha256: (id === a.id ? 'a' : 'b').repeat(64) }
    return { data: r, items: rows }
  }, () => true), /语料输入不一致/)
})

test('A/B report refuses missing or malformed retained corpus input hashes without replay', async () => {
  for (const input of [{}, { corpus_sha256: 'unverified' }, { corpus_sha256: 1 }]) {
    const a = run('baseline', 1), b = run('candidate', 1)
    await assert.rejects(evaluationABReport(a, b, async id => {
      const r = id === a.id ? a : b, rows = items(r)
      rows[0]!.input = input
      return { data: r, items: rows }
    }, () => true), /缺少可验证的索引语料输入/)
  }
})
