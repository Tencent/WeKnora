import type { EvaluationItem } from '../api/evaluation'

export interface EvaluationOriginScope {
  runId?: string; itemRunId?: string; tenantId?: number | string; datasetId?: string
}
function record(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : undefined
}
const text = (value: unknown) => typeof value === 'string' ? value : ''
const contract = 'evaluation-passage-origin-v1'

function scopedManifest(value: unknown, scope: EvaluationOriginScope) {
  const manifest = record(value)
  if (manifest?.contract !== contract || !scope.runId || manifest.run_id !== scope.runId
      || scope.itemRunId !== scope.runId || typeof manifest.tenant_id !== 'number'
      || !Number.isSafeInteger(manifest.tenant_id) || String(manifest.tenant_id) !== String(scope.tenantId)
      || manifest.dataset_reference !== scope.datasetId || !Array.isArray(manifest.entries)) return undefined
  return manifest
}

// The existing UI binding contract. Declared provenance is not source access
// authorization and does not grade answer/citation correctness.
export function boundEvaluationOrigin(value: unknown, row: unknown, rawManifest: unknown, scope: EvaluationOriginScope) {
  const resolution = record(value), manifest = scopedManifest(rawManifest, scope)
  const index = resolution?.manifest_entry
  if (!manifest || resolution?.status !== 'verified_stored_chunk' || typeof index !== 'number'
      || !Number.isSafeInteger(index) || index < 0
      || manifest.knowledge_base_id !== text(record(row)?.knowledge_base_id)
      || manifest.knowledge_id !== text(record(row)?.knowledge_id)) return undefined
  const entry = record((manifest.entries as unknown[])[index]), origin = record(entry?.origin)
  if (entry?.chunk_id !== resolution.chunk_id || resolution.chunk_id !== text(record(row)?.id)
      || !origin || origin.contract !== manifest.contract || origin.dataset_reference !== manifest.dataset_reference) return undefined
  return origin
}

export interface PassageIdentityObservation {
  contract_version: 'declared-passage-id-relevance-v1'
  status: 'evaluated' | 'not_evaluated' | 'not_applicable'
  reason?: string
  returned_slots?: number
  unverified_slots?: number
  relevant_passage_count?: number
  unique_relevant_hits?: number
  precision?: number
  recall?: number
  reciprocal_first_match?: number
}

// Score the declared Passage IDs of an actual saved list, never text overlap.
// Unknown slots make the list unverifiable rather than becoming false negatives.
// Repeated hits consume slots but cannot earn repeated relevance credit.
export function passageIdentityObservation(
  item: EvaluationItem, rawManifest: unknown, scope: EvaluationOriginScope, group: 'search' | 'rerank',
): PassageIdentityObservation {
  const unavailable = (reason: string, extra = {}): PassageIdentityObservation => ({ contract_version: 'declared-passage-id-relevance-v1', status: 'not_evaluated', reason, ...extra })
  if (item.state !== 'completed' || item.error_code || !Number.isSafeInteger(item.index) || item.index < 0) return unavailable('unconfirmed_question')
  const input = record(item.input), standard = record(input?.standard_evidence), observed = record(item.outcome)
  if (!standard) return unavailable('standard_evidence_not_recorded')
  if (standard.kind !== 'answerable') return { contract_version: 'declared-passage-id-relevance-v1', status: 'not_applicable', reason: 'not_an_answerable_question' }
  if (standard.expected_access !== 'allow') return unavailable('access_expectation_not_recorded')
  if (!observed || observed.failure_reason || observed.search_errors_required !== true) return unavailable('retrieval_execution_unverified')
  const manifest = scopedManifest(rawManifest, { ...scope, itemRunId: item.run_id })
  if (!manifest || observed.origin_contract !== contract) return unavailable('source_manifest_missing_or_out_of_scope')
  const reference = text(scope.datasetId).split(':')
  const entries = manifest.entries as unknown[]
  if (reference.length !== 3 || reference[0] !== 'jsonl' || reference[1] === 'default'
      || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(reference[1]!) || !/^[a-f0-9]{64}$/.test(reference[2]!)
      || (manifest.tenant_id as number) <= 0
      || entries.length < 1 || entries.length > 1000) return unavailable('invalid_source_manifest')
  const passageIDs = new Set<string>(), chunkIDs = new Set<string>()
  for (const [index, value] of entries.entries()) {
    const entry = record(value), origin = record(entry?.origin), passage = text(origin?.passage_id), chunk = text(entry?.chunk_id)
    if (!passage || !chunk || passageIDs.has(passage) || chunkIDs.has(chunk)
        || origin?.ordinal !== index || origin.contract !== contract
        || origin.dataset_reference !== scope.datasetId || origin.dataset_version !== reference[2]
        || !/^[a-f0-9]{64}$/.test(text(origin.original_sha256)) || !/^[a-f0-9]{64}$/.test(text(origin.stored_sha256))) return unavailable('invalid_source_manifest')
    passageIDs.add(passage); chunkIDs.add(chunk)
  }
  const gold = standard.relevant_passage_ids
  if (!Array.isArray(gold) || !gold.length || gold.length > 1000 || gold.some(id => typeof id !== 'string' || !id)) return unavailable('standard_passage_ids_not_recorded')
  const expected = new Set(gold as string[])
  if ([...expected].some(id => !passageIDs.has(id))) return unavailable('standard_passage_missing_from_corpus')
  const rows = observed[group], origins = observed[group + '_origins']
  if (!Array.isArray(rows) || !Array.isArray(origins)) return unavailable('ranking_not_recorded')
  if (rows.length > 1000 || rows.length !== origins.length) return unavailable('rank_binding_count_mismatch')
  const resolved = rows.map((row, index) => boundEvaluationOrigin(origins[index], row, manifest, { ...scope, itemRunId: item.run_id }))
  const unverified = resolved.filter(origin => !origin).length
  if (unverified) return unavailable('unverified_rank_bindings', { returned_slots: rows.length, unverified_slots: unverified })
  const hit = new Set<string>()
  let first = 0
  for (const [index, origin] of resolved.entries()) {
    const id = text(origin?.passage_id)
    if (expected.has(id)) { hit.add(id); first ||= index + 1 }
  }
  return { contract_version: 'declared-passage-id-relevance-v1', status: 'evaluated', returned_slots: rows.length, relevant_passage_count: expected.size,
    unique_relevant_hits: hit.size, precision: rows.length ? hit.size / rows.length : 0,
    recall: hit.size / expected.size, reciprocal_first_match: first ? 1 / first : 0 }
}
