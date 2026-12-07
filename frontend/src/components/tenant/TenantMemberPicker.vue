<template>
  <div class="tenant-member-picker" data-testid="tenant-member-picker">
    <t-input
      v-model="keyword"
      class="tenant-member-picker__search"
      size="medium"
      clearable
      :placeholder="$t('tenantMember.picker.searchPlaceholder')"
      :aria-label="$t('tenantMember.picker.searchPlaceholder')"
      data-testid="picker-search"
    >
      <template #prefix-icon><t-icon name="search" /></template>
    </t-input>

    <div
      class="tenant-member-picker__list"
      role="listbox"
      aria-multiselectable="true"
      :aria-label="$t('tenantMember.picker.listLabel')"
      :aria-busy="loading"
      data-testid="picker-list"
    >
      <div v-if="loading && !candidates.length" class="tenant-member-picker__state">
        <t-loading size="small" :text="$t('tenantMember.picker.loading')" />
      </div>
      <div v-else-if="error" class="tenant-member-picker__state tenant-member-picker__state--error">
        <span>{{ error }}</span>
        <t-button size="small" variant="outline" @click="load">{{ $t('tenantMember.retry') }}</t-button>
      </div>
      <div v-else-if="!candidates.length" class="tenant-member-picker__state" data-testid="picker-empty">
        {{
          appliedKeyword
            ? $t('tenantMember.picker.emptySearch', { q: appliedKeyword })
            : $t('tenantMember.picker.empty')
        }}
      </div>
      <template v-else>
        <div
          v-for="c in candidates"
          :key="c.user_id"
          class="tenant-member-picker__row"
          :class="{
            'tenant-member-picker__row--disabled': isPending(c),
            'tenant-member-picker__row--selected': isSelected(c.user_id),
          }"
          role="option"
          :aria-selected="isSelected(c.user_id)"
          :aria-disabled="isPending(c)"
          :data-testid="`picker-row-${c.user_id}`"
          @click="toggle(c)"
        >
          <t-checkbox
            :checked="isSelected(c.user_id)"
            :disabled="isPending(c)"
            @click.stop
            @change="toggle(c)"
          />
          <span class="tenant-member-picker__identity">
            <span class="tenant-member-picker__name">
              {{ displayName(c) }}
              <span v-if="c.company_name && c.company_name !== c.name" class="tenant-member-picker__muted">
                {{ c.company_name }}
              </span>
            </span>
            <span class="tenant-member-picker__meta">
              <span>{{ $t('tenantMember.picker.account', { name: c.username }) }}</span>
              <span v-if="c.employee_no">{{ $t('tenantMember.picker.employeeNo', { no: c.employee_no }) }}</span>
              <span v-if="c.department">{{ c.department }}</span>
            </span>
            <span class="tenant-member-picker__meta tenant-member-picker__email">{{ c.email }}</span>
          </span>
          <t-tag
            v-if="isPending(c)"
            size="small"
            theme="warning"
            variant="light"
            :title="$t('tenantMember.picker.pendingHint')"
          >
            {{ $t('tenantInvitation.status.pending') }}
          </t-tag>
        </div>
      </template>
    </div>

    <t-pagination
      v-if="total > pageSize"
      class="tenant-member-picker__pagination"
      size="small"
      :total="total"
      :current="page"
      :page-size="pageSize"
      :show-page-size="false"
      :show-jumper="false"
      :show-previous-and-next-btn="true"
      data-testid="picker-pagination"
      @current-change="onPageChange"
    />

    <div class="tenant-member-picker__selected" data-testid="picker-selected">
      <div class="tenant-member-picker__selected-head">
        <span data-testid="picker-selected-count">
          {{ $t('tenantMember.picker.selectedCount', { count: modelValue.length }) }}
        </span>
        <t-button v-if="modelValue.length" size="small" variant="text" theme="default" @click="clearAll">
          {{ $t('tenantMember.picker.clearAll') }}
        </t-button>
      </div>
      <div v-if="modelValue.length" class="tenant-member-picker__chips">
        <t-tag
          v-for="c in modelValue"
          :key="c.user_id"
          size="small"
          closable
          variant="light"
          :data-testid="`picker-chip-${c.user_id}`"
          @close="remove(c.user_id)"
        >
          {{ displayName(c) }}
        </t-tag>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  listInvitationCandidates,
  type InvitationCandidate,
} from '@/api/tenant/invitations'

