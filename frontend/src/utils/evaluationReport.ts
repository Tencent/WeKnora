import type { EvaluationRun, EvaluationItem } from '../api/evaluation'
import { comparisonRows } from './evaluationComparison'
import { passageIdentityObservation } from './evaluationOrigins'

type Page = { data: EvaluationRun; items: EvaluationItem[] }
type ReadPage = (id: string, offset: number) => Promise<Page>
type Snapshot = { run: EvaluationRun; items: EvaluationItem[]; corpus_input_sha256: string }
type ReadBudget = { bytes: number }
const maxReadBytes = 16 * 1024 * 1024

// Compare JSON values independently of transport object key order. Array order
// is significant, including ranking, evidence and ordered question input.
function canonical(value: unknown): string {
  if (Array.isArray(value)) return '[' + value.map(canonical).join(',') + ']'
  if (value !== null && typeof value === 'object') {
    const obj = value as Record<string, unknown>
    return '{' + Object.keys(obj).filter(k => obj[k] !== undefined).sort()
      .map(k => JSON.stringify(k) + ':' + canonical(obj[k])).join(',') + '}'
  }
  return JSON.stringify(value) ?? 'null'
}

function assertCurrent(current: () => boolean) {
  if (!current()) throw new Error('评测报告导出已失效，请在当前空间重新选择任务。')
}

async function snapshot(
  expected: EvaluationRun, read: ReadPage, current: () => boolean, budget: ReadBudget,
): Promise<Snapshot> {
  if (!Number.isInteger(expected.total) || expected.total < 1 || expected.total > 300 ||
      expected.finished !== expected.total || expected.state !== 'succeeded' ||
      !expected.config.engine_revision || expected.config.engine_revision === 'unknown') {
    throw new Error('评测任务尚未完整完成，无法导出 A/B 报告。')
  }
  const items: EvaluationItem[] = []
  let run: EvaluationRun | undefined
  const seen = new Set<number>()
  // Existing API: at most 20 rows/page, including the index -1 corpus receipt.
  // Serial reads bound load and permit permission/scope invalidation per page.
  for (let offset = 0; offset <= 300; offset += 20) {
    assertCurrent(current)
    const page = await read(expected.id, offset)
    assertCurrent(current)
    budget.bytes += new TextEncoder().encode(JSON.stringify(page)).byteLength
    if (budget.bytes > maxReadBytes) {
      throw new Error('报告已超过 16 MiB 读取预算，请使用较小的数据集。')
    }
    if (!page.data || page.data.id !== expected.id || page.data.state !== 'succeeded' ||
        page.data.total !== expected.total || page.data.finished !== expected.total ||
        canonical(page.data.config) !== canonical(expected.config) ||
        !Number.isSafeInteger(page.data.revision) || (page.data.revision ?? -1) < 0 ||
        !Array.isArray(page.items) || page.items.length > 20) {
      throw new Error('评测任务配置或结果已变化，请刷新后重试导出。')
    }
    if (run && canonical(run) !== canonical(page.data)) {
      throw new Error('分页读取期间评测快照已变化，报告未导出。')
    }
    run ??= page.data
    for (const item of page.items) {
      if (!Number.isInteger(item.index) || item.index < -1 || item.index >= expected.total ||
          seen.has(item.index) || item.run_id !== expected.id || item.state !== 'completed' ||
          !item.invocation_id || item.input == null || item.outcome == null ||
          !Number.isFinite(item.latency_ms) || item.latency_ms < 0 || item.error_code) {
        throw new Error('评测逐题回执缺失、重复或未确认，报告未导出。')
      }
      seen.add(item.index)
      items.push(item)
    }
    if (page.items.length < 20) break
  }
  if (!run || seen.size !== expected.total + 1 || !seen.has(-1)) {
    throw new Error('评测逐题结果不完整，报告未导出。')
  }
  items.sort((a, b) => a.index - b.index)
  // The actual backend records this immutable input on the index -1 invocation.
  // Its generated knowledge ID is an outcome and legitimately differs per run.
  const corpus = items[0]?.input as { corpus_sha256?: unknown } | null
  if (typeof corpus?.corpus_sha256 !== 'string' || !/^[a-f0-9]{64}$/.test(corpus.corpus_sha256)) {
    throw new Error('已保存回执缺少可验证的索引语料输入，报告未导出。')
  }
  return { run, items, corpus_input_sha256: corpus.corpus_sha256 }
}

