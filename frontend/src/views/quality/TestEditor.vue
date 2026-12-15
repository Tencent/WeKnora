<script setup lang="ts">
import { computed, ref } from 'vue'
import { statusOf, type Anchor, type RecordID, type Spec, type TestDetail } from '@/api/quality'
import EvidencePicker from './EvidencePicker.vue'
import { levels, lines, pathID, useWorkspace } from './workspace'

const props = defineProps<{ detail?: TestDetail; fresh?: boolean }>()
const emit = defineEmits<{ saved: [record: RecordID] }>()
const { kb, seed: context, busy, label: l, run, send, error } = useWorkspace()
const seed = props.fresh || props.detail || !context.question ? {} : context
const origin = props.detail ?? seed.derived
const previous = origin?.snapshot
const input = previous?.spec
const caseID = origin ? origin.test.case_id : seed.incident?.id
const source = origin ? previous?.source_id : seed.source
const question = ref(seed.question ?? input?.question ?? '')
const independent = ref(false)
const severity = ref(input?.severity || seed.incident?.severity || 'normal')
const cohort = ref(input?.cohort || (caseID ? 'incident' : 'control'))
const group = ref(input?.group || '')
const query = ref(input?.query_input || 'original')
const behavior = ref(input?.expect.behavior || 'answer')
const stage = ref(input?.retrieval_assertion.stage || 'final')
const match = ref(input?.retrieval_assertion.match || 'all_groups')
const k = ref(input?.retrieval_assertion.k ?? 5)
const facts = ref((input?.expect.required_facts || []).join('\n'))
const forbidden = ref((input?.expect.forbidden_claims || []).join('\n'))
const scope = seed.scope || input?.scope
const documents = ref((scope?.knowledge_ids || []).join('\n'))
const tags = ref((scope?.tag_scopes?.[0]?.tag_ids || []).join('\n'))
const blank = (): Anchor => ({ knowledge_id: '', chunk_id: '' })
const initial = input?.expect.evidence.all_of ?? (seed.incident?.expected?.length
  ? seed.incident.expected.map(a => ({ any_of: [a] })) : [{ any_of: [seed.anchor || blank()] }])
function pin(a: Anchor): Anchor {
  return { knowledge_id: a.knowledge_id, chunk_id: a.chunk_id || '', revision: a.revision, quote_hash: a.quote_hash }
}
function unpin(a: Anchor) {
  delete a.revision
  delete a.quote_hash
}
const groups = ref<Anchor[][]>(initial.map(g => g.any_of.map(pin)))
if (seed.anchor) {
  // Replace only the active primary evidence, preserving all alternatives.
  if (groups.value[0]) groups.value[0][0] = pin(seed.anchor)
  else groups.value.push([pin(seed.anchor)])
}
function insert(group: Anchor[], a: Anchor) {
  const index = group.findIndex(v => (!v.knowledge_id && !v.chunk_id) ||
    (v.knowledge_id === a.knowledge_id && v.chunk_id === (a.chunk_id || '')))
  if (index >= 0) group[index] = pin(a)
  else group.push(pin(a))
}
function rewrite() {
  if (!window.confirm(l('清空原题及全部标注，另写一条独立题？请不要复制分享内容。', 'Clear the question and annotations to write an independent test? Do not copy the submission.'))) return
  independent.value = true
  question.value = group.value = facts.value = forbidden.value = documents.value = tags.value = ''
  severity.value = 'normal'
  cohort.value = 'control'
  groups.value = [[{ knowledge_id: '', chunk_id: '' }]]
}
const evidence = computed(() => groups.value.map(g => ({ any_of: g.filter(a => a.knowledge_id) })).filter(g => g.any_of.length))
const valid = computed(() => question.value.trim() && !(caseID && !source) &&
  (evidence.value.length ? match.value !== 'empty' : behavior.value !== 'answer' && ['empty', 'none'].includes(match.value)))

