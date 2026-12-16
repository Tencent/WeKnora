<template>
  <t-dialog
    :visible="visible"
    :header="t('knowledgeEditor.members.add.button')"
    width="560px"
    :footer="false"
    :close-btn="!submitting"
    :close-on-overlay-click="false"
    destroy-on-close
    class="kb-add-member-dialog"
    @close="handleRequestClose"
  >
    <div class="kb-add-member">
      <t-input
        v-model="searchQuery"
        class="kb-add-member-search"
        size="small"
        clearable
        :disabled="submitting"
        :placeholder="t('knowledgeEditor.members.searchPlaceholder')"
        :aria-label="t('knowledgeEditor.members.searchPlaceholder')"
      >
        <template #prefix-icon>
          <t-icon name="search" />
        </template>
      </t-input>

      <!-- Candidate list (tenant members, server-side search + load more) -->
      <div class="kb-add-member-list" :aria-busy="candidatesLoading ? 'true' : 'false'">
        <div v-if="candidatesLoading && !candidates.length" class="kb-add-member-loading">
          <div v-for="row in SKELETON_ROWS" :key="row" class="kb-add-member-skeleton">
            <t-skeleton animation="gradient" :row-col="SKELETON_ROW_COLS" />
          </div>
        </div>

        <div v-else-if="candidatesPhase === 'error'" class="kb-add-member-error">
          <t-alert theme="error" :message="candidatesError">
            <template #operation>
              <t-button size="small" variant="outline" @click="retryCandidates">
                {{ t('knowledgeEditor.members.retry') }}
              </t-button>
            </template>
          </t-alert>
        </div>

        <t-empty
          v-else-if="!candidates.length"
          class="kb-add-member-empty"
          :description="emptyDescription"
        />

        <ul v-else class="kb-add-member-candidates">
          <li
            v-for="candidate in candidates"
            :key="candidate.user_id"
            class="kb-add-member-candidate"
            :data-candidate-id="candidate.user_id"
          >
            <t-checkbox
              :checked="selectedIds.has(candidate.user_id)"
              :disabled="candidateDisabled(candidate)"
              class="kb-add-member-checkbox"
              @change="() => toggleCandidate(candidate)"
            >
              <span class="kb-add-member-identity">
                <span class="kb-add-member-name">{{ candidateName(candidate) }}</span>
                <span v-if="candidate.email" class="kb-add-member-email">{{ candidate.email }}</span>
              </span>
              <span class="kb-add-member-role">
                {{ t(`tenantMember.role.${candidate.role}`) }}
              </span>
              <span v-if="candidateDisabled(candidate)" class="kb-add-member-disabled">
                {{ disabledReason(candidate) }}
              </span>
            </t-checkbox>
          </li>
        </ul>

        <div v-if="showLoadMore" class="kb-add-member-more">
          <t-button
            variant="text"
            size="small"
            :loading="loadMoreLoading"
            :disabled="submitting"
            @click="loadMore"
          >
            {{ t('common.loadMore') }}
          </t-button>
        </div>
      </div>

      <!-- Partial-failure summary: stays open so the user can retry the rest. -->
      <t-alert
        v-if="failureSummary"
        theme="warning"
        class="kb-add-member-summary"
        :message="failureSummary"
      />

      <div class="kb-add-member-footer">
        <span class="kb-add-member-selection">
          {{ t('knowledgeEditor.members.count', { count: selectedCandidates.length }) }}
        </span>
        <t-select
          v-model="selectedRole"
          class="kb-add-member-role-select"
          size="small"
          :options="roleOptions"
          :disabled="submitting || !selectedCandidates.length"
          :aria-label="t('knowledgeEditor.members.columns.role')"
        />
        <span class="kb-add-member-hint">{{ t('knowledgeEditor.members.add.roleHint') }}</span>
        <t-button variant="outline" size="small" :disabled="submitting" @click="handleRequestClose">
          {{ t('common.cancel') }}
        </t-button>
        <t-button
          theme="primary"
          size="small"
          data-kb-add-member-action="confirm"
          :loading="submitting"
          :disabled="!canSubmit"
          @click="handleSubmit"
        >
          {{ t('knowledgeEditor.members.add.confirm') }}
        </t-button>
      </div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  addKBMember,
  kbMemberErrorReason,
  type KBMemberErrorToken,
  type KBMemberRole,
} from '@/api/knowledge-base/members'
import {
  listCurrentWorkspaceMembers,
  type TenantMember,
  type TenantRole,
} from '@/api/tenant/members'
import {
  isTenantOwnerOrAdmin,
  kbRoleLabelKey,
  roleOptionsForSelection,
} from '@/utils/kbMemberRole'

