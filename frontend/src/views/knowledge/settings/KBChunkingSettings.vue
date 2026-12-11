<template>
  <div class="kb-chunking-settings" :class="{ 'kb-chunking-settings--embedded': embedded }">
    <div v-if="!embedded" class="section-header">
      <div class="section-header-text">
        <h2>{{ $t('knowledgeEditor.chunking.title') }}</h2>
        <p class="section-description">{{ $t('knowledgeEditor.chunking.description') }}</p>
      </div>
    </div>

    <div class="settings-group">
      <!-- Strategy -->
      <div class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.chunking.strategyLabel') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.chunking.strategyDescription') }}</p>
        </div>
        <div class="setting-control strategy-control">
          <t-select
            v-model="localStrategy"
            :options="strategyOptions"
            :placeholder="$t('knowledgeEditor.chunking.strategyPlaceholder')"
            :clearable="true"
            @change="handleStrategyChange"
            :style="selectStyle"
          />
          <!-- Test trigger sits right next to the strategy picker so users
               discover it exactly when they're deciding which strategy to
               use on their content. -->
          <KBChunkingDebug v-if="!embedded" :config="debugConfig" />
        </div>
      </div>

      <!-- Strategy explanation panel -->
      <div v-if="currentStrategyInfo" class="strategy-info-panel">
        <t-icon name="info-circle" class="strategy-info-icon" />
        <p>
          <strong>{{ currentStrategyInfo.label }}:</strong>
          {{ currentStrategyInfo.tooltip }}
        </p>
      </div>

      <!-- Parent-Child Chunking — the mode decision comes first. When on,
           the backend (chunker.DeriveParentChildConfigs) ignores the
           single-level Chunk Size entirely, so the parent/child sliders
           must be what users see and tune right below the toggle. -->
      <div class="setting-row setting-row--toggle">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.chunking.parentChildLabel') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.chunking.parentChildDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-switch
            v-model="localEnableParentChild"
            @change="handleParentChildChange"
          />
        </div>
      </div>

      <!-- Parent Chunk Size -->
      <div v-if="localEnableParentChild" class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.chunking.parentChunkSizeLabel') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.chunking.parentChunkSizeDescription') }}</p>
        </div>
        <div class="setting-control">
          <div class="slider-container">
            <t-slider
              v-model="localParentChunkSize"
              :min="512"
              :max="8192"
              :step="64"
              :marks="embedded ? undefined : parentChunkSizeMarks"
              @change="handleParentChunkSizeChange"
              :style="sliderStyle"
            />
            <span class="value-display">{{ localParentChunkSize }} {{ $t('knowledgeEditor.chunking.characters') }}</span>
          </div>
        </div>
      </div>

      <!-- Child Chunk Size -->
      <div v-if="localEnableParentChild" class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.chunking.childChunkSizeLabel') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.chunking.childChunkSizeDescription') }}</p>
        </div>
        <div class="setting-control">
          <div class="slider-container">
            <t-slider
              v-model="localChildChunkSize"
              :min="64"
              :max="2048"
              :step="32"
              :marks="embedded ? undefined : childChunkSizeMarks"
              @change="handleChildChunkSizeChange"
              :style="sliderStyle"
            />
            <span class="value-display">{{ localChildChunkSize }} {{ $t('knowledgeEditor.chunking.characters') }}</span>
          </div>
        </div>
      </div>

      <!-- Child Chunk Overlap — the default checkbox owns the mode: checked
           keeps the backend-derived 20% of child size (slider disabled, but
           the displayed value live-tracks child-size changes); unchecking
           enables the slider with an explicit value, 0 allowed. -->
      <div v-if="localEnableParentChild" class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.chunking.childChunkOverlapLabel') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.chunking.childChunkOverlapDescription') }}</p>
          <t-checkbox
            v-model="childOverlapUseDefault"
            class="child-overlap-default"
            @change="handleChildOverlapDefaultChange"
          >
            {{ $t('knowledgeEditor.chunking.childOverlapUseDefault') }}
          </t-checkbox>
        </div>
        <div class="setting-control">
          <div class="slider-container">
            <t-slider
              v-model="localChildChunkOverlap"
              :min="0"
              :max="maxChildChunkOverlap"
              :step="1"
              :disabled="childOverlapUseDefault"
              @change="handleChildChunkOverlapChange"
              :style="sliderStyle"
            />
            <span class="value-display">{{ localChildChunkOverlap }} {{ $t('knowledgeEditor.chunking.characters') }}</span>
          </div>
        </div>
      </div>

      <!-- Chunk Size — single-level mode only. With parent-child chunking
           on, this value is never read by the splitter, so the row is
           hidden instead of inviting edits to a dead control. -->
      <div v-if="!localEnableParentChild" class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.chunking.sizeLabel') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.chunking.sizeDescription') }}</p>
        </div>
        <div class="setting-control">
          <div class="slider-container">
            <t-slider
              v-model="localChunkSize"
              :min="100"
              :max="4000"
              :step="50"
              :marks="embedded ? undefined : chunkSizeMarks"
              @change="handleChunkSizeChange"
              :style="sliderStyle"
            />
            <span class="value-display">{{ localChunkSize }} {{ $t('knowledgeEditor.chunking.characters') }}</span>
          </div>
        </div>
      </div>

      <!-- Chunk Overlap — in parent-child mode this only shapes parent
           boundaries (child overlap is derived as childSize/5), so the
           label/description switch to say exactly that. -->
      <div class="setting-row">
        <div class="setting-info">
          <label>{{ $t(overlapLabelKey) }}</label>
          <p class="desc">{{ $t(overlapDescriptionKey) }}</p>
          <p v-if="overlapTooHigh" class="warn">{{ $t('knowledgeEditor.chunking.overlapWarning') }}</p>
        </div>
        <div class="setting-control">
          <div class="slider-container">
            <t-slider
              v-model="localChunkOverlap"
              :min="0"
              :max="500"
              :step="20"
              :marks="embedded ? undefined : chunkOverlapMarks"
              @change="handleChunkOverlapChange"
              :style="sliderStyle"
            />
            <span class="value-display">{{ localChunkOverlap }} {{ $t('knowledgeEditor.chunking.characters') }}</span>
          </div>
        </div>
      </div>

      <!-- Separators -->
      <div class="setting-row setting-row--separators">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.chunking.separatorsLabel') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.chunking.separatorsDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-select
            v-model="localSeparators"
            :options="separatorOptions"
            multiple
            creatable
            filterable
            :placeholder="$t('knowledgeEditor.chunking.separatorsPlaceholder')"
            @change="handleSeparatorsChange"
            :style="selectStyle"
          />
        </div>
      </div>

      <!-- Advanced section toggle -->
      <button type="button" class="advanced-toggle" @click="advancedOpen = !advancedOpen">
        <chevron-right-icon class="toggle-arrow" :class="{ open: advancedOpen }" />
        <span>{{ $t('knowledgeEditor.chunking.advancedLabel') }}</span>
      </button>

      <div v-if="advancedOpen" class="advanced-section">
        <!-- Token Limit -->
        <div class="setting-row" :class="{ disabled: advancedDisabled }">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.chunking.tokenLimitLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.chunking.tokenLimitDescription') }}</p>
          </div>
          <div class="setting-control">
            <t-input-number
              v-model="localTokenLimit"
              :min="0"
              :max="8192"
              :step="64"
              :disabled="advancedDisabled"
              @change="handleTokenLimitChange"
              style="width: 200px;"
            />
          </div>
        </div>

        <!-- Languages -->
        <div class="setting-row" :class="{ disabled: advancedDisabled }">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.chunking.languagesLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.chunking.languagesDescription') }}</p>
          </div>
          <div class="setting-control">
            <t-select
              v-model="localLanguages"
              :options="languageOptions"
              multiple
              :disabled="advancedDisabled"
              :placeholder="$t('knowledgeEditor.chunking.languagesPlaceholder')"
              @change="handleLanguagesChange"
              :style="selectStyle"
            />
          </div>
        </div>
      </div>

    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRightIcon } from 'tdesign-icons-vue-next'
