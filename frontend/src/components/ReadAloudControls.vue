<template>
  <span v-if="hasContent" class="read-aloud-controls" :data-open="active || optionsVisible" @click.stop>
    <t-button size="small" variant="outline" shape="round" :disabled="!player"
      :title="player ? playLabel : t('chat.readAloud.unavailable')"
      :aria-label="player ? playLabel : t('chat.readAloud.unavailable')" @click="togglePlayback">
      <ChatActionIcon :name="status === 'speaking' ? 'pause' : status === 'paused' ? 'play' : 'sound'" />
    </t-button>
    <t-button v-if="active" size="small" variant="outline" shape="round" :title="t('chat.readAloud.stop')"
      :aria-label="t('chat.readAloud.stop')" @click="player?.stop(owner)">
      <t-icon name="stop" />
    </t-button>
    <t-popup v-if="player" v-model:visible="optionsVisible" trigger="click" placement="top">
      <t-button size="small" variant="outline" shape="round" :title="t('chat.readAloud.options')"
        :aria-label="t('chat.readAloud.options')"><t-icon name="chevron-down" size="14px" /></t-button>
      <template #content>
        <div class="read-aloud-options">
          <p>{{ t('chat.readAloud.optionsHint') }}</p>
          <label>{{ t('chat.readAloud.rate') }}
            <select v-model.number="rate" :disabled="active" :aria-label="t('chat.readAloud.rate')">
              <option v-for="value in [0.5, 0.75, 1, 1.25, 1.5, 2]" :key="value" :value="value">{{ value }}×</option>
            </select>
          </label>
          <label>{{ t('chat.readAloud.volume') }}
            <input v-model.number="volume" type="range" min="0" max="1" step="0.1" :disabled="active"
              :aria-label="t('chat.readAloud.volume')" />
            <output>{{ Math.round(volume * 100) }}%</output>
          </label>
        </div>
      </template>
    </t-popup>
    <span v-if="current && player?.state.error" class="read-aloud-error" role="status">{{ t('chat.readAloud.failed') }}</span>
    <span v-else-if="empty" class="read-aloud-error" role="status">{{ t('chat.readAloud.empty') }}</span>
  </span>
</template>

<script setup lang="ts">
import { computed, ref, watch, onUnmounted, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import { routeLocationKey } from 'vue-router'
import ChatActionIcon from './ChatActionIcon.vue'
import { browserReadAloudPlayer, readAloudText } from '@/utils/readAloud'

const props = defineProps<{ content: string }>()
const { t, locale } = useI18n()
// Embedded chat also renders reply actions without a Vue Router provider.
const route = inject(routeLocationKey, null)
const owner = Symbol('reply-read-aloud')
const player = browserReadAloudPlayer()
const rate = ref(1)
const volume = ref(1)
const optionsVisible = ref(false)
const empty = ref(false)
const hasContent = computed(() => !!props.content.trim())
const current = computed(() => player?.state.owner === owner)
const status = computed(() => current.value ? player!.state.status : 'idle')
const active = computed(() => status.value !== 'idle')
const playLabel = computed(() => t(status.value === 'speaking'
  ? 'chat.readAloud.pause' : status.value === 'paused' ? 'chat.readAloud.resume' : 'chat.readAloud.play'))

function togglePlayback() {
  if (!player) return
  optionsVisible.value = false
  if (status.value === 'speaking') player?.pause(owner)
  else if (status.value === 'paused') player?.resume(owner)
  else {
    // Lex Markdown only after the user clicks, not for every answer on render.
    const text = readAloudText(props.content)
    empty.value = !text
    if (text) player.play(owner, text, locale.value, rate.value, volume.value)
  }
}
watch(() => props.content, () => { player?.stop(owner); empty.value = false })
watch(() => route?.fullPath, () => player?.stop(owner))
onUnmounted(() => player?.stop(owner))
</script>

<style scoped>
.read-aloud-controls { display: inline-flex; align-items: center; gap: 2px; }
:global(.answer-toolbar:has(.read-aloud-controls[data-open="true"])) {
  opacity: 1;
  pointer-events: auto;
}
.read-aloud-options { display: flex; flex-direction: column; gap: 8px; padding: 8px; max-width: 260px; }
.read-aloud-options p { margin: 0; font-size: var(--app-text-xs); color: var(--td-text-color-secondary); }
.read-aloud-options label { display: flex; align-items: center; gap: 8px; font-size: var(--app-text-sm); }
.read-aloud-options input { width: 120px; }
.read-aloud-options select { color: inherit; background: var(--td-bg-color-container); }
.read-aloud-error { max-width: 240px; font-size: var(--app-text-xs); color: var(--td-error-color); }
</style>