// Add-members dialog (KB ACL v2, frontend PR-F3 / design v2 §2.6/§4.1 N4).
//
// Candidate source: `GET /tenants/current/members` (server-side search + load
// more, no pagination chrome). There is NO member-id pre-fetch (design C1): an
// already-added candidate can be selected and the server collapses it into a
// `skipped` count via 409 `member_exists`.
//
// Everything is pessimistic: the panel reloads only after the dialog reports an
// `added` result. Submissions are serial (one POST at a time) so a 409 in the
// middle never re-orders the skipped/failed summary.

interface Props {
  visible: boolean
  kbId: string
  kbCreatorId?: string
  currentUserId?: string
  defaultRole?: KBMemberRole
}

const props = withDefaults(defineProps<Props>(), {
  kbCreatorId: '',
  currentUserId: '',
  defaultRole: 'viewer',
})

type AddFailureReason =
  | 'memberExists'
  | 'creatorProtected'
  | 'forbidden'
  | 'roleCap'
  | 'userNotFound'
  | 'network'
  | 'unknown'

interface AddMemberFailure {
  user_id: string
  username?: string
  reason: AddFailureReason
}

interface AddMembersResult {
  added: number
  skipped: number
  failed: AddMemberFailure[]
}

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'added', result: AddMembersResult): void
}>()

const { t } = useI18n()

const SEARCH_DEBOUNCE_MS = 300
const CANDIDATE_PAGE_SIZE = 50
const SKELETON_ROWS = 3
const SKELETON_ROW_COLS = [
  { width: '16px', height: '16px', className: 'kb-add-member-skeleton-box' },
  { width: '45%', height: '16px' },
  { width: '20%', height: '16px' },
]

type CandidatesPhase = 'idle' | 'loading' | 'ready' | 'empty' | 'error'

const candidates = ref<TenantMember[]>([])
const candidatesPhase = ref<CandidatesPhase>('idle')
const candidatesLoading = ref(false)
const candidatesError = ref('')
const page = ref(1)
const total = ref(0)
const searchQuery = ref('')
const appliedQuery = ref('')
/** Selected candidates survive paging / searching (map keeps the row data). */
const selected = ref(new Map<string, TenantMember>())
const selectedRole = ref<KBMemberRole>(props.defaultRole)
const loadMoreLoading = ref(false)
const submitting = ref(false)
const failureSummary = ref('')

let searchTimer: number | undefined
let requestSeq = 0
let disposed = false

const selectedCandidates = computed(() => [...selected.value.values()])
const selectedIds = computed(() => new Set(selected.value.keys()))
const roleOptions = computed(() =>
  roleOptionsForSelection(selectedCandidates.value.map(member => ({ tenant_role: member.role })))
    .map(role => ({ value: role, label: t(kbRoleLabelKey(role)) })),
)
const canSubmit = computed(() => !submitting.value && selectedCandidates.value.length > 0)
const showLoadMore = computed(
  () =>
    candidatesPhase.value !== 'error' &&
    candidates.value.length > 0 &&
    candidates.value.length < total.value,
)
const emptyDescription = computed(() =>
  appliedQuery.value
    ? t('knowledgeEditor.members.emptySearch', { q: appliedQuery.value })
    : t('knowledgeEditor.members.add.noCandidates'),
)

function candidateName(candidate: TenantMember): string {
  const username = candidate.username?.trim()
  return username || candidate.email || candidate.user_id
}

/**
 * Locally decidable disable rules (design v2 §2.6-4): creator, self, inactive
 * accounts and space admins. Already-added members are NOT pre-disabled (C1).
 */
function candidateDisabled(candidate: TenantMember): boolean {
  return Boolean(disabledReason(candidate))
}

