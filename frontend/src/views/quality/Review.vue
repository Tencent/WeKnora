<script setup lang="ts">
import { ref } from 'vue'
import { getChunkByIdOnly } from '@/api/knowledge-base'
import { statusOf, type Anchor, type Run, type ResultItem, type TestDetail } from '@/api/quality'
import { pathID, shortID, useWorkspace } from './workspace'
import { useQualityDict } from './useLabels'

const props = defineProps<{ current: Run; detail: TestDetail; item: ResultItem; blind: boolean }>()
const emit = defineEmits<{ reviewed: [] }>()
const { run, send, label: l, kb, busy, error, open, list, read, invalidate, docName } = useWorkspace()
const d = useQualityDict()

const spec = props.detail.snapshot.spec
const result = props.item.result!
const answer = result.answer
const expect = spec.expect
const decision = ref('inconclusive')
const latest = ref(props.item.review_round || 0)
const round = ref(latest.value || 1)
const version = ref(props.item.version)
const drifted = ref(false)
const behavior = ref('')
const facts = ref((expect.required_facts || []).map(() => false))
const grounded = ref(facts.value.slice())
const forbidden = ref((expect.forbidden_claims || []).map(() => false))
const supported = ref((answer?.citations || []).map(() => false))
const passage = ref('')
const passageMeta = ref('')

function inspect(a: Anchor) {
  passage.value = ''
  passageMeta.value = `${docName(a.knowledge_id)} · ${shortID(a.chunk_id, 12)}`
  void run(async () => {
    const res = await getChunkByIdOnly(pathID(a.chunk_id!))
    if (res.data?.id !== a.chunk_id || res.data?.knowledge_base_id !== kb.id || res.data?.knowledge_id !== a.knowledge_id) {
      invalidate(404)
      return
    }
    if (a.revision != null && res.data.content_revision !== a.revision) drifted.value = true
    passage.value = res.data.content
  })
}

function save() {
  if (decision.value === 'pass' && drifted.value) return
  const input = {
    item_version: version.value, decision: decision.value, behavior: behavior.value, round: round.value,
    required_facts: facts.value, grounded: grounded.value, forbidden_claims: forbidden.value, supported: supported.value,
  }
  void run(async () => {
    const path = '/runs/' + pathID(props.current.id) + '/items'
    try {
      await send(path + '/' + pathID(props.item.id) + '/reviews', input, props.current.version)
    } catch (e) {
      if (statusOf(e) !== 412) throw e
      const item = props.item
      const [page, pinned] = await Promise.all([
        list<ResultItem>(path, { test_id: item.test_id, repeat_no: String(item.repeat_no) }),
        read<TestDetail>('/tests/' + pathID(item.test_id) + '?rev=' + item.test_rev),
      ])
      const fresh = page.rows.find(row => row.id === item.id && row.test_rev === item.test_rev)
      if (!fresh?.result || !fresh.version || pinned.snapshot.rev !== item.test_rev ||
        pinned.snapshot.source_id !== props.detail.snapshot.source_id ||
        JSON.stringify(fresh.result.answer) !== JSON.stringify(answer)) {
        invalidate(410)
        return
      }
      version.value = fresh.version
      latest.value = fresh.review_round || 0
      round.value = Math.max(round.value, latest.value)
      error.value = l('该回答有新评审。已重新核对来源并保留你的选择，请检查轮次后再提交。', 'Another review arrived. Source rechecked and selections kept. Check the round before resubmitting.')
      return
    }
    emit('reviewed')
  })
}
</script>