import KBChunkingDebug from './KBChunkingDebug.vue'

interface ParserEngineRule {
  file_types: string[]
  engine: string
  xlsx_first_row_as_header?: boolean
}

// Slider ranges defined in this file (min/max props on t-slider) mirror
// the validated bounds in the backend splitter:
//   ChunkSize:      100–4000  (default 512). 100 = too fragmented to be
//                   useful; 4000 = approaches the 7500-char absoluteMaxSize
//                   that the splitter hard-caps to anyway.
//   ChunkOverlap:   0–500     (default 80). Backend caps to ChunkSize/2
//                   when set higher than that.
//   ParentChunkSize: 512–8192 (default 4096 ≈ 1000 EN tokens).
//   ChildChunkSize:  64–2048  (default 384 ≈ 80 EN tokens, sweet spot for
//                   sentence-transformer / BGE embedders).
//   TokenLimit:      0–8192   (default 0 = off, char-based budget only).
//                   Set to 200 for MiniLM (256-tok limit), 400 for BGE/
//                   Cohere (512-tok), leave at 0 for OpenAI/Voyage/Jina-v3.
interface ChunkingConfig {
  chunkSize: number
  chunkOverlap: number
  separators: string[]
  parserEngineRules?: ParserEngineRule[]
  enableParentChild: boolean
  parentChunkSize: number
  childChunkSize: number
  /** undefined/null = auto (backend derives childChunkSize / 5); 0 disables. */
  childChunkOverlap?: number | null
  // Adaptive chunking strategy. Empty string = legacy / not set.
  strategy?: string
  // Cap chunk size in approx tokens. 0 = char-based budget only.
  tokenLimit?: number
  // Language hints for heuristic patterns (de/en/zh).
  languages?: string[]
}

