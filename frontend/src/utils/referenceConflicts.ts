import type { KnowledgeReferenceLike } from './referenceSources'

type Evidence = { ref: KnowledgeReferenceLike; excerpt: string }

const quantity = /([+-]?\d+(?:\.\d+)?)\s*(%|元|天|个工作日|小时|分钟|个月|次|days?\b|hours?\b|minutes?\b|months?\b)/
const permission = /不支持|支持|不允许|允许|禁止|\b(?:not )?(?:allowed|permitted|supported|required)\b/

// Vary just one value at a time. For "returns allowed within 7 days", the
// duration key keeps "allowed" and the permission key keeps the 7-day scope.
function* claims(content: string) {
  const sentences = content.slice(0, 8192).split(/\n|(?<=[。！？])|(?<=[.!?])\s+/)
  if (content.length > 8192) sentences.pop() // never compare a clipped clause
  for (const sentence of sentences) {
    const excerpt = sentence.trim()
    if (!excerpt || excerpt.length > 200 || /[?？]$/.test(excerpt)) continue
    const text = excerpt.normalize('NFKC').toLowerCase().replace(/\s+/g, ' ').replace(/[。.！!]$/, '').trim()
    // Multiple numbers (dates, ranges, tiers) are ambiguous without more context.
    if ((text.match(/\d+(?:\.\d+)?/g)?.length ?? 0) > 1) continue
    for (const match of [quantity.exec(text), permission.exec(text)]) {
      if (!match) continue
      const before = text.slice(0, match.index).trim()
      const after = text.slice(match.index + match[0].length).trim()
      if (!/\p{L}/u.test(before + after)) continue
      if (match[1]) {
        const unit = match[2].replace(/s$/, '')
        yield { key: JSON.stringify([before, unit, after]), value: Number(match[1]), excerpt }
      } else {
        const verb = match[0].replace(/^禁止$/, '不允许')
        const key = JSON.stringify([before, verb.replace(/^(不|not )/, ''), after])
        yield { key, value: /^(不|not )/.test(verb), excerpt }
      }
    }
  }
}

// Keep at most two examples per claim. Until a conflict is found, distinct
// examples must share either the document or the value. A change in the
// other dimension then necessarily disagrees with at least one of the two.
export function findReferenceConflicts(refs: KnowledgeReferenceLike[]): [Evidence, Evidence][] {
  const conflicts: [Evidence, Evidence][] = []
  const examples = new Map<string, { evidence: Evidence; value: number | boolean }[]>()
  const shown = new Set<string>()
  for (const ref of refs.slice(0, 64)) {
    if (!ref?.knowledge_id || typeof ref.content !== 'string') continue
    if (ref.chunk_type === 'web_search' || ref.chunk_type === 'tool_result') continue
    for (const { key, value, excerpt } of claims(ref.content)) {
      if (shown.has(key)) continue
      const candidates = examples.get(key) ?? []
      const other = candidates.find(c => c.evidence.ref.knowledge_id !== ref.knowledge_id && c.value !== value)
      if (other) {
        conflicts.push([other.evidence, { ref, excerpt }])
        shown.add(key)
        if (conflicts.length === 3) return conflicts
      } else if (candidates.length < 2 &&
        !candidates.some(c => c.evidence.ref.knowledge_id === ref.knowledge_id && c.value === value)) {
        candidates.push({ evidence: { ref, excerpt }, value })
        examples.set(key, candidates)
      }
    }
  }
  return conflicts
}