<template>
  <div class="qs-stack">
    <div class="qs-line">
      <span class="qs-badge qs-badge--info">{{ l('预期行为：', 'Expected: ') }}{{ d.behavior(expect.behavior) }}</span>
      <span class="qs-badge">{{ d.assertStage(spec.retrieval_assertion.stage) }} @{{ spec.retrieval_assertion.k }}</span>
      <span class="qs-badge">{{ d.matchMode(spec.retrieval_assertion.match) }}</span>
    </div>

    <template v-if="!blind">
      <div class="qs-title">
        <div class="qs-line">
          <span>{{ l('检索结论：', 'Retrieval:') }}</span>
          <span class="qs-badge" :class="'qs-badge--' + d.verdictTone(result.score.verdict)">{{ d.verdict(result.score.verdict) }}</span>
          <span v-if="result.score.reason" class="qs-badge" :class="'qs-badge--' + d.dropReasonTone(result.score.reason)">
            {{ d.dropReason(result.score.reason) }}
          </span>
        </div>
        <button v-if="current.mode !== 'index'" type="button" class="qs-btn-sm"
          @click="open('probe', { derived: detail, mode: result.tool?.requested_mode, limit: result.tool?.limit, question: spec.question, scope: spec.scope, profile: current.profile, anchor: expect.evidence.all_of?.[0]?.any_of[0] })">
          {{ l('用当前配置调试', 'Probe current settings') }}
        </button>
      </div>

      <details v-if="result.rows?.length">
        <summary>{{ l('排名与证据来源', 'Ranked evidence') }} ({{ result.rows.length }})</summary>
        <div class="qs-stack-sm">
          <div v-for="(row, i) in result.rows" :key="i" class="qs-line">
            <span class="qs-badge">#{{ i + 1 }}</span>
            <button v-for="a in row" :key="a.chunk_id || a.knowledge_id" type="button" :disabled="!a.chunk_id || busy"
              class="link" :title="`${a.knowledge_id} / ${a.chunk_id}`" @click="inspect(a)">
              {{ docName(a.knowledge_id) }} · {{ shortID(a.chunk_id, 10) }}
            </button>
          </div>
        </div>
      </details>
    </template>

    <p v-if="answer && result.degraded" class="qs-note qs-note--warn">
      {{ l('本次回答涉及降级，无法人工判定，请查看原因并复测。', 'Degraded answer. Check the reason and rerun before review.') }}
      {{ d.dropReason(result.score.reason) }}
    </p>

    <form v-else-if="answer && ['succeeded', 'partial'].includes(current.status)" class="qs-stack section" @submit.prevent="save">
      <h3>{{ l('模型回答内容', 'Generated answer') }}</h3>
      <p class="quote">{{ answer.text }}</p>
      <p v-if="answer.invalid_citations || answer.truncated || answer.fallback" class="qs-note qs-note--warn">
        {{ l('无效引用', 'Invalid citations') }} {{ answer.invalid_citations }}
        {{ answer.truncated ? ' · ' + l('回答已截断', 'Truncated') : '' }}
        {{ answer.fallback ? ' · ' + l('兜底回答', 'Fallback') : '' }}
      </p>

      <details v-if="answer.sent_evidence?.length">
        <summary>{{ l('送入模型的证据 · 点击查看原文', 'Sent evidence · click to inspect') }} ({{ answer.sent_evidence.length }})</summary>
        <div class="qs-stack-sm">
          <div v-for="a in answer.sent_evidence" :key="a.chunk_id" class="qs-line">
            <button type="button" class="link" :disabled="!a.chunk_id || busy" @click="inspect(a)">
              {{ docName(a.knowledge_id) }} · {{ shortID(a.chunk_id, 12) }}
            </button>
          </div>
        </div>
      </details>

      <label>{{ l('实际行为', 'Observed behavior') }}
        <select v-model="behavior" required>
          <option disabled value="">{{ l('请选择', 'Choose') }}</option>
          <option v-for="v in ['answer', 'clarify', 'abstain']" :key="v" :value="v">{{ d.behavior(v) }}</option>
        </select>
      </label>

      <div v-for="(v, i) in expect.required_facts" :key="i" class="section qs-stack-sm">
        <p>{{ v }}</p>
        <div class="qs-line">
          <label class="check"><input v-model="facts[i]" type="checkbox" />{{ l('回答覆盖', 'Included') }}</label>
          <label class="check"><input v-model="grounded[i]" type="checkbox" />{{ l('有证据支持', 'Grounded') }}</label>
        </div>
      </div>

      <label v-for="(v, i) in expect.forbidden_claims" :key="v" class="check">
        <input v-model="forbidden[i]" type="checkbox" />{{ l('出现禁止说法', 'Forbidden claim present') }} · {{ v }}
      </label>

      <div v-for="(a, i) in answer.citations" :key="i" class="qs-line">
        <label class="check"><input v-model="supported[i]" type="checkbox" />{{ l('引用支持回答', 'Citation supports answer') }} #{{ i + 1 }}</label>
        <button type="button" class="link" :disabled="!a.chunk_id || busy" @click="inspect(a)">
          {{ docName(a.knowledge_id) }} · {{ shortID(a.chunk_id, 10) }}
        </button>
      </div>

      <div class="qs-grid section">
        <label>{{ l('复核轮次', 'Review round') }}
          <input v-model.number="round" type="number" :min="latest || 1" :max="Math.min(10, latest + 1)" required />
        </label>
        <label>{{ l('人工结论', 'Decision') }}
          <select v-model="decision">
            <option value="inconclusive">{{ d.verdict('inconclusive') }}</option>
            <option value="pass">{{ d.verdict('pass') }}</option>
            <option value="fail">{{ d.verdict('fail') }}</option>
          </select>
        </label>
      </div>
      <small>{{ l('首轮出现分歧时可进入下一轮，复核需两位不同评审员在同一轮给出一致判断。', 'Start a new round for disputed results. Matching findings from two different reviewers are required.') }}</small>
      <p v-if="error" role="alert">{{ error }}</p>
      <button type="submit" class="primary" :disabled="busy || (drifted && decision === 'pass')">{{ l('提交人工评审', 'Submit review') }}</button>
    </form>

    <p v-if="drifted" class="qs-note qs-note--warn">
      {{ l('原文已更新，当前内容无法证明运行时的回答。请重新标注并复测。', 'Source changed since the run. Relabel and rerun before approval.') }}
    </p>
    <div v-if="passage" class="section qs-stack-sm">
      <small>{{ l('原文预览：', 'Passage: ') }}{{ passageMeta }}</small>
      <p class="quote">{{ passage }}</p>
    </div>
  </div>
</template>