interface Props {
  config: ChunkingConfig
  embedded?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  embedded: false,
})

const selectStyle = computed(() => (props.embedded ? { width: '100%' } : { width: '280px' }))
const sliderStyle = computed(() => (props.embedded ? { width: '100%' } : { width: '200px' }))

const chunkSizeMarks = { 100: '100', 1000: '1000', 2000: '2000', 4000: '4000' }
const chunkOverlapMarks = { 0: '0', 250: '250', 500: '500' }
const parentChunkSizeMarks = { 512: '512', 2048: '2048', 4096: '4096', 8192: '8192' }
const childChunkSizeMarks = { 64: '64', 384: '384', 1024: '1024', 2048: '2048' }

// Child overlap default/custom model. Mirrors the backend: a nil
// child_chunk_overlap derives childSize/5 (chunker.DeriveParentChildConfigs),
// so the checked "use default" state must keep tracking child size changes
// instead of freezing the derived number at first render. The splitter
// additionally caps any overlap at childSize/2 (ensureDefaults); the 500
// ceiling matches the single-level overlap slider.
function derivedChildOverlap(childSize: number): number {
  return Math.floor(childSize / 5)
}
function maxChildOverlapFor(childSize: number): number {
  return Math.min(500, Math.floor(childSize / 2))
}
function clampChildOverlap(childSize: number, overlap: number): number {
  return Math.max(0, Math.min(overlap, maxChildOverlapFor(childSize)))
}

const emit = defineEmits<{
  'update:config': [value: ChunkingConfig]
}>()

const { t } = useI18n()

const localChunkSize = ref(props.config.chunkSize)
const localChunkOverlap = ref(props.config.chunkOverlap)
const localSeparators = ref([...props.config.separators])
const localEnableParentChild = ref(props.config.enableParentChild ?? false)
const localParentChunkSize = ref(props.config.parentChunkSize || 4096)
const localChildChunkSize = ref(props.config.childChunkSize || 384)
const childOverlapUseDefault = ref(props.config.childChunkOverlap == null)
const localChildChunkOverlap = ref(clampChildOverlap(
  localChildChunkSize.value,
  props.config.childChunkOverlap ?? derivedChildOverlap(localChildChunkSize.value)
))
const localStrategy = ref(props.config.strategy ?? '')
const localTokenLimit = ref(props.config.tokenLimit ?? 0)
const localLanguages = ref<string[]>([...(props.config.languages ?? [])])
const advancedOpen = ref(false)