function disabledReason(candidate: TenantMember): string {
  if (props.kbCreatorId && candidate.user_id === props.kbCreatorId) {
    return t('knowledgeEditor.members.add.creator')
  }
  if (props.currentUserId && candidate.user_id === props.currentUserId) {
    return t('knowledgeEditor.members.add.self')
  }
  if (candidate.status !== 'active') {
    return t('knowledgeEditor.members.add.notActive')
  }
  if (isTenantOwnerOrAdmin(candidate.role)) {
    // No dedicated copy in the v2 key set; reuse the space-admin tag wording.
    return t('knowledgeEditor.members.tenantAdminTag')
  }
  return ''
}

function toggleCandidate(candidate: TenantMember): void {
  if (candidateDisabled(candidate) || submitting.value) return
  const next = new Map(selected.value)
  if (next.has(candidate.user_id)) next.delete(candidate.user_id)
  else next.set(candidate.user_id, candidate)
  selected.value = next
}

/** Keep the selected role inside the intersection of the selected caps. */
function syncSelectedRole(): void {
  const allowed = roleOptions.value.map(option => option.value)
  if (allowed.length === 0) return
  if (!allowed.includes(selectedRole.value)) selectedRole.value = allowed[0]
}

watch(selectedCandidates, syncSelectedRole)

function cancelSearchDebounce(): void {
  window.clearTimeout(searchTimer)
  searchTimer = undefined
}

function invalidateRequest(): void {
  requestSeq += 1
  cancelSearchDebounce()
}

function resetState(): void {
  invalidateRequest()
  candidates.value = []
  candidatesPhase.value = 'idle'
  candidatesLoading.value = false
  candidatesError.value = ''
  page.value = 1
  total.value = 0
  searchQuery.value = ''
  appliedQuery.value = ''
  selected.value = new Map()
  selectedRole.value = props.defaultRole
  loadMoreLoading.value = false
  submitting.value = false
  failureSummary.value = ''
}

async function loadCandidates(options: { append?: boolean; query?: string } = {}): Promise<void> {
  if (disposed || !props.kbId) return
  const append = Boolean(options.append)
  const query = (options.query ?? appliedQuery.value).trim()
  appliedQuery.value = query
  if (!append) page.value = 1
  const requestId = ++requestSeq
  if (append) loadMoreLoading.value = true
  else candidatesLoading.value = true
  candidatesError.value = ''
  if (!append) candidatesPhase.value = 'loading'
  try {
    const response = await listCurrentWorkspaceMembers({
      page: page.value,
      page_size: CANDIDATE_PAGE_SIZE,
      ...(query ? { q: query } : {}),
    })
    if (disposed || requestId !== requestSeq) return
    if (!response?.success || !response.data) {
      candidatesError.value = response?.message || t('knowledgeEditor.members.loadFailed')
      candidatesPhase.value = 'error'
      return
    }
    const rows = Array.isArray(response.data.members) ? response.data.members : []
    candidates.value = append ? [...candidates.value, ...rows] : rows
    total.value = Number.isFinite(response.data.total) ? Math.max(0, response.data.total) : 0
    candidatesPhase.value = candidates.value.length > 0 ? 'ready' : 'empty'
  } catch (err: unknown) {
    if (disposed || requestId !== requestSeq) return
    candidatesError.value = t('knowledgeEditor.members.loadFailed')
    candidatesPhase.value = 'error'
  } finally {
    if (!disposed && requestId === requestSeq) {
      candidatesLoading.value = false
      loadMoreLoading.value = false
    }
  }
}

function retryCandidates(): void {
  void loadCandidates()
}

function loadMore(): void {
  if (loadMoreLoading.value || submitting.value || !showLoadMore.value) return
  page.value += 1
  void loadCandidates({ append: true })
}

function handleRequestClose(): void {
  // Never close mid-submit: the requests are serial and the summary must land.
  if (submitting.value) return
  emit('update:visible', false)
}

/** Semantic token -> dialog-local failure reason (design v2 §5.3). */
function toFailureReason(token: KBMemberErrorToken): AddFailureReason {
  switch (token) {
    case 'memberExists':
      return 'memberExists'
    case 'creatorProtected':
      return 'creatorProtected'
    case 'forbidden':
    case 'copyRequiresOwner':
      return 'forbidden'
    case 'roleCap':
    case 'invalid':
      return 'roleCap'
    case 'userNotFound':
      return 'userNotFound'
    case 'network':
      return 'network'
    default:
      return 'unknown'
  }
}