// This report contains actual retained observations. It neither invokes models
// nor turns fixture/source-derived data into claimed business acceptance.
export async function evaluationABReport(
  baseline: EvaluationRun, candidate: EvaluationRun, read: ReadPage, current: () => boolean,
  tenantId?: number | string,
) {
  assertCurrent(current)
  if (baseline.id === candidate.id || !comparisonRows(baseline, candidate)?.length) {
    throw new Error('请选择配置可比且已完成的两个不同任务。')
  }
  const budget = { bytes: 0 }
  const left = await snapshot(baseline, read, current, budget)
  const right = await snapshot(candidate, read, current, budget)
  assertCurrent(current)
  if (left.corpus_input_sha256 !== right.corpus_input_sha256) {
    throw new Error('两个任务已保存的索引语料输入不一致，报告未导出。')
  }
  const metrics = comparisonRows(left.run, right.run)
  if (!metrics?.length) throw new Error('已保存的任务缺少可比较检索指标。')
  for (let index = 1; index < left.items.length; index++) {
    if (canonical(left.items[index]!.input) !== canonical(right.items[index]!.input)) {
      throw new Error('两个任务的逐题标准问题或证据不一致，报告未导出。')
    }
  }
  const sourceRanks = (snapshot: Snapshot, item: EvaluationItem) => {
    const indexOutcome = snapshot.items[0]?.outcome
    const manifest = indexOutcome !== null && typeof indexOutcome === 'object' && !Array.isArray(indexOutcome)
      ? (indexOutcome as Record<string, unknown>).origin_manifest : undefined
    const scope = { runId: snapshot.run.id, tenantId, datasetId: snapshot.run.config.dataset_id }
    return {
      search: passageIdentityObservation(item, manifest, scope, 'search'),
      rerank: passageIdentityObservation(item, manifest, scope, 'rerank'),
    }
  }
  return {
    schema: 'knowhub.evaluation-ab-report.v1', exported_at: new Date().toISOString(),
    basis: 'retained_evaluation_receipts', corpus_input_sha256: left.corpus_input_sha256, metrics,
    // Matching inputs and model pins do not freeze shared BM25 corpus statistics
    // or control sequential-run timing. Preserve the observations without
    // presenting their difference as an effect of the algorithm revision.
    comparability: {
      basis: 'configuration_and_retained_input_only',
      shared_index_statistics: 'NOT_RECORDED',
      retrieval_quality_attribution: 'NOT_VERIFIED',
      latency_attribution: 'NOT_VERIFIED',
    },
    baseline: left, candidate: right,
    question_comparisons: left.items.filter(item => item.index >= 0).map(item => ({
      index: item.index, standard: item.input,
      baseline: { latency_ms: item.latency_ms, outcome: item.outcome, source_rank_observations: sourceRanks(left, item) },
      candidate: {
        latency_ms: right.items[item.index + 1]!.latency_ms,
        outcome: right.items[item.index + 1]!.outcome,
        source_rank_observations: sourceRanks(right, right.items[item.index + 1]!),
      },
    })),
    limitations: {
      business_acceptance: 'NOT_VERIFIED_BY_EXPORT',
      answer_and_citation_accuracy: 'REQUIRES_SEPARATE_VALIDATION',
      financial_cost: 'NOT_CALCULATED; reported usage is not a complete billing ledger',
      temporary_corpus: 'Successful tasks attempt to clean up temporary indexed resources; retained results are historical observations, not a fresh query of a live corpus',
      privacy: 'Contains private evaluation questions and observations; retain within authorized scope',
    },
  }
}