const strategyOptions = computed(() => [
  {
    label: t('knowledgeEditor.chunking.strategies.auto.label'),
    value: 'auto',
    tooltip: t('knowledgeEditor.chunking.strategies.auto.tooltip')
  },
  {
    label: t('knowledgeEditor.chunking.strategies.heading.label'),
    value: 'heading',
    tooltip: t('knowledgeEditor.chunking.strategies.heading.tooltip')
  },
  {
    label: t('knowledgeEditor.chunking.strategies.heuristic.label'),
    value: 'heuristic',
    tooltip: t('knowledgeEditor.chunking.strategies.heuristic.tooltip')
  },
  {
    label: t('knowledgeEditor.chunking.strategies.legacy.label'),
    value: 'legacy',
    tooltip: t('knowledgeEditor.chunking.strategies.legacy.tooltip')
  }
])

const currentStrategyInfo = computed(() => {
  if (!localStrategy.value) {
    return null
  }
  return strategyOptions.value.find(o => o.value === localStrategy.value) ?? null
})

const advancedDisabled = computed(() => localStrategy.value === 'legacy')

const maxChildChunkOverlap = computed(() => maxChildOverlapFor(localChildChunkSize.value))

// Parent-child mode relabels the overlap row: the configured overlap is
// reused by the parent splitter, while child overlap is derived by the
// backend as childSize/5 (see chunker.DeriveParentChildConfigs). The
// single-level wording would mislead users into thinking it applies to
// the embedded (child) chunks.
const overlapLabelKey = computed(() =>
  localEnableParentChild.value
    ? 'knowledgeEditor.chunking.parentOverlapLabel'
    : 'knowledgeEditor.chunking.overlapLabel'
)
const overlapDescriptionKey = computed(() =>
  localEnableParentChild.value
    ? 'knowledgeEditor.chunking.parentOverlapDescription'
    : 'knowledgeEditor.chunking.overlapDescription'
)

// Warn against the size the overlap actually applies to: parent chunks in
// parent-child mode, single-level chunks otherwise.
const overlapTooHigh = computed(() => {
  const effectiveSize = localEnableParentChild.value
    ? localParentChunkSize.value
    : localChunkSize.value
  return localChunkOverlap.value > 0 && localChunkOverlap.value >= effectiveSize / 2
})

// Live config snapshot for the debug panel — uses current local form values
// so the panel reflects edits immediately without waiting for save.
const debugConfig = computed(() => ({
  chunkSize: localChunkSize.value,
  chunkOverlap: localChunkOverlap.value,
  separators: localSeparators.value,
  enableParentChild: localEnableParentChild.value,
  parentChunkSize: localParentChunkSize.value,
  childChunkSize: localChildChunkSize.value,
  // The default sends undefined so the preview exercises the same backend
  // derivation (childSize/5) that ingestion will use.
  childChunkOverlap: childOverlapUseDefault.value ? undefined : localChildChunkOverlap.value,
  strategy: localStrategy.value,
  tokenLimit: localTokenLimit.value,
  languages: localLanguages.value
}))

const languageOptions = computed(() => [
  { label: t('knowledgeEditor.chunking.languageOptions.de'), value: 'de' },
  { label: t('knowledgeEditor.chunking.languageOptions.en'), value: 'en' },
  { label: t('knowledgeEditor.chunking.languageOptions.zh'), value: 'zh' }
])

const separatorOptions = computed(() => [
  { label: t('knowledgeEditor.chunking.separators.doubleNewline'), value: '\n\n' },
  { label: t('knowledgeEditor.chunking.separators.singleNewline'), value: '\n' },
  { label: t('knowledgeEditor.chunking.separators.periodCn'), value: '。' },
  { label: t('knowledgeEditor.chunking.separators.exclamationCn'), value: '！' },
  { label: t('knowledgeEditor.chunking.separators.questionCn'), value: '？' },
  { label: t('knowledgeEditor.chunking.separators.semicolonCn'), value: '；' },
  { label: t('knowledgeEditor.chunking.separators.semicolonEn'), value: ';' },
  { label: t('knowledgeEditor.chunking.separators.space'), value: ' ' }
])