async function handleSubmit(): Promise<void> {
  if (submitting.value) return
  if (selectedCandidates.value.length === 0) {
    MessagePlugin.warning(t('knowledgeEditor.members.add.selectRequired'))
    return
  }
  submitting.value = true
  failureSummary.value = ''
  const added: string[] = []
  const skipped: string[] = []
  const failed: AddMemberFailure[] = []
  try {
    // Serial submission: no fan-out, deterministic summary even with 409s.
    for (const candidate of selectedCandidates.value) {
      try {
        const response = await addKBMember(props.kbId, {
          user_id: candidate.user_id,
          role: selectedRole.value,
        })
        if (!response?.success) throw { message: response?.message }
        added.push(candidate.user_id)
      } catch (err: unknown) {
        if (disposed) return
        const token = kbMemberErrorReason(err)
        if (token === 'memberExists') {
          skipped.push(candidate.user_id)
          continue
        }
        failed.push({
          user_id: candidate.user_id,
          ...(candidate.username ? { username: candidate.username } : {}),
          reason: toFailureReason(token),
        })
      }
    }
  } finally {
    submitting.value = false
  }
  if (disposed) return

  const result: AddMembersResult = { added: added.length, skipped: skipped.length, failed }
  emit('added', result)

  if (failed.length > 0) {
    // Keep the dialog open; the selection shrinks to the failed candidates.
    failureSummary.value = t('knowledgeEditor.members.add.partial', {
      added: added.length,
      skipped: skipped.length,
      failed: failed.length,
    })
    const failedIds = new Set(failed.map(failure => failure.user_id))
    const next = new Map<string, TenantMember>()
    for (const candidate of selectedCandidates.value) {
      if (failedIds.has(candidate.user_id)) next.set(candidate.user_id, candidate)
    }
    selected.value = next
    MessagePlugin.warning(failureSummary.value)
    return
  }

  if (skipped.length > 0) {
    MessagePlugin.info(t('knowledgeEditor.members.add.skippedToast', { count: skipped.length }))
  }
  if (added.length > 0) {
    MessagePlugin.success(t('knowledgeEditor.members.add.success', { count: added.length }))
  }
  emit('update:visible', false)
}

watch(
  () => props.visible,
  (visible) => {
    if (visible) {
      resetState()
      void loadCandidates({ query: '' })
    } else {
      invalidateRequest()
    }
  },
  { immediate: true },
)

watch(searchQuery, () => {
  invalidateRequest()
  if (disposed || !props.visible) return
  searchTimer = window.setTimeout(() => {
    searchTimer = undefined
    if (disposed) return
    page.value = 1
    void loadCandidates({ query: searchQuery.value.trim() })
  }, SEARCH_DEBOUNCE_MS)
}, { flush: 'sync' })

onBeforeUnmount(() => {
  disposed = true
  invalidateRequest()
})
</script>

<style scoped>
.kb-add-member {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.kb-add-member-search {
  width: 100%;
}

.kb-add-member-list {
  max-height: 320px;
  min-height: 120px;
  overflow-y: auto;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--td-radius-medium);
  padding: 4px 8px;
}

.kb-add-member-loading {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 10px 4px;
}

.kb-add-member-skeleton {
  display: flex;
  align-items: center;
}

.kb-add-member-error,
.kb-add-member-empty {
  padding: 12px 4px;
}

.kb-add-member-candidates {
  list-style: none;
  margin: 0;
  padding: 0;
}

.kb-add-member-candidate {
  padding: 6px 2px;
  border-bottom: 1px solid var(--td-component-stroke);
}

.kb-add-member-candidate:last-child {
  border-bottom: none;
}

.kb-add-member-checkbox {
  display: flex;
  align-items: center;
  width: 100%;
}

.kb-add-member-identity {
  display: inline-flex;
  flex-direction: column;
  min-width: 0;
  margin-left: 4px;
}

.kb-add-member-name {
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.kb-add-member-email {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
}

.kb-add-member-role {
  margin-left: auto;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.kb-add-member-disabled {
  margin-left: 8px;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
}

.kb-add-member-more {
  display: flex;
  justify-content: center;
  padding: 4px 0;
}

.kb-add-member-summary {
  margin-top: 2px;
}

.kb-add-member-footer {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.kb-add-member-selection {
  font-weight: 500;
}

.kb-add-member-role-select {
  width: 110px;
}

.kb-add-member-hint {
  flex: 1;
  min-width: 120px;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
}
</style>
