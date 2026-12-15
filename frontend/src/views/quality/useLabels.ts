import { useI18n } from 'vue-i18n'

export type Tone = 'brand' | 'ok' | 'warn' | 'err' | 'info' | 'neutral'

type Pair = readonly [string, string]
type DictEntry = readonly [string, string, Tone?, string?, string?]

export function useLabels() {
  const { locale } = useI18n()
  return (cn: string, en: string) => locale.value.startsWith('zh') ? cn : en
}

export const reasons = {
  unanswered: ['没回答', 'No answer'],
  incorrect: ['事实错误', 'Incorrect facts'],
  outdated: ['信息过时', 'Outdated'],
  missing_condition: ['遗漏条件', 'Missing conditions'],
  unsupported_citation: ['引用不支持', 'Unsupported citation'],
  other: ['其他', 'Other'],
} as const

const PROFILES: Record<string, Pair> = {
  search_api: ['搜索 API', 'Search API'],
  quick: ['快捷问答', 'Quick QA'],
  agent_tool: ['Agent 检索工具', 'Agent knowledge tool'],
  mcp_tool: ['MCP 检索工具', 'MCP retrieval tool'],
}

const TOOL_MODES: Record<string, Pair> = {
  hybrid: ['混合检索', 'Hybrid'],
  semantic: ['语义检索', 'Semantic'],
  keyword: ['关键词检索', 'Keyword'],
}

const COVERAGE: Record<string, DictEntry> = {
  detail: ['完整追踪', 'Full trace', 'ok', '记录了各阶段的候选、分数与淘汰原因', 'Records per-stage candidates, scores, and drop reasons'],
  summary: ['仅阶段摘要', 'Summary only', 'warn', '仅记录各阶段计数与耗时，不含单条候选明细', 'Stage counts and timings only; no candidate-level detail'],
  none: ['无追踪', 'No trace', 'neutral'],
}

const STAGES: Record<string, Pair> = {
  embedding: ['查询向量化', 'Query embedding'],
  vector_search: ['向量召回', 'Vector search'],
  keyword_search: ['关键词召回', 'Keyword search'],
  hybrid_search: ['混合召回', 'Hybrid recall'],
  faq_search: ['FAQ 召回', 'FAQ search'],
  entity_search: ['实体图谱召回', 'Graph search'],
  fusion: ['多路融合', 'Result fusion'],
  hydrate: ['回表加载', 'Chunk hydration'],
  rerank: ['重排打分', 'Rerank scoring'],
  rerank_select: ['重排筛选', 'Rerank selection'],
  mmr: ['多样性去重 (MMR)', 'MMR selection'],
  merge: ['片段合并', 'Chunk merge'],
  wiki_boost: ['Wiki 加权', 'Wiki boost'],
  memory_affinity: ['偏好加权', 'Affinity boost'],
  filter_top_k: ['Top K 截断', 'Top-K filter'],
  tool_output: ['工具输出裁剪', 'Tool budget trim'],
  context_prepared: ['上下文组装', 'Context prepared'],
  final: ['最终入选', 'Final results'],
}

const STAGE_STATUS: Record<string, DictEntry> = {
  ok: ['正常', 'OK', 'ok'],
  completed: ['完成', 'Done', 'ok'],
  skipped: ['已跳过', 'Skipped', 'neutral'],
  degraded: ['已降级', 'Degraded', 'warn'],
  truncated: ['已截断', 'Truncated', 'warn'],
  failed: ['失败', 'Failed', 'err'],
  error: ['异常', 'Error', 'err'],
}

const DROP_REASONS: Record<string, DictEntry> = {
  below_threshold: ['低于阈值', 'Below threshold', 'warn', '候选得分未达到当前阶段的最低阈值', 'Score fell below the stage threshold'],
  rerank_rejected: ['重排淘汰', 'Rerank rejected', 'warn', '重排模型打分低于门槛或未进入前 K', 'Dropped by reranker threshold or top-K cutoff'],
  mmr_not_selected: ['MMR 去重淘汰', 'MMR not selected', 'warn', '因与已选片段高度相似，在多样性筛选时被淘汰', 'Skipped during MMR diversity selection'],
  not_scored: ['未参与重排', 'Not scored', 'neutral', '该候选未送入重排模型打分', 'Candidate was not scored by the reranker'],
  stale_revision: ['版本陈旧', 'Stale revision', 'warn', '索引中的片段版本落后于当前文档版本', 'Indexed chunk revision is older than current source'],
  merged_into: ['已合并入父块', 'Merged into parent', 'info', '该片段内容已被合并进更长的父片段，并非丢失', 'Merged into a parent passage rather than dropped'],
  omitted_for_budget: ['超出字数预算', 'Omitted for budget', 'warn', '超出 Agent 工具或上下文输出长度限制被裁剪', 'Trimmed due to tool or context character budget'],
  top_k_cutoff: ['超出 Top K', 'Top-K cutoff', 'warn', '排名超出该阶段保留条数上限', 'Ranked beyond the stage K limit'],
  duplicate: ['内容去重', 'Duplicate', 'neutral', '与更高排名候选内容重复', 'Deduplicated against a higher-ranked hit'],
  filtered: ['范围过滤', 'Filtered out', 'neutral', '不符合文档或标签范围限制', 'Excluded by scope or tag filter'],
  permission_denied: ['无权限', 'No access', 'err', '当前身份无权访问该来源', 'Caller lacks permission for this source'],
  unknown: ['原因未知', 'Unknown', 'neutral'],
}

