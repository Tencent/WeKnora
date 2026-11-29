// finalAnswer.ts
//
// Helpers for normalising LLM-emitted final answers before rendering.
//
// Background: the agent ends a turn by writing its answer as plain assistant
// text. Many models — especially smaller ones or those SFT'd on different
// conventions — wrap that answer inside <answer>…</answer>,
// <final_answer>…</final_answer>, or prefix it with "Final Answer:" /
// "最终答案：". When the agent loop accepts such a natural-stop response as the
// final answer, those wrappers leak into the rendered output. This module
// provides a single helper to strip them before the markdown renderer sees
// the text.
//
// The function is intentionally conservative: it only strips a wrapper when
// it covers the *entire* trimmed content. We don't want to corrupt user-
// authored markdown that happens to contain the word "Final Answer:" or an
// XML-style tag in the middle of a sentence.

const ANSWER_TAG_RE =
  /^\s*<(answer|final_answer|final-answer)\b[^>]*>([\s\S]*?)<\/\1>\s*$/i;

const FENCED_ANSWER_RE =
  /^\s*```(?:final_answer|answer)\s*\n?([\s\S]*?)\n?```\s*$/i;

const ANSWER_PREFIX_RE =
  /^\s*(?:final\s*answer|最终答案|答案|答)\s*[:：]\s*/i;

/**
 * Remove common "final answer" wrappers that some models wrap their
 * plain-text answer in. Returns the original string
 * (trimmed only when stripping happens) when no wrapper is detected.
 *
 * Recognised wrappers (must cover the entire trimmed content):
 *  - `<answer>…</answer>` / `<final_answer>…</final_answer>` (case-insensitive)
 *  - ```` ```final_answer\n…\n``` ```` fenced code block
 *  - Leading `Final Answer:` / `最终答案：` / `答：` prefix
 */
export function unwrapFinalAnswerWrappers(content: string): string {
  if (!content || typeof content !== 'string') {
    return content ?? '';
  }

  let result = content;
  let changed = false;

  // Strip outer XML-style answer tags. Loop in case the model nested them
  // (e.g. <final_answer><answer>…</answer></final_answer>), but cap iterations
  // to avoid pathological inputs.
  for (let i = 0; i < 3; i++) {
    const tagMatch = result.match(ANSWER_TAG_RE);
    if (!tagMatch) break;
    result = tagMatch[2];
    changed = true;
  }

  // Strip fenced "```final_answer" code block wrappers.
  const fencedMatch = result.match(FENCED_ANSWER_RE);
  if (fencedMatch) {
    result = fencedMatch[1];
    changed = true;
  }

  // Strip a leading "Final Answer:" / "最终答案：" prefix when it is the very
  // first non-whitespace token. Only applied once.
  const prefixMatch = result.match(ANSWER_PREFIX_RE);
  if (prefixMatch) {
    result = result.slice(prefixMatch[0].length);
    changed = true;
  }

  return changed ? result.trim() : result;
}

const THINK_BLOCK_RE = /<think\b[^>]*>[\s\S]*?<\/think>/gi;

/**
 * Normalise content for cross-event comparison. Strips <think>…</think>
 * blocks (which appear in raw thinking chunks but not in the final answer
 * event), strips final-answer wrappers, and collapses whitespace. Used to
 * detect when the natural-stop path emits the same content twice (once as
 * streaming thinking chunks and once as a final answer event).
 */
export function normaliseForComparison(content: string): string {
  if (!content || typeof content !== 'string') return '';
  const stripped = content.replace(THINK_BLOCK_RE, '');
  const unwrapped = unwrapFinalAnswerWrappers(stripped);
  return unwrapped.replace(/\s+/g, ' ').trim();
}

/**
 * Returns true when `thinking` and `answer` represent the same final answer
 * after normalisation. Whitespace and answer wrappers are already handled
 * above; differences in the remaining content must keep the thinking visible.
 */
export function thinkingEqualsAnswer(thinking: string, answer: string): boolean {
  const a = normaliseForComparison(thinking);
  const b = normaliseForComparison(answer);
  if (!a || !b) return false;
  return a === b;
}

/** A thinking-like timeline event: a streaming `thinking` event or a
 * `thinking` tool call. */
export type ThinkingLikeEvent = {
  type: string;
  event_id?: string;
  tool_call_id?: string;
  tool_name?: string;
  title?: string;
  content?: string;
  tool_data?: { thought?: string };
  output?: string;
};

/** The id under which a thinking-like event is hidden, if it has one. */
export function thinkingEventHideId(event: ThinkingLikeEvent): string | undefined {
  if (event.type === 'thinking') return event.event_id || undefined;
  if (event.type === 'tool_call' && event.tool_name === 'thinking') {
    return event.tool_call_id || undefined;
  }
  return undefined;
}

/** The reasoning text carried by a thinking-like event. */
export function thinkingEventContent(event: ThinkingLikeEvent): string {
  if (event.type === 'thinking') return event.content || '';
  if (event.type === 'tool_call' && event.tool_name === 'thinking') {
    return event.tool_data?.thought || event.output || '';
  }
  return '';
}

/**
 * Ids of thinking-like events whose content duplicates the final answer
 * (issue #670). Covers streaming `thinking` events and `thinking` tool
 * calls alike: a model that writes its conclusion into the thinking tool
 * and then repeats it as the answer must not show the same text twice.
 * Title-only cards (a relocated preamble) match on the title; cards that
 * still carry a distinct reasoning body stay visible.
 */
export function collectDuplicateThinkingIds(
  events: ThinkingLikeEvent[],
  answerContent: string,
  alreadyHidden: ReadonlySet<string> = new Set(),
): Set<string> {
  const hidden = new Set<string>();
  if (!answerContent || !answerContent.trim()) return hidden;
  for (const event of events) {
    const id = thinkingEventHideId(event);
    if (!id || alreadyHidden.has(id)) continue;
    const content = thinkingEventContent(event);
    const bodyMatches = Boolean(content) && thinkingEqualsAnswer(content, answerContent);
    const titleOnlyMatches = Boolean(event.title) && !(content && content.trim()) &&
      thinkingEqualsAnswer(event.title as string, answerContent);
    if (bodyMatches || titleOnlyMatches) hidden.add(id);
  }
  return hidden;
}