const props = withDefaults(
  defineProps<{
    tenantId: number
    modelValue: InvitationCandidate[]
    pageSize?: number
    debounceMs?: number
  }>(),
  { pageSize: 8, debounceMs: 300 },
)
const emit = defineEmits<{
  (e: 'update:modelValue', value: InvitationCandidate[]): void
}>()

const { t } = useI18n()

const keyword = ref('')
/** Keyword already applied to the server query (debounced). */
const appliedKeyword = ref('')
const page = ref(1)
const total = ref(0)
const candidates = ref<InvitationCandidate[]>([])
const loading = ref(false)
const error = ref('')
let debounceTimer: ReturnType<typeof setTimeout> | undefined
let requestSeq = 0

function displayName(c: InvitationCandidate): string {
  return c.name?.trim() || c.username
}
function isPending(c: InvitationCandidate): boolean {
  return c.status === 'pending'
}
function isSelected(userId: string): boolean {
  return props.modelValue.some((c) => c.user_id === userId)
}

function toggle(c: InvitationCandidate) {
  if (isPending(c)) return
  if (isSelected(c.user_id)) {
    remove(c.user_id)
  } else {
    emit('update:modelValue', [...props.modelValue, c])
  }
}
function remove(userId: string) {
  emit('update:modelValue', props.modelValue.filter((c) => c.user_id !== userId))
}
function clearAll() {
  emit('update:modelValue', [])
}

async function load() {
  if (!props.tenantId) {
    candidates.value = []
    total.value = 0
    return
  }
  const seq = ++requestSeq
  loading.value = true
  error.value = ''
  try {
    const resp = await listInvitationCandidates(props.tenantId, {
      q: appliedKeyword.value,
      page: page.value,
      page_size: props.pageSize,
    })
    // Ignore stale responses (fast typing / page flipping).
    if (seq !== requestSeq) return
    if (!resp.success || !resp.data) {
      error.value = resp.message || t('tenantMember.picker.loadFailed')
      candidates.value = []
      total.value = 0
      return
    }
    candidates.value = resp.data.candidates ?? []
    total.value = resp.data.total ?? 0
  } catch (err: any) {
    if (seq !== requestSeq) return
    error.value = err?.message || t('tenantMember.picker.loadFailed')
    candidates.value = []
    total.value = 0
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

function onPageChange(next: number) {
  page.value = next
  load()
}

watch(keyword, (value) => {
  if (debounceTimer) clearTimeout(debounceTimer)
  debounceTimer = setTimeout(() => {
    const next = (value ?? '').trim()
    if (next === appliedKeyword.value) return
    appliedKeyword.value = next
    page.value = 1
    load()
  }, props.debounceMs)
})

watch(
  () => props.tenantId,
  (id, prev) => {
    if (!id || id === prev) return
    page.value = 1
    load()
  },
)

// Opening the picker lists everyone (empty keyword) — no typing required.
onMounted(load)
onBeforeUnmount(() => {
  if (debounceTimer) clearTimeout(debounceTimer)
  requestSeq++
})

defineExpose({ reload: load })
</script>

<style scoped lang="less">
.tenant-member-picker {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 100%;
}

.tenant-member-picker__list {
  min-height: 120px;
  max-height: min(240px, 34vh);
  overflow-y: auto;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--td-radius-default);
  background: var(--td-bg-color-container);
}

.tenant-member-picker__state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  min-height: 160px;
  padding: 16px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  text-align: center;

  &--error {
    color: var(--td-error-color);
  }
}

.tenant-member-picker__row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  cursor: pointer;
  border-bottom: 1px solid var(--td-component-stroke);

  &:last-child {
    border-bottom: none;
  }

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &--selected {
    background: var(--td-brand-color-light);
  }

  &--disabled {
    cursor: not-allowed;
    opacity: 0.6;
  }
}

.tenant-member-picker__identity {
  display: flex;
  flex: 1;
  min-width: 0;
  flex-direction: column;
  gap: 2px;
}

.tenant-member-picker__name {
  color: var(--td-text-color-primary);
  font-size: var(--app-text-base);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tenant-member-picker__muted {
  margin-left: 6px;
  color: var(--td-text-color-secondary);
  font-weight: 400;
}

.tenant-member-picker__meta {
  display: flex;
  gap: 10px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tenant-member-picker__email {
  display: block;
}

.tenant-member-picker__pagination {
  align-self: flex-end;
}

.tenant-member-picker__selected {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.tenant-member-picker__selected-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.tenant-member-picker__chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 72px;
  overflow-y: auto;
}
</style>