const DIAG_STATUS: Record<string, DictEntry> = {
  retained: ['已入选最终结果', 'Retained in final results', 'ok'],
  hit: ['已命中目标证据', 'Target evidence hit', 'ok'],
  dropped: ['在检索过程中被淘汰', 'Dropped during retrieval', 'err'],
  not_recalled: ['未在召回阶段命中', 'Not recalled', 'err'],
  missing: ['未在召回结果中出现', 'Missing from recall', 'err'],
  unobservable: ['轨迹不完整，无法判定', 'Incomplete trace', 'warn'],
  unknown: ['无法定位去向', 'Unable to determine', 'warn'],
}

const CASE_STATUS: Record<string, DictEntry> = {
  open: ['待处理', 'Open', 'warn'],
  triaged: ['已分诊', 'Triaged', 'info'],
  fixing: ['修复中', 'Fixing', 'info'],
  verifying: ['待验证', 'Verifying', 'brand'],
  resolved: ['已解决', 'Resolved', 'ok'],
  dismissed: ['已忽略', 'Dismissed', 'neutral'],
  revoked: ['已撤回', 'Revoked', 'neutral'],
}

const CASE_DIAGNOSIS: Record<string, Pair> = {
  scope: ['检索范围不当', 'Scope mismatch'],
  chunk: ['文档切分问题', 'Chunking issue'],
  recall: ['召回遗漏', 'Recall miss'],
  fusion: ['多路融合偏差', 'Fusion issue'],
  rerank: ['重排排序偏差', 'Rerank issue'],
  budget: ['上下文预算裁剪', 'Budget truncation'],
  citation: ['引用不准确', 'Citation issue'],
  answer: ['模型生成问题', 'Answer generation'],
  content: ['知识内容缺失/过时', 'Content gap'],
  service: ['外部服务异常', 'Service error'],
  permission: ['权限限制', 'Permission'],
  insufficient: ['证据不足', 'Insufficient evidence'],
  unknown: ['原因待确认', 'Unknown'],
}

const SEVERITY: Record<string, DictEntry> = {
  low: ['低', 'Low', 'neutral'],
  normal: ['普通', 'Normal', 'info'],
  high: ['高', 'High', 'warn'],
  critical: ['严重', 'Critical', 'err'],
}

const COHORT: Record<string, DictEntry> = {
  incident: ['线上错题', 'Incident', 'warn'],
  control: ['正常对照', 'Control', 'ok'],
  tuning: ['调参集', 'Tuning', 'info'],
  holdout: ['验收保留集', 'Holdout', 'brand'],
}

const BEHAVIOR: Record<string, Pair> = {
  answer: ['正常作答', 'Answer'],
  clarify: ['反问澄清', 'Clarify'],
  abstain: ['拒绝作答', 'Abstain'],
}

const ASSERT_STAGE: Record<string, Pair> = {
  final: ['最终结果', 'Final results'],
  rerank_select: ['重排筛选后', 'After rerank'],
  tool_output: ['工具输出', 'Tool output'],
  context_prepared: ['送入模型上下文', 'Model context'],
}

const MATCH_MODE: Record<string, Pair> = {
  all_groups: ['全部证据组均命中', 'All groups matched'],
  any_group: ['任一证据组命中', 'Any group matched'],
  none: ['无证据要求', 'No evidence required'],
  exclude: ['禁止命中指定证据', 'Exclude specified'],
  empty: ['检索结果须为空', 'Must be empty'],
}

