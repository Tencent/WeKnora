<script setup lang="ts">
import { ref } from 'vue'
import { getChunkByIdOnly } from '@/api/knowledge-base'
import type { Anchor, Run, ResultItem, TestDetail } from '@/api/quality'
import { pathID, useWorkspace } from './workspace'

const props = defineProps<{ current: Run; detail: TestDetail; item: ResultItem; blind: boolean }>()
const emit = defineEmits<{ reviewed: [] }>()
const { run, send, label: l, kb, busy, error, open } = useWorkspace()
const spec = props.detail.snapshot.spec
const result = props.item.result!
const answer = result.answer
const expect = spec.expect
const decision = ref('inconclusive')
const latest = props.item.review_round || 0
const round = ref(latest || 1)
const behavior = ref('')
const facts = ref((expect.required_facts || []).map(() => false))
const grounded = ref(facts.value.slice())
const forbidden = ref((expect.forbidden_claims || []).map(() => false))
const supported = ref((answer?.citations || []).map(() => false))
const passage = ref('')

function inspect(a: Anchor) {
  passage.value = ''
  void run(async () => {
    const res = await getChunkByIdOnly(pathID(a.chunk_id!))
    if (res.data?.knowledge_base_id === kb.id && res.data?.knowledge_id === a.knowledge_id) {
      passage.value = res.data.content
    }
  })
}
function save() {
  const input = { decision:decision.value, behavior:behavior.value, round:round.value,
    required_facts:facts.value, grounded:grounded.value, forbidden_claims:forbidden.value, supported:supported.value }
  void run(async () => {
    await send('/runs/' + pathID(props.current.id) + '/items/' + pathID(props.item.id) + '/reviews', input, props.current.version)
    emit('reviewed')
  })
}
</script>
<template>
  <section class="qs-card qs-stack">
    <h2>{{ spec.question }}</h2>
    <p>{{ l('预期', 'Expected') }} · {{ expect.behavior }} · {{ spec.retrieval_assertion.stage }} @{{ spec.retrieval_assertion.k }} · {{ spec.retrieval_assertion.match }}</p>
    <template v-if="!blind">
      <p>{{ l('检索结论', 'Retrieval') }} · {{ result.score.verdict }} {{ result.score.reason }}</p>
      <details>
        <summary>{{ l('排名与证据来源', 'Ranked evidence') }}</summary>
        <div v-for="(row,i) in result.rows" :key="i" class="qs-line">
          #{{ i + 1 }}
          <button v-for="a in row" :key="a.chunk_id || a.knowledge_id" :disabled="!a.chunk_id || busy" class="link" @click="inspect(a)">{{ a.knowledge_id }} / {{ a.chunk_id }}</button>
        </div>
      </details>
      <button v-if="current.mode !== 'index'" @click="open('probe',{question:spec.question,scope:spec.scope,profile:current.profile,anchor:expect.evidence.all_of?.[0]?.any_of[0]})">{{ l('用当前配置调试', 'Probe current settings') }}</button>
    </template>
    <form v-if="answer && ['succeeded','partial'].includes(current.status)" class="qs-stack" @submit.prevent="save">
      <p class="quote">{{ answer.text }}</p>
      <p v-if="answer.invalid_citations || answer.truncated || answer.fallback" class="qs-note warn">
        {{ l('无效引用', 'Invalid citations') }} {{ answer.invalid_citations }} · {{ answer.truncated ? l('回答已截断', 'Truncated') : '' }} {{ answer.fallback ? l('兜底回答', 'Fallback') : '' }}
      </p>
      <details>
        <summary>{{ l('送入模型的证据 · 点击查看当前原文', 'Sent evidence · open current source') }}</summary>
        <div v-for="a in answer.sent_evidence" :key="a.chunk_id" class="qs-line">
          <button type="button" class="link" :disabled="!a.chunk_id || busy" @click="inspect(a)">{{ a.knowledge_id }} · {{ a.chunk_id }}</button>
        </div>
      </details>
      <label>{{ l('实际行为', 'Observed behavior') }}
        <select v-model="behavior" required><option disabled value="">{{ l('请选择', 'Choose') }}</option>
          <option v-for="v in ['answer','clarify','abstain']" :key="v">{{ v }}</option></select>
      </label>
      <div v-for="(v,i) in expect.required_facts" :key="i" class="section">
        <p>{{ v }}</p>
        <div class="qs-line">
          <label class="check"><input v-model="facts[i]" type="checkbox" />{{ l('回答覆盖', 'Included') }}</label>
          <label class="check"><input v-model="grounded[i]" type="checkbox" />{{ l('有证据支持', 'Grounded') }}</label>
        </div>
      </div>
      <label v-for="(v,i) in expect.forbidden_claims" :key="v" class="check"><input v-model="forbidden[i]" type="checkbox" />{{ l('出现禁止说法', 'Forbidden claim present') }} · {{ v }}</label>
      <div v-for="(a,i) in answer.citations" :key="i" class="qs-line">
        <label class="check"><input v-model="supported[i]" type="checkbox" />{{ l('引用支持回答', 'Citation supports answer') }} #{{ i + 1 }}</label>
        <button type="button" class="link" :disabled="!a.chunk_id || busy" @click="inspect(a)">{{ a.chunk_id }}</button>
      </div>
      <div class="qs-grid">
        <label>{{ l('复核轮次', 'Review round') }}<input v-model.number="round" type="number" :min="latest || 1" :max="Math.min(10,latest+1)" required /></label>
        <p class="qs-muted">{{ l('首轮出现分歧时可进入下一轮。复核需要两位不同评审员在同一轮给出一致判断。', 'Start a new round for disputed results. A new round requires matching findings from two different reviewers.') }}</p>
        <label>{{ l('结论', 'Decision') }}<select v-model="decision"><option v-for="v in ['inconclusive','pass','fail']" :key="v">{{ v }}</option></select></label>
      </div>
      <p v-if="error" role="alert">{{ error }}</p>
      <button class="primary" :disabled="busy">{{ l('提交人工评审', 'Submit review') }}</button>
    </form>
    <p v-if="passage" class="quote">{{ passage }}</p>
  </section>
</template>
