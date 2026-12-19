<script setup lang="ts">
import { computed, inject, ref, watch } from 'vue'
import { ThumbUpIcon, ThumbDownIcon } from 'tdesign-icons-vue-next'
import { expired, statusOf, type Feedback, type Library, type SharePreview } from '@/api/quality'
import { useAuthStore } from '@/stores/auth'
import { answerFeedback } from './useFeedback'
import { reasons, useLabels } from './useLabels'

const props = defineProps<{ id: string; question: string; embed?: boolean; inline?: boolean }>()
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

function onBackdrop(e: MouseEvent) {
  if (e.target === dialog.value) dialog.value?.close()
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
  <div v-if="state && (!state.withdraw_only || state.vote)" class="quality-vote"
    :class="{ 'quality-vote--inline': inline, 'quality-vote--active': Boolean(state.vote || error) }">
    <span v-if="inline" class="quality-vote__divider" aria-hidden="true" />
    <button v-if="!state.withdraw_only" type="button" class="vote-btn"
      :title="label('有帮助', 'Helpful')" :aria-label="label('有帮助', 'Helpful')"
      :aria-pressed="state.vote === 'up'" :disabled="busy"
      @click="save(state.vote === 'up' ? '' : 'up')"><ThumbUpIcon /></button>
    <button v-if="!state.withdraw_only" type="button" class="vote-btn"
      :class="{ 'vote-btn--down': state.vote === 'down' }"
      :title="label('没有帮助', 'Not helpful')" :aria-label="label('没有帮助', 'Not helpful')"
      :aria-pressed="state.vote === 'down'" :disabled="busy"
      @click="state.vote === 'down' ? save('') : down()"><ThumbDownIcon /></button>
    <span v-if="state.share_state === 'shared'" class="shared-pill">{{ label('已分享', 'Shared') }}</span>
    <button v-if="state.vote" type="button" class="withdraw" :disabled="busy" @click="save('')">
      {{ label('撤回', 'Withdraw') }}
    </button>
    <span v-if="error && !dialog?.open" class="vote-err" role="alert">{{ error }}</span>

    <dialog ref="dialog" class="feedback-dialog" @close="reset" @click="onBackdrop" :aria-label="label('评价回答', 'Rate answer')">
      <form class="feedback-form" @submit.prevent="save('down')">
        <header class="feedback-head">
          <strong>{{ label('哪里需要改进？', 'What could be better?') }}</strong>
          <button type="button" class="close-btn" :aria-label="label('关闭', 'Close')" @click="dialog?.close()">×</button>
        </header>

        <div class="choice-chips">
          <label v-for="(text, key) in reasons" :key="key" class="chip" :class="{ 'is-selected': selected.includes(key) }">
            <input type="checkbox" :value="key" v-model="selected" />
            <span>{{ label(text[0], text[1]) }}</span>
          </label>
        </div>

        <div v-if="!embed" class="share-box">
          <label class="share-toggle">
            <input v-model="sharing" type="checkbox" @change="prepare()" />
            <span>{{ label('提交问题给空间维护者协助排查', 'Share this question with workspace admins') }}</span>
          </label>
          <small class="hint">{{ label('默认仅保存个人评价与原因，不会对管理员公开会话内容。', 'Only your private rating and reasons are saved by default.') }}</small>

          <div v-if="sharing" class="share-fields">
            <div class="privacy-tip">
              {{ label('以下你确认的内容将对空间管理员可见（保留 30 天），请先移除个人敏感信息。', 'Fields below are visible to workspace admins for 30 days. Remove personal information first.') }}
            </div>
            <label class="field">
              <span>{{ label('目标知识库', 'Knowledge base') }}</span>
              <select required v-model="target" :aria-label="label('目标知识库', 'Knowledge base')" @change="include = false">
                <option value="">{{ label('选择目标知识库', 'Choose a knowledge base') }}</option>
                <option v-for="kb in libraries" :key="kb.id" :value="kb.id">{{ kb.name }}</option>
              </select>
            </label>
            <label class="field">
              <span>{{ label('问题', 'Question') }}</span>
              <textarea v-model="question" required maxlength="2048" rows="3" />
            </label>
            <label class="field">
              <span>{{ label('答复摘录（可选）', 'Answer excerpt (optional)') }}</span>
              <textarea v-model="excerpt" maxlength="2048" rows="2" />
            </label>
            <label class="field">
              <span>{{ label('补充说明（可选）', 'Additional details (optional)') }}</span>
              <input v-model="comment" maxlength="500" />
            </label>
            <label v-if="preview?.available && target === preview.target_kb_id" class="share-toggle">
              <input v-model="include" type="checkbox" />
              <span>
                {{ preview.coverage === 'detail'
                  ? label('同时分享检索阶段、候选标识和排名分数', 'Include retrieval stages, candidate IDs and scores')
                  : label('同时分享检索阶段统计', 'Include retrieval stage counts') }}
              </span>
            </label>
            <small v-else class="hint">{{ label('仅分享你填写的文本，不附带检索诊断记录。', 'Only the text you enter will be shared.') }}</small>
          </div>
        </div>
        <small v-else class="hint">{{ label('默认仅提交评价和原因，随时可撤回。', 'Only your rating and reasons are sent; you can withdraw anytime.') }}</small>

        <span v-if="error" class="vote-err" role="alert">{{ error }}</span>

        <footer class="feedback-foot">
          <button type="button" class="cancel-btn" @click="dialog?.close()">{{ label('取消', 'Cancel') }}</button>
          <button type="submit" class="send-btn" :disabled="busy || (sharing && (!target || !question.trim()))">
            {{ label('提交评价', 'Submit feedback') }}
          </button>
        </footer>
      </form>
    </dialog>
  </div>
</template>

<style scoped>
.quality-vote {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  margin: 6px 0 4px -4px;
  color: color-mix(in srgb, var(--td-text-color-primary) 55%, transparent);
  font-size: var(--app-text-sm);
}
.quality-vote--inline {
  margin: 0;
}
.quality-vote__divider {
  width: 1px;
  height: 14px;
  background: var(--td-component-stroke);
  margin: 0 4px;
  flex-shrink: 0;
}
.vote-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: inherit;
  cursor: pointer;
  font-size: var(--app-text-xl);
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;
}
.vote-btn:disabled { cursor: wait; opacity: .5 }
.vote-btn:hover:not(:disabled) {
  background: color-mix(in srgb, var(--td-text-color-primary) 5%, transparent);
  color: var(--td-text-color-secondary);
}
.vote-btn[aria-pressed=true] {
  background: var(--td-brand-color-light);
  color: var(--td-brand-color);
}
.vote-btn--down[aria-pressed=true] {
  background: color-mix(in srgb, var(--td-warning-color) 12%, transparent);
  color: var(--td-warning-color-7);
}
.shared-pill {
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color-light);
  color: var(--td-brand-color);
  font-size: var(--app-text-xs);
  font-weight: 500;
  margin-left: 4px;
}
.withdraw {
  padding: 2px 7px;
  border: 0;
  border-radius: var(--app-radius-xs);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  cursor: pointer;
  margin-left: 2px;
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;
}
.withdraw:hover:not(:disabled) {
  background: color-mix(in srgb, var(--td-text-color-primary) 5%, transparent);
  color: var(--td-text-color-primary);
}
.vote-err {
  color: var(--td-error-color);
  font-size: var(--app-text-sm);
  margin-left: 4px;
}

