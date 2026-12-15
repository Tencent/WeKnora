<script setup lang="ts">
import { computed, inject, ref, watch } from 'vue'
import { ThumbUpIcon, ThumbDownIcon } from 'tdesign-icons-vue-next'
import { expired, statusOf, type Feedback, type Library, type SharePreview } from '@/api/quality'
import { useAuthStore } from '@/stores/auth'
import { answerFeedback } from './useFeedback'
import { reasons, useLabels } from './useLabels'

const props = defineProps<{ id: string; question: string; embed?: boolean }>()
const q = inject(answerFeedback)!
const auth = useAuthStore()
const label = useLabels()
const state = computed(() => q.states.get(props.id))
const busy = computed(() => q.saving.has(props.id))
const dialog = ref<HTMLDialogElement>()
const selected = ref<string[]>([])
const sharing = ref(false)
const include = ref(false)
const target = ref('')
const preview = ref<SharePreview>()
const libraries = ref<Library[]>([])
const question = ref('')
const excerpt = ref('')
const comment = ref('')
const error = ref('')
let seq = 0

function reset() {
  seq++
  sharing.value = false
  include.value = false
  preview.value = undefined
  question.value = excerpt.value = comment.value = target.value = error.value = ''
  selected.value = []
  libraries.value = []
}

watch([() => q.generation.value, () => props.id], () => {
  dialog.value?.close()
  reset()
}, { flush: 'sync' })

function down() {
  reset()
  question.value = props.question
  dialog.value?.showModal()
}

async function prepare() {
  const stamp = ++seq
  include.value = false
  target.value = ''
  preview.value = undefined
  if (!sharing.value) return
  try {
    const { listKnowledgeBases } = await import('@/api/knowledge-base')
    if (stamp !== seq) return
    const [p, kbs] = await Promise.all([q.preview(props.id), listKnowledgeBases()])
    if (stamp !== seq) return
    libraries.value = ((kbs.data || []) as Library[]).filter(kb => !kb.is_temporary && kb.type !== 'wiki' && Number(kb.tenant_id) === Number(auth.effectiveTenantId))
    preview.value = p
    target.value = p.target_kb_id ?? ''
  } catch (e) {
    if (stamp !== seq) return
    if (expired(e)) q.clear()
    else error.value = label('无法加载分享范围，请重试。', 'Could not verify sharing scope. Try again.')
  }
}

async function save(vote: Feedback['vote']) {
  error.value = ''
  const shared = vote === 'down' && sharing.value && !props.embed
  const stamp = seq
  try {
    await q.save(props.id, vote, vote === 'down' ? selected.value : [], shared ? {
      enabled: true, question: question.value.trim(), target_kb_id: target.value,
      answer: excerpt.value.trim(), comment: comment.value.trim(),
      include_diagnostics: include.value, scope_hash: include.value ? preview.value?.scope_hash : undefined,
    } : { enabled: false })
    if (stamp === seq) dialog.value?.close()
  } catch (e) {
    if (stamp !== seq) return
    if (shared && [409, 412].includes(statusOf(e))) {
      await prepare()
      if (stamp + 1 !== seq || error.value) return
    }
    error.value = [409, 412].includes(statusOf(e))
      ? label('评价或证据范围已变化，请重新确认。', 'Feedback or evidence changed. Please confirm again.')
      : label('提交失败，请重试。', 'Could not save. Try again.')
  }
}
</script>