const RUN_STATUS: Record<string, DictEntry> = {
  queued: ['排队中', 'Queued', 'info'],
  running: ['运行中', 'Running', 'brand'],
  cancelling: ['正在停止', 'Cancelling', 'warn'],
  succeeded: ['已完成', 'Succeeded', 'ok'],
  partial: ['部分完成', 'Partial', 'warn'],
  cancelled: ['已停止', 'Cancelled', 'neutral'],
  failed: ['运行失败', 'Failed', 'err'],
  revoked: ['已撤回', 'Revoked', 'neutral'],
  pending: ['待执行', 'Pending', 'neutral'],
  skipped: ['已跳过', 'Skipped', 'neutral'],
}

const VERDICT: Record<string, DictEntry> = {
  passed: ['通过', 'Passed', 'ok'],
  pass: ['通过', 'Pass', 'ok'],
  failed: ['未通过', 'Failed', 'err'],
  fail: ['未通过', 'Fail', 'err'],
  regressed: ['存在退化', 'Regressed', 'err'],
  inconclusive: ['待定', 'Inconclusive', 'warn'],
  no_effect: ['配置无差异', 'No effect', 'neutral'],
  revoked: ['已失效', 'Revoked', 'neutral'],
  pending: ['进行中', 'Pending', 'info'],
  skipped: ['已跳过', 'Skipped', 'neutral'],
}

const RUN_MODE: Record<string, Pair> = {
  retrieval: ['仅检索评测', 'Retrieval only'],
  quick_answer: ['快问回答 + 人工评审', 'Quick answer + review'],
  index: ['隔离索引实验', 'Isolated index'],
}

const RUN_PURPOSE: Record<string, Pair> = {
  compare: ['双方案对照', 'Comparison'],
  verify: ['修复复测', 'Verification'],
}

const ARM: Record<string, Pair> = {
  baseline: ['基线方案', 'Baseline'],
  candidate: ['候选方案', 'Candidate'],
}

const REPAIR_KIND: Record<string, Pair> = {
  chunk: ['文本分块', 'Text chunk'],
  faq: ['FAQ 条目', 'FAQ entry'],
  wiki: ['Wiki 页面', 'Wiki page'],
  document: ['整篇文档', 'Document'],
  policy: ['检索策略', 'Retrieval policy'],
}

const REPAIR_STATE: Record<string, DictEntry> = {
  draft: ['待审批', 'Draft', 'warn'],
  reviewed: ['已审批', 'Approved', 'info'],
  applying: ['写入中', 'Applying', 'brand'],
  applied: ['已应用', 'Applied', 'info'],
  verified: ['已验证', 'Verified', 'ok'],
  rejected: ['已驳回', 'Rejected', 'neutral'],
  failed: ['写入失败', 'Failed', 'err'],
  reverted: ['已回滚', 'Reverted', 'warn'],
  stale: ['已过期', 'Stale', 'neutral'],
  revoked: ['已撤回', 'Revoked', 'neutral'],
}

const PROJECTION_STATE: Record<string, DictEntry> = {
  detail: ['完整诊断轨迹', 'Full diagnostics', 'ok'],
  summary: ['阶段摘要轨迹', 'Summary diagnostics', 'info'],
  manual_no_trace: ['仅文本（无诊断）', 'Text only (no trace)', 'neutral'],
  redacted: ['诊断已隐藏', 'Diagnostics redacted', 'warn'],
  revoked: ['已撤回', 'Revoked', 'neutral'],
}

const TEST_STATE: Record<string, DictEntry> = {
  approved: ['生效中', 'Active', 'ok'],
  revoked: ['已撤回', 'Revoked', 'neutral'],
}

const TIMELINE_ACTION: Record<string, Pair> = {
  created: ['创建案例', 'Created'],
  source_added: ['关联用户分享', 'Submission linked'],
  triaged: ['更新分诊', 'Triaged'],
  transition: ['状态流转', 'Status changed'],
  repair_created: ['提交修复建议', 'Repair proposed'],
  repair_transition: ['更新修复状态', 'Repair updated'],
  repair_applied: ['写入已审批修改', 'Repair applied'],
  verification_bound: ['关联验证报告', 'Verification bound'],
  revoked: ['分享已撤回', 'Submission revoked'],
  reopened: ['重新打开', 'Reopened'],
}

const CASE_TRANSITION_LABEL: Record<string, Pair> = {
  triaged: ['标记已分诊', 'Mark triaged'],
  fixing: ['开始修复', 'Start fixing'],
  verifying: ['进入验证', 'Begin verification'],
  resolved: ['确认解决', 'Resolve case'],
  dismissed: ['忽略案例', 'Dismiss case'],
  open: ['重新打开', 'Reopen case'],
}