.feedback-dialog {
  width: min(460px, 90vw);
  max-height: 86vh;
  box-sizing: border-box;
  overflow: auto;
  border-radius: var(--app-radius-xl);
  border: 1px solid var(--td-component-stroke);
  padding: var(--app-space-5);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  box-shadow: var(--td-shadow-3);
  margin: auto;
  font-size: var(--app-text-base);
  color-scheme: light dark;
}
.feedback-dialog::backdrop {
  background: color-mix(in srgb, var(--td-text-color-primary) 35%, transparent);
}
.feedback-form { display: flex; flex-direction: column; gap: var(--app-space-4) }
.feedback-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}
.feedback-head strong { font-size: var(--app-text-xl); font-weight: 600 }
.close-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-2xl);
  cursor: pointer;
}
.close-btn:hover { background: var(--td-bg-color-secondarycontainer); color: var(--td-text-color-primary) }

.choice-chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}
.chip {
  position: relative;
  display: inline-flex;
  align-items: center;
  padding: 5px 12px;
  border-radius: var(--app-radius-pill);
  border: 1px solid var(--td-component-border);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-md);
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;
}
.chip input {
  position: absolute;
  opacity: 0;
  pointer-events: none;
}
.chip:hover { border-color: var(--td-brand-color) }
.chip:has(input:focus-visible) { outline: 2px solid var(--td-brand-color-focus); outline-offset: 2px }
.chip.is-selected {
  border-color: var(--td-brand-color);
  background: var(--td-brand-color-light);
  color: var(--td-brand-color);
  font-weight: 500;
}

.share-box {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  padding: var(--app-space-3);
  border-radius: var(--app-radius-lg);
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
}
.share-toggle {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  font-size: var(--app-text-md);
  font-weight: 500;
  cursor: pointer;
}
.share-toggle input { accent-color: var(--td-brand-color); margin: 0 }
.hint { font-size: var(--app-text-sm); color: var(--td-text-color-secondary); line-height: 1.5 }
.share-fields { display: flex; flex-direction: column; gap: var(--app-space-3); margin-top: var(--app-space-1) }
.privacy-tip {
  font-size: var(--app-text-sm);
  line-height: 1.55;
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  color: var(--td-warning-color-7);
  background: color-mix(in srgb, var(--td-warning-color) 11%, var(--td-bg-color-container));
}
.field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  font-size: var(--app-text-md);
  font-weight: 500;
}
.field select,
.field textarea,
.field input {
  width: 100%;
  box-sizing: border-box;
  font: inherit;
  font-weight: 400;
  color: var(--td-text-color-primary);
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-md);
  padding: 7px 10px;
}
.field select {
  appearance: none;
  padding-right: 30px;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='14' height='14' viewBox='0 0 24 24' fill='none' stroke='%238b8b8b' stroke-width='2' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='m6 9 6 6 6-6'/%3E%3C/svg%3E");
  background-repeat: no-repeat;
  background-position: right 9px center;
  background-size: 14px 14px;
}
.field select:focus,
.field textarea:focus,
.field input:focus { outline: none; border-color: var(--td-brand-color) }

.feedback-foot {
  display: flex;
  justify-content: flex-end;
  gap: var(--app-space-2);
  padding-top: var(--app-space-1);
}
.cancel-btn, .send-btn {
  padding: 7px 14px;
  border-radius: var(--app-radius-md);
  font-size: var(--app-text-md);
  font-weight: 500;
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease, border-color var(--app-motion-fast) ease;
}
.cancel-btn {
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-border);
  color: var(--td-text-color-primary);
}
.cancel-btn:hover { border-color: var(--td-brand-color); color: var(--td-brand-color) }
.send-btn {
  background: var(--td-brand-color);
  border: 1px solid var(--td-brand-color);
  color: var(--td-text-color-anti);
}
.send-btn:hover:not(:disabled) { background: var(--td-brand-color-active); border-color: var(--td-brand-color-active) }
.send-btn:disabled { opacity: .5; cursor: not-allowed }
</style>