<template>
  <div v-if="state && (!state.withdraw_only || state.vote)" class="quality-vote">
    <button v-if="!state.withdraw_only" type="button" :aria-label="label('有帮助', 'Helpful')" :aria-pressed="state.vote === 'up'"
      :disabled="busy" @click="save(state.vote === 'up' ? '' : 'up')"><ThumbUpIcon /></button>
    <button v-if="!state.withdraw_only" type="button" :aria-label="label('没有帮助', 'Not helpful')" :aria-pressed="state.vote === 'down'"
      :disabled="busy" @click="state.vote === 'down' ? save('') : down()"><ThumbDownIcon /></button>
    <span v-if="state.share_state === 'shared'">{{ label('已分享', 'Shared') }}</span>
    <button v-if="state.vote" type="button" class="withdraw" :disabled="busy" @click="save('')">
      {{ label('撤回', 'Withdraw') }}
    </button>
    <span v-if="error && !dialog?.open" role="alert">{{ error }}</span>
    <dialog ref="dialog" @close="reset" :aria-label="label('评价回答', 'Rate answer')">
      <form @submit.prevent="save('down')">
        <strong>{{ label('哪里需要改进？', 'What could be better?') }}</strong>
        <div class="choice-grid">
          <label v-for="(text, key) in reasons" :key="key">
            <input type="checkbox" :value="key" v-model="selected" /> {{ label(text[0], text[1]) }}
          </label>
        </div>
        <label v-if="!embed">
          <input v-model="sharing" type="checkbox" @change="prepare()" />
          {{ label('提交问题给空间维护者', 'Share a question with workspace admins') }}
        </label>
        <small>{{ label('默认只提交评价和原因。', 'Only your rating and reasons are sent by default.') }}</small>
        <template v-if="sharing">
          <small>{{ label('下列内容将对空间管理员可见，保留 30 天。请先移除个人信息。', 'Admins can see the fields below for 30 days. Remove personal information first.') }}</small>
          <select required v-model="target" :aria-label="label('目标知识库', 'Knowledge base')" @change="include = false">
            <option value="">{{ label('选择目标知识库', 'Choose a knowledge base') }}</option>
            <option v-for="kb in libraries" :key="kb.id" :value="kb.id">{{ kb.name }}</option>
          </select>
          <label>{{ label('问题', 'Question') }}<textarea v-model="question" required maxlength="2048" rows="3" /></label>
          <label>{{ label('答复摘录（可选）', 'Answer excerpt (optional)') }}<textarea v-model="excerpt" maxlength="2048" /></label>
          <label>{{ label('补充说明（可选）', 'Additional details (optional)') }}<input v-model="comment" maxlength="500" /></label>
          <label v-if="preview?.available && target === preview.target_kb_id">
            <input v-model="include" type="checkbox" />
            {{ preview.coverage === 'detail' ? label('同时分享检索阶段、候选标识和排名分数', 'Include retrieval stages, candidate IDs and scores') : label('同时分享检索阶段统计', 'Include retrieval stage counts') }}
          </label>
          <small v-else>{{ label('仅分享你填写的内容，不附带检索记录。', 'Only the fields you fill out will be shared.') }}</small>
        </template>
        <span v-if="error" role="alert">{{ error }}</span>
        <footer>
          <button type="button" @click="dialog?.close()">{{ label('取消', 'Cancel') }}</button>
          <button class="send" :disabled="busy || sharing && (!target || !question.trim())">{{ label('提交评价', 'Submit feedback') }}</button>
        </footer>
      </form>
    </dialog>
  </div>
</template>

<style scoped>
.quality-vote { display:flex; align-items:center; gap:5px; margin:4px 0 8px; color:var(--td-text-color-secondary); font-size:var(--app-text-sm) }
button, input, select, textarea { color:inherit; font:inherit }
button { cursor:pointer; border-radius:var(--app-radius-md); background:none; border:0; padding:5px 7px; display:inline-flex; align-items:center; font-size:var(--app-text-xl) }
button:disabled { cursor:wait; opacity:.55 }
.withdraw { font-size:var(--app-text-sm) }
button:hover, button[aria-pressed=true] { background:var(--td-brand-color-light); color:var(--td-brand-color) }
dialog { width:min(420px,86vw); max-height:85vh; box-sizing:border-box; overflow:auto; border-radius:var(--app-radius-xl); border:1px solid var(--td-component-stroke); padding:22px; background:var(--td-bg-color-container); color:var(--td-text-color-primary); margin:auto; font-size:var(--app-text-base) }
dialog::backdrop { background:#14231e60 }
form { display:grid; gap:14px }
strong { font-size:var(--app-text-2xl) }
.choice-grid { display:grid; grid-template-columns:1fr 1fr; gap:10px }
label { line-height:1.5 }
small { line-height:1.6; opacity:.76 }
textarea,select,input:not([type=checkbox]) { display:block; margin-top:4px; width:100%; border-radius:var(--app-radius-sm); border:1px solid var(--td-component-border); padding:8px; background:inherit; box-sizing:border-box }
input[type=checkbox] { accent-color:var(--td-brand-color) }
footer { display:flex; justify-content:flex-end; gap:12px }
footer button { padding:8px 14px; font-size:var(--app-text-base) }
.send,.send:hover { background:var(--td-brand-color); color:white }
[role=alert] { color:var(--td-error-color) }
</style>