watch(() => props.config, (newConfig) => {
  localChunkSize.value = newConfig.chunkSize
  localChunkOverlap.value = newConfig.chunkOverlap
  localSeparators.value = [...newConfig.separators]
  localEnableParentChild.value = newConfig.enableParentChild ?? false
  localParentChunkSize.value = newConfig.parentChunkSize || 4096
  localChildChunkSize.value = newConfig.childChunkSize || 384
  childOverlapUseDefault.value = newConfig.childChunkOverlap == null
  localChildChunkOverlap.value = clampChildOverlap(
    localChildChunkSize.value,
    newConfig.childChunkOverlap ?? derivedChildOverlap(localChildChunkSize.value)
  )
  localStrategy.value = newConfig.strategy ?? ''
  localTokenLimit.value = newConfig.tokenLimit ?? 0
  localLanguages.value = [...(newConfig.languages ?? [])]
}, { deep: true })

const handleChunkSizeChange = () => { emitUpdate() }
const handleChunkOverlapChange = () => { emitUpdate() }
const handleSeparatorsChange = () => { emitUpdate() }
const handleParentChildChange = () => { emitUpdate() }
const handleParentChunkSizeChange = () => { emitUpdate() }
const handleChildChunkSizeChange = () => {
  // The default overlap follows the new child size; a custom overlap keeps
  // its value and is only re-clamped to the new ceiling.
  localChildChunkOverlap.value = childOverlapUseDefault.value
    ? derivedChildOverlap(localChildChunkSize.value)
    : clampChildOverlap(localChildChunkSize.value, localChildChunkOverlap.value)
  emitUpdate()
}
const handleChildOverlapDefaultChange = (checked: boolean) => {
  if (checked) {
    // Back to the derived default; the emitted config drops the explicit value.
    localChildChunkOverlap.value = derivedChildOverlap(localChildChunkSize.value)
  }
  // Unchecking keeps the displayed derived value as the custom starting point.
  emitUpdate()
}
const handleChildChunkOverlapChange = () => { emitUpdate() }
const handleStrategyChange = () => { emitUpdate() }
const handleTokenLimitChange = () => { emitUpdate() }
const handleLanguagesChange = () => { emitUpdate() }

const emitUpdate = () => {
  // Spread arrays so the parent gets its own copy. Mutating the emitted
  // arrays from outside must not leak back into our reactive state and
  // cause two-way ref drift between the form and the editor model.
  emit('update:config', {
    chunkSize: localChunkSize.value,
    chunkOverlap: localChunkOverlap.value,
    separators: [...localSeparators.value],
    parserEngineRules: props.config.parserEngineRules,
    enableParentChild: localEnableParentChild.value,
    parentChunkSize: localParentChunkSize.value,
    childChunkSize: localChildChunkSize.value,
    // The default emits undefined so the stored config keeps the
    // backend-derived childSize/5 semantics instead of freezing today's number.
    childChunkOverlap: childOverlapUseDefault.value ? undefined : localChildChunkOverlap.value,
    strategy: localStrategy.value,
    tokenLimit: localTokenLimit.value,
    languages: [...localLanguages.value]
  })
}
</script>

<style lang="less" scoped>
.kb-chunking-settings {
  width: 100%;
}

.section-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  // Stick to the top of the scrollable section so the section title remains
  // visible while the user scrolls through a long form. Negative top and
  // matching negative margins compensate for content-wrapper's padding
  // (24px 32px) so the sticky band visually spans the full width when stuck.
  position: sticky;
  top: -24px;
  z-index: 5;
  background: var(--td-bg-color-container);
  padding: 24px 32px 12px 32px;
  margin: -24px -32px 16px -32px;
  border-bottom: 1px solid var(--td-component-stroke);

  .section-header-text {
    flex: 1;
    min-width: 0;
  }

  h2 {
    font-size: var(--app-text-3xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
    margin: 0 0 6px 0;
  }

  .section-description {
    font-size: var(--app-text-base);
    color: var(--td-text-color-secondary);
    margin: 0;
    line-height: 1.5;
  }
}

.settings-group {
  display: flex;
  flex-direction: column;
  gap: 0;
}

.setting-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  padding: 16px 0;
  border-bottom: 1px solid var(--td-component-stroke);

  &:last-child {
    border-bottom: none;
  }

  &.disabled {
    opacity: 0.5;
  }
}