const REPAIR_ACTION_LABEL: Record<string, Pair> = {
  reviewed: ['审批通过', 'Approve'],
  applied: ['标记已应用', 'Mark applied'],
  verified: ['标记已验证', 'Mark verified'],
  rejected: ['驳回建议', 'Reject'],
  failed: ['标记失败', 'Mark failed'],
  reverted: ['标记已回滚', 'Mark reverted'],
  stale: ['标记过期', 'Mark stale'],
}

export function useQualityDict() {
  const l = useLabels()
  const pick = (map: Record<string, Pair | DictEntry>, key?: string): string => {
    if (!key) return '—'
    const entry = map[key]
    return entry ? l(entry[0], entry[1]) : key
  }
  const toneOf = (map: Record<string, DictEntry>, key?: string): Tone => {
    if (!key) return 'neutral'
    return map[key]?.[2] ?? 'neutral'
  }
  const tipOf = (map: Record<string, DictEntry>, key?: string): string => {
    if (!key) return ''
    const entry = map[key]
    return entry?.[3] ? l(entry[3], entry[4] || entry[3]) : ''
  }
  return {
    l,
    profile: (k?: string) => pick(PROFILES, k),
    toolMode: (k?: string) => pick(TOOL_MODES, k),
    coverage: (k?: string) => pick(COVERAGE, k),
    coverageTone: (k?: string) => toneOf(COVERAGE, k),
    coverageTip: (k?: string) => tipOf(COVERAGE, k),
    stage: (k?: string) => pick(STAGES, k),
    stageStatus: (k?: string) => pick(STAGE_STATUS, k),
    stageStatusTone: (k?: string) => toneOf(STAGE_STATUS, k),
    dropReason: (k?: string) => pick(DROP_REASONS, k),
    dropReasonTone: (k?: string) => toneOf(DROP_REASONS, k),
    dropReasonTip: (k?: string) => tipOf(DROP_REASONS, k),
    diagStatus: (k?: string) => pick(DIAG_STATUS, k),
    diagStatusTone: (k?: string) => toneOf(DIAG_STATUS, k),
    caseStatus: (k?: string) => pick(CASE_STATUS, k),
    caseStatusTone: (k?: string) => toneOf(CASE_STATUS, k),
    caseTransition: (k?: string) => pick(CASE_TRANSITION_LABEL, k),
    diagnosis: (k?: string) => pick(CASE_DIAGNOSIS, k),
    severity: (k?: string) => pick(SEVERITY, k),
    severityTone: (k?: string) => toneOf(SEVERITY, k),
    cohort: (k?: string) => pick(COHORT, k),
    cohortTone: (k?: string) => toneOf(COHORT, k),
    behavior: (k?: string) => pick(BEHAVIOR, k),
    assertStage: (k?: string) => pick(ASSERT_STAGE, k),
    matchMode: (k?: string) => pick(MATCH_MODE, k),
    runStatus: (k?: string) => pick(RUN_STATUS, k),
    runStatusTone: (k?: string) => toneOf(RUN_STATUS, k),
    verdict: (k?: string) => pick(VERDICT, k),
    verdictTone: (k?: string) => toneOf(VERDICT, k),
    runMode: (k?: string) => pick(RUN_MODE, k),
    runPurpose: (k?: string) => pick(RUN_PURPOSE, k),
    arm: (k?: string) => pick(ARM, k),
    armAtK: (raw: string) => {
      const [armName, k] = raw.split('@')
      const base = pick(ARM, armName)
      return k ? `${base} @${k}` : base
    },
    repairKind: (k?: string) => pick(REPAIR_KIND, k),
    repairState: (k?: string) => pick(REPAIR_STATE, k),
    repairStateTone: (k?: string) => toneOf(REPAIR_STATE, k),
    repairAction: (k?: string) => pick(REPAIR_ACTION_LABEL, k),
    projectionState: (k?: string) => pick(PROJECTION_STATE, k),
    projectionStateTone: (k?: string) => toneOf(PROJECTION_STATE, k),
    testState: (k?: string) => pick(TEST_STATE, k),
    testStateTone: (k?: string) => toneOf(TEST_STATE, k),
    timelineAction: (k?: string) => pick(TIMELINE_ACTION, k),
    symptom: (k?: string) => {
      if (!k) return '—'
      const pair = reasons[k as keyof typeof reasons]
      return pair ? l(pair[0], pair[1]) : k
    },
  }
}