function save() {
  if (!valid.value) return
  const spec: Spec = {
    question: question.value, severity: severity.value, cohort: cohort.value, group: group.value, query_input: query.value,
    scope: { knowledge_base_ids: [kb.id], knowledge_ids: lines(documents.value),
      tag_scopes: lines(tags.value).length ? [{ knowledge_base_id: kb.id, tag_ids: lines(tags.value) }] : [] },
    retrieval_assertion: { match: match.value, stage: stage.value, k: k.value },
    expect: { behavior: behavior.value, required_facts: lines(facts.value), forbidden_claims: lines(forbidden.value),
      evidence: { all_of: evidence.value } },
  }
  const test = props.detail?.test
  void run(async () => {
    try {
      const saved = await send(test ? '/tests/' + pathID(test.id) + '/versions' : '/tests',
      { ...spec, case_id: caseID, source_id: source,
        derived_from: seed.derived ? { test_id: seed.derived.test.id, rev: seed.derived.snapshot.rev } : undefined,
        independently_rewritten: independent.value || undefined }, test?.version)
      emit('saved', saved)
    } catch (e) {
      if (statusOf(e) !== 412 || test) throw e
      error.value = l('证据版本已经变化，请查看最新原文并重新选择。', 'Evidence changed. Check the current passage and select it again.')
    }
  })
}
</script>
<template>
  <form class="qs-card qs-stack" @submit.prevent="save">
    <div class="qs-title">
      <h2>{{ detail ? l('新增题目版本', 'New revision') : l('新建回归题', 'New regression test') }}</h2>
      <code v-if="detail">{{ detail.test.id }} · v{{ detail.test.current_rev }}</code>
    </div>
    <p v-if="independent" class="qs-note warn">{{ l('独立改写的题目将不再随分享撤回，请确认所有内容均由你独立编写。', 'This test survives withdrawal. Only use independently authored content.') }}</p>
    <button v-else-if="source && !origin" type="button" @click="rewrite">{{ l('清空内容并独立改写', 'Clear and rewrite independently') }}</button>
    <p v-if="caseID && !independent" class="qs-note">{{ l('题目保留与原分享的关联。撤回分享后将停止使用关联内容。请先清除个人信息。', 'Linked to a submission. Withdrawal retires derived content. Remove personal information first.') }}</p>
    <label>{{ l('问题', 'Question') }}<textarea v-model="question" rows="3" required maxlength="2048" /></label>
    <div class="qs-grid">
      <label>{{ l('查询来源', 'Query input') }}
        <select v-model="query"><option value="original">{{ l('原问题', 'Original') }}</option><option value="effective">{{ l('已改写的检索词', 'Effective query') }}</option></select>
      </label>
      <label>{{ l('严重程度', 'Severity') }}<select v-model="severity"><option v-for="v in levels" :key="v">{{ v }}</option></select></label>
      <label>{{ l('样本集', 'Cohort') }}<select v-model="cohort"><option v-for="v in ['incident','control','tuning','holdout']" :key="v">{{ v }}</option></select></label>
      <label>{{ l('同一事实分组', 'Fact group') }}<input v-model.trim="group" maxlength="96" /></label>
    </div>
    <details :open="Boolean(documents || tags)">
      <summary>{{ l('搜索范围 · 默认全库，ID 每行一个', 'Scope · defaults to this library, one ID per line') }}</summary>
      <div class="qs-split">
        <label>{{ l('文档 ID', 'Document IDs') }}<textarea v-model="documents" /></label>
        <label>{{ l('标签 ID', 'Tag IDs') }}<textarea v-model="tags" /></label>
      </div>
    </details>
    <div class="qs-grid">
      <label>{{ l('检索阶段', 'Retrieval stage') }}<select v-model="stage"><option v-for="v in ['final','rerank_select','tool_output','context_prepared']" :key="v">{{ v }}</option></select></label>
      <label>{{ l('证据要求', 'Match') }}<select v-model="match"><option v-for="v in ['all_groups','any_group','none','exclude','empty']" :key="v">{{ v }}</option></select></label>
      <label>Top K<input v-model.number="k" required type="number" min="1" max="200" /></label>
    </div>
    <h3>{{ l('期望证据', 'Expected evidence') }}</h3>
    <small>{{ l('同组内任一来源即可命中。要求作答时至少填写一组。只填文档 ID 可容忍重新切分。保存时锁定当前版本。', 'Any source within a group counts. Answer tests need at least one group. Use document IDs alone to tolerate re-chunking. Saving pins current versions.') }}</small>
    <div v-for="(set, i) in groups" :key="i" class="section qs-stack">
      <div class="qs-title">
        <strong>{{ l('证据组', 'Evidence group') }} {{ i + 1 }}</strong>
        <button class="link" type="button" @click="groups.splice(i,1)">{{ l('移除本组', 'Remove group') }}</button>
      </div>
      <div v-for="(a,j) in set" :key="j" class="qs-line">
        <label class="grow">{{ l('文档 ID', 'Document ID') }}<input v-model.trim="a.knowledge_id" @input="unpin(a)" :required="!!a.chunk_id" /></label>
        <label class="grow">{{ l('分块 ID（可选）', 'Chunk ID (optional)') }}<input v-model.trim="a.chunk_id" @input="unpin(a)" /></label>
        <small v-if="a.revision != null">v{{ a.revision }}</small>
        <button v-if="set.length > 1" type="button" @click="set.splice(j,1)">{{ l('删除', 'Remove') }}</button>
      </div>
      <EvidencePicker @pick="insert(set,$event)" @group="groups.push([pin($event)])" :allow-group="groups.length < 10" />
      <button type="button" class="link" @click="set.push({knowledge_id:'',chunk_id:''})">+ {{ l('等价证据', 'Alternative') }}</button>
    </div>
    <button type="button" :disabled="groups.length >= 10" @click="groups.push([{knowledge_id:'',chunk_id:''}])">+ {{ l('增加证据组', 'Add group') }}</button>
    <label>{{ l('预期行为', 'Expected behavior') }}<select v-model="behavior"><option v-for="v in ['answer','clarify','abstain']" :key="v">{{ v }}</option></select></label>
    <div class="qs-split">
      <label>{{ l('必要事实，每行一条', 'Required facts, one per line') }}<textarea v-model="facts" rows="3" /></label>
      <label>{{ l('禁止说法，每行一条', 'Forbidden claims, one per line') }}<textarea v-model="forbidden" rows="3" /></label>
    </div>
    <p v-if="!valid" class="qs-muted">{{ l('请填写问题并检查证据。无证据时只能选择澄清或拒答，并使用 none 或 empty。', 'Check the question and evidence. Without evidence use clarify or abstain, and none or empty.') }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <button class="primary" :disabled="busy || !valid">{{ l('确认并保存为新版本', 'Approve and save revision') }}</button>
  </form>
</template>