.strategy-info-panel {
  margin: 0 0 16px 0;
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 10px 14px;
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-md);
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
  line-height: 1.5;

  .strategy-info-icon {
    flex-shrink: 0;
    margin-top: 3px;
    font-size: var(--app-text-base);
    color: var(--td-brand-color);
  }

  p {
    flex: 1;
    min-width: 0;
    margin: 0;
    word-break: break-word;
  }

  strong {
    color: var(--td-text-color-primary);
  }
}

.setting-info {
  flex: 0 0 40%;
  max-width: 40%;
  padding-right: 24px;

  label {
    font-size: var(--app-text-lg);
    font-weight: 500;
    color: var(--td-text-color-primary);
    display: block;
    margin-bottom: 4px;
  }

  .desc {
    font-size: var(--app-text-md);
    color: var(--td-text-color-secondary);
    margin: 0;
    line-height: 1.5;
  }

  .warn {
    font-size: var(--app-text-sm);
    color: var(--td-warning-color);
    margin: 4px 0 0 0;
    line-height: 1.4;
  }
}

.setting-control {
  flex: 0 0 55%;
  max-width: 55%;
  display: flex;
  justify-content: flex-end;
  align-items: center;
}

// Strategy row stacks the picker above the test trigger so the action has
// room to breathe without competing with the select for horizontal space.
// Both children stay right-aligned under the section's right column.
.strategy-control {
  flex-direction: column;
  align-items: flex-end;
  gap: 6px;
}

.slider-container {
  display: flex;
  align-items: center;
  gap: 16px;
  width: 100%;
  justify-content: flex-end;
}

.value-display {
  font-size: var(--app-text-base);
  color: var(--td-text-color-primary);
  font-weight: 500;
  min-width: 80px;
  text-align: right;
}

// The "use default" checkbox sits under the description in the info column;
// while checked, the slider on the right is disabled but keeps showing the
// derived value.
.child-overlap-default {
  display: flex;
  margin-top: 8px;
}

.advanced-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 16px 0 8px 0;
  margin: 0;
  background: transparent;
  border: none;
  cursor: pointer;
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--td-text-color-secondary);
  user-select: none;

  &:hover {
    color: var(--td-text-color-primary);
  }

  &:focus-visible {
    outline: 2px solid var(--td-brand-color-focus);
    outline-offset: 2px;
    border-radius: var(--app-radius-xs);
  }
}

.toggle-arrow {
  font-size: var(--app-text-xl);
  transition: transform var(--app-motion-fast) ease;

  &.open {
    transform: rotate(90deg);
  }
}

.advanced-section {
  // Visually grouped via the toggle above; avoid a left rule that hugs the
  // panel edge and looks detached from the rest of the form.
  margin-top: 4px;
}

.kb-chunking-settings--embedded {
  .setting-row {
    flex-direction: column;
    align-items: stretch;
    gap: 10px;
    padding: 14px 0;
  }

  .setting-row--toggle {
    flex-direction: row;
    align-items: center;
    gap: 16px;

    .setting-info {
      flex: 1;
      min-width: 0;
    }

    .setting-control {
      flex: none;
      width: auto;
      justify-content: flex-end;
    }
  }

  .setting-row--separators {
    padding-bottom: 18px;
  }

  .setting-info {
    flex: none;
    max-width: none;
    padding-right: 0;

    label {
      font-size: var(--app-text-base);
    }

    .desc {
      font-size: var(--app-text-sm);
    }
  }

  .setting-control {
    flex: none;
    max-width: none;
    justify-content: flex-start;
    align-items: stretch;
    width: 100%;
  }

  .strategy-control {
    flex-direction: column;
    align-items: stretch;
    width: 100%;
  }

  .strategy-info-panel {
    margin: -4px 0 10px;
    padding: 8px 12px;
    font-size: var(--app-text-sm);
  }

  .slider-container {
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
    width: 100%;
    justify-content: flex-start;
  }

  .value-display {
    order: -1;
    text-align: left;
    min-width: 0;
  }

  :deep(.t-slider) {
    padding-bottom: 0;
  }

  :deep(.t-select__wrap) {
    max-width: 100%;
  }

  :deep(.t-tag) {
    max-width: 100%;
  }

  .advanced-toggle {
    padding-top: 10px;
  }

  .advanced-section .setting-row {
    padding: 14px 0;
  }
}
</style>
