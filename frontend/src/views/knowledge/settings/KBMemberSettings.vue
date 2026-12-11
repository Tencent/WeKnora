<template>
  <div class="kb-member-settings">
    <!-- 404: KB not found / not visible / not own workspace -->
    <div v-if="phase === 'not-found'" class="kb-member-branch">
      <t-alert theme="error" :message="t('knowledgeEditor.members.notFound')">
        <template #operation>
          <t-button size="small" variant="outline" @click="handleBackToList">
            {{ t('knowledgeEditor.members.backToList') }}
          </t-button>
        </template>
      </t-alert>
    </div>

    <template v-else>
      <!-- Visibility: creator / tenant Owner-Admin only, pessimistic write
           (design v2 §2.4). The 5×409 probes are surfaced by a read-only alert;
           a blocked switch never navigates away. -->
      <section v-if="showVisibility" class="kb-member-visibility" data-kb-member-section="visibility">
        <h4 class="kb-member-subtitle">{{ t('knowledgeEditor.members.visibility.label') }}</h4>
        <t-radio-group
          :value="visibilityValue"
          class="kb-member-visibility-group"
          :disabled="!canChangeVisibility || visibilityPending"
          :aria-busy="visibilityPending ? 'true' : 'false'"
          @change="handleVisibilityChange"
        >
          <t-radio value="tenant">
            <span class="kb-member-visibility-label">
              {{ t('knowledgeEditor.members.visibility.tenant') }}
            </span>
            <span class="kb-member-visibility-desc">
              {{ t('knowledgeEditor.members.visibility.tenantDesc') }}
            </span>
          </t-radio>
          <t-radio value="members">
            <span class="kb-member-visibility-label">
              {{ t('knowledgeEditor.members.visibility.members') }}
            </span>
            <span class="kb-member-visibility-desc">
              {{ t('knowledgeEditor.members.visibility.membersDesc') }}
            </span>
          </t-radio>
        </t-radio-group>
        <p class="kb-member-hint">
          {{ visibilityValue === 'members'
            ? t('knowledgeEditor.members.visibility.shareBlockedHint')
            : t('knowledgeEditor.members.tenantModeHint') }}
        </p>
        <p v-if="!canChangeVisibility" class="kb-member-hint">
          {{ t('knowledgeEditor.members.visibility.creatorOnlyHint') }}
        </p>
      </section>

      <!-- Tenant Admin override banner (design v2 §2.10): an owner/admin who is
           neither the creator nor an explicit member manages the KB directly. -->
      <t-alert
        v-if="showTenantAdminOverride"
        theme="info"
        class="kb-member-branch kb-member-admin-banner"
        data-kb-member-banner="tenant-admin-override"
        :message="t('knowledgeEditor.members.tenantAdminOverrideHint')"
      />

      <!-- A caller without manage authority sees a read-only shell. -->
      <t-alert
        v-if="phase === 'forbidden'"
        theme="warning"
        :message="t('knowledgeEditor.members.forbidden')"
        class="kb-member-branch"
      />

      <!-- Network / 5xx / 503 -->
      <div v-else-if="phase === 'error'" class="kb-member-branch">
        <t-alert theme="error" :message="errorMessage">
          <template #operation>
            <t-button size="small" variant="outline" @click="reload">
              {{ t('knowledgeEditor.members.retry') }}
            </t-button>
          </template>
        </t-alert>
      </div>

      <div class="kb-member-toolbar">
        <span class="kb-member-count">
          {{ t('knowledgeEditor.members.count', { count: total }) }}
        </span>
        <div class="kb-member-toolbar-actions">
          <t-input
            v-model="searchQuery"
            class="kb-member-search"
            size="small"
            clearable
            :disabled="phase === 'loading' && !members.length"
            :placeholder="t('knowledgeEditor.members.searchPlaceholder')"
            :aria-label="t('knowledgeEditor.members.searchPlaceholder')"
          >
            <template #prefix-icon>
              <t-icon name="search" />
            </template>
          </t-input>
          <!-- Add-members dialog (N4); writes are pessimistic and the parent
               reloads the current page once the dialog reports a result. -->
          <t-button
            v-if="canManage"
            theme="primary"
            variant="outline"
            size="small"
            class="kb-member-add-btn"
            data-kb-member-action="add"
            :disabled="writesDisabled"
            @click="openAddDialog"
          >
            <template #icon><t-icon name="usermodule" /></template>
            {{ t('knowledgeEditor.members.add.button') }}
          </t-button>
        </div>
      </div>

      <!-- loading: skeleton rows (first load / reload / search / paging) -->
      <div v-if="isLoading" class="kb-member-loading" aria-busy="true">
        <div v-for="row in SKELETON_ROWS" :key="row" class="kb-member-skeleton-row">
          <t-skeleton animation="gradient" :row-col="SKELETON_ROW_COLS" />
        </div>
      </div>

      <!-- empty: only the creator row, or a search with no hits -->
      <div v-else-if="phase === 'empty'" class="kb-member-empty">
        <t-empty :description="emptyDescription">
          <template #action>
            <t-button v-if="isSearchEmpty" variant="text" size="small" @click="clearSearch">
              {{ t('knowledgeEditor.members.clearSearch') }}
            </t-button>
          </template>
        </t-empty>
      </div>

      <ul v-else-if="phase === 'ready'" class="kb-member-list">
        <li class="kb-member-list-head" aria-hidden="true">
          <span>{{ t('knowledgeEditor.members.columns.member') }}</span>
          <span>{{ t('knowledgeEditor.members.columns.role') }}</span>
          <span class="kb-member-col-source">{{ t('knowledgeEditor.members.columns.source') }}</span>
          <span v-if="canManage" class="kb-member-col-actions">
            {{ t('knowledgeEditor.members.columns.actions') }}
          </span>
        </li>
        <li
          v-for="row in members"
          :key="row.user_id"
          class="kb-member-row"
          :data-member-id="row.user_id"
          :data-member-source="row.source"
        >
          <div class="kb-member-identity">
            <span class="kb-member-avatar">
              <img v-if="row.avatar" :src="row.avatar" alt="" />
              <t-icon v-else name="user" size="16px" />
            </span>
            <span class="kb-member-name-wrap">
              <span class="kb-member-name">
                <span class="kb-member-name-text">{{ displayName(row) }}</span>
                <span v-if="isCurrentUser(row)" class="kb-member-you">
                  {{ t('knowledgeEditor.members.you') }}
                </span>
                <t-tag
                  v-if="showTenantAdminTag(row)"
                  size="small"
                  theme="warning"
                  variant="light"
                  class="kb-member-tenant-tag"
                >
                  {{ t('knowledgeEditor.members.tenantAdminTag') }}
                </t-tag>
              </span>
              <span v-if="row.email && row.username" class="kb-member-email">{{ row.email }}</span>
            </span>
          </div>

          <div class="kb-member-role">
            <template v-if="isCreator(row)">
              <t-tag size="small" theme="success" variant="light" class="kb-member-creator-role">
                <template #icon><t-icon name="lock-on" size="12px" /></template>
                {{ roleLabel(row.role) }}
              </t-tag>
              <t-tooltip :content="t('knowledgeEditor.members.roleChange.creatorLocked')" placement="top">
                <t-icon name="lock-on" class="kb-member-lock" size="14px" />
              </t-tooltip>
            </template>
            <t-select
              v-else-if="rowCanEditRole(row)"
              :value="row.role"
              :options="roleOptionsFor(row)"
              :aria-label="`${displayName(row)} · ${t('knowledgeEditor.members.columns.role')}`"
              class="kb-member-role-select"
              size="small"
              :disabled="writesDisabled || roleBusyUserId === row.user_id"
              :loading="roleBusyUserId === row.user_id"
              @change="(value: unknown) => handleRoleChange(row, value)"
            />
            <t-tag v-else size="small" theme="default" variant="light">
              {{ roleLabel(row.role) }}
            </t-tag>
          </div>

          <div class="kb-member-source">
            <t-tag size="small" variant="light" :theme="isCreator(row) ? 'primary' : 'default'">
              {{ sourceLabel(row) }}
            </t-tag>
          </div>

          <div v-if="canManage" class="kb-member-actions">
            <span v-if="isCreator(row)" class="kb-member-none">—</span>
            <t-button
              v-else-if="rowCanRemove(row)"
              theme="danger"
              variant="text"
              size="small"
              class="kb-member-remove-btn"
              data-kb-member-action="remove"
              :loading="removeBusyUserId === row.user_id"
              :disabled="writesDisabled"
              :aria-label="`${t('knowledgeEditor.members.remove.button')} ${displayName(row)}`"
              @click="requestRemove(row)"
            >
              {{ t('knowledgeEditor.members.remove.button') }}
            </t-button>
          </div>
        </li>
      </ul>

      <div v-if="showPager" class="kb-member-pager">
        <t-pagination
          v-model:current="page"
          :total="total"
          :page-size="pageSize"
          :show-jumper="false"
          size="small"
          @change="onPageChange"
        />
      </div>

      <!-- Add-members dialog (N4, design v2 §2.6/§4.1). -->
      <KBAddMemberDialog
        v-if="canManage"
        :visible="addDialogVisible"
        :kb-id="kbId"
        :kb-creator-id="kbCreatorId"
        :current-user-id="currentUserId"
        @update:visible="addDialogVisible = $event"
        @added="handleMembersAdded"
      />
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import {
  kbMemberErrorReason,
  kbMemberErrorMessage,
  listKBMembers,
  removeKBMember,
  updateKBMemberRole,
  updateKBVisibility,
  type KBMember,
  type KBMemberCaller,
  type KBMemberErrorToken,
  type KBMemberRole,
  type KBVisibility,
  type KBMemberListData,
} from '@/api/knowledge-base/members'
import {
  canEditRowRole,
  canManageMembers,
  canRemoveRow,
  canSwitchVisibility,
  isCreatorRow,
  isTenantOwnerOrAdmin,
  kbRoleLabelKey,
  memberDisplayName,
  roleOptionsForMember,
  type TenantRoleLike,
} from '@/utils/kbMemberRole'
import KBAddMemberDialog from './KBAddMemberDialog.vue'

// Same-tenant KB members panel (KB ACL v2, frontend PR-F2 read-only slice +
// PR-F3 write operations).
//
// The component is shared by the KB settings tab (visibility included) and the
// standalone "manage members" dialog (`showVisibility=false`). Reads are
// server-side search/paging with six page states; writes (visibility switch /
// add / change role / remove) are ALL pessimistic (design v2 C3): the rendered
// list never changes before the server answers, and each write class allows one
// in-flight request at a time (button-level mutex).
//
// State source of truth: the `caller.can_manage_members` block of the list
// response (design v2 §1.1/§4.3). Local tenant/creator derivation is only a
// pre-load fallback for the skeleton state; it is never used to authorize a
// request (the server decides, §3.6). Visibility switching additionally needs
// creator / tenant-Owner-Admin (KB roles never grant it, §2.4).

interface Props {
  kbId: string
  /** Pull data only when the tab is opened for the first time. */
  active?: boolean
  visibility?: KBVisibility
  tenantRole?: TenantRoleLike
  kbCreatorId?: string
  /** Used for the "(you)" marker; empty when the caller is anonymous. */
  currentUserId?: string
  /** The standalone dialog hides the whole visibility block. */
  showVisibility?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  active: false,
  visibility: 'tenant',
  tenantRole: '',
  kbCreatorId: '',
  currentUserId: '',
  showVisibility: true,
})

const emit = defineEmits<{
  (e: 'update:visibility', value: KBVisibility): void
  (e: 'update:memberCount', value: number): void
  (e: 'forbidden'): void
  (e: 'not-found'): void
  (e: 'back-to-list'): void
  /** Ask the parent to reload the KB payload (visibility / self-demotion). */
  (e: 'need-reload-kb'): void
}>()

const { t } = useI18n()

const SEARCH_DEBOUNCE_MS = 300
const DEFAULT_PAGE_SIZE = 20
const SKELETON_ROWS = 3
const SKELETON_ROW_COLS = [
  { width: '32px', height: '32px', className: 'kb-member-skeleton-avatar' },
  { width: '40%', height: '16px' },
  { width: '18%', height: '16px' },
  { width: '14%', height: '16px' },
]

type MemberPhase = 'idle' | 'loading' | 'ready' | 'empty' | 'error' | 'forbidden' | 'not-found'

const phase = ref<MemberPhase>('idle')
const members = ref<KBMember[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(DEFAULT_PAGE_SIZE)
const searchQuery = ref('')
/** Debounced query actually sent to the server (the "{q}" empty copy uses it). */
const appliedQuery = ref('')
const caller = ref<KBMemberCaller | null>(null)
const errorMessage = ref('')
/** Page currently rendered; used to make pagination clicks idempotent. */
const loadedPage = ref(0)
/** The tab pulls its data on first activation only; F3 writes reload explicitly. */
const loadedOnce = ref(false)

// ---- PR-F3 write state (all pessimistic, one in-flight write per class) ----
/** Local mirror of `visibility`; only updated after a successful PUT. */
const visibilityValue = ref<KBVisibility>(props.visibility)
const visibilityPending = ref(false)
const addDialogVisible = ref(false)
const roleBusyUserId = ref('')
const removeBusyUserId = ref('')

let searchTimer: number | undefined
let requestSeq = 0
let disposed = false

const isLoading = computed(() => phase.value === 'loading')
const isSearchEmpty = computed(() => phase.value === 'empty' && appliedQuery.value.length > 0)
const showPager = computed(() => total.value > pageSize.value)
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / Math.max(1, pageSize.value))))
const emptyDescription = computed(() =>
  isSearchEmpty.value
    ? t('knowledgeEditor.members.emptySearch', { q: appliedQuery.value })
    : t('knowledgeEditor.members.emptyDesc'),
)

const isCreatorViewer = computed(() =>
  Boolean(props.currentUserId && props.kbCreatorId && props.currentUserId === props.kbCreatorId),
)

/**
 * Pre-load fallback only. Once `GET members` answers, its caller block wins.
 * `my_kb_role` is not a prop on purpose (design v2 §4.3): the KB-admin-only case
 * is resolved by the server (`can_manage_members`), never by a second local
 * derivation.
 */
const canManage = computed(() => {
  if (caller.value) return caller.value.can_manage_members
  return canManageMembers(props.tenantRole, props.visibility, '', isCreatorViewer.value)
})

/**
 * Visibility switching is stricter than member management: only the creator
 * (tenant Contributor+) or a tenant Owner/Admin may change it; KB `admin`
 * members cannot (design v2 §2.4 / backend v2 §5.1 #8).
 */
const canChangeVisibility = computed(() =>
  canSwitchVisibility(props.tenantRole, isCreatorViewer.value),
)

/** Shared button-level mutex: any in-flight write freezes the other write UI. */
const writesDisabled = computed(
  () =>
    visibilityPending.value ||
    Boolean(roleBusyUserId.value) ||
    Boolean(removeBusyUserId.value) ||
    phase.value === 'loading',
)

/** The caller already has an explicit member row (no override banner then). */
const hasExplicitMemberRow = computed(() =>
  members.value.some(row => row.user_id === props.currentUserId && row.source === 'member'),
)

/**
 * Tenant Admin override banner (design v2 §2.10): tenant Owner/Admin, not the
 * creator, and not an explicit member. Only rendered once the list state is
 * known so it never flashes during the skeleton phase.
 */
const showTenantAdminOverride = computed(
  () =>
    canManage.value &&
    !isCreatorViewer.value &&
    isTenantOwnerOrAdmin(props.tenantRole) &&
    !hasExplicitMemberRow.value &&
    (phase.value === 'ready' || phase.value === 'empty'),
)

/** Members excluding the creator row, used by the "other members lose access" copy. */
const memberCountWithoutCreator = computed(() =>
  Math.max(0, total.value - (props.kbCreatorId ? 1 : 0)),
)

function displayName(row: KBMember): string {
  return memberDisplayName(row, t('knowledgeEditor.members.creatorUnavailable'))
}

function isCreator(row: KBMember): boolean {
  return isCreatorRow(row, props.kbCreatorId)
}

function isCurrentUser(row: KBMember): boolean {
  return Boolean(props.currentUserId) && row.user_id === props.currentUserId
}

function roleLabel(role: KBMemberRole): string {
  return t(kbRoleLabelKey(role))
}

function roleOptionsFor(row: KBMember): Array<{ value: KBMemberRole; label: string }> {
  return roleOptionsForMember(row).map(value => ({ value, label: roleLabel(value) }))
}

function showTenantAdminTag(row: KBMember): boolean {
  // The backend omits `tenant_role` for callers without manage authority, so a
  // missing field simply renders nothing (design v2 §1.4). It is never used to
  // gate write controls here.
  return canManage.value && Boolean(row.tenant_role) && isTenantOwnerOrAdmin(row.tenant_role)
}

function sourceLabel(row: KBMember): string {
  return row.source === 'creator'
    ? t('knowledgeEditor.members.sourceCreator')
    : t('knowledgeEditor.members.sourceMember')
}

function rowCanEditRole(row: KBMember): boolean {
  return canEditRowRole(canManage.value, row, props.kbCreatorId)
}

function rowCanRemove(row: KBMember): boolean {
  return canRemoveRow(canManage.value, row, props.kbCreatorId)
}

// ---------------------------------------------------------------------------
// PR-F3 writes (pessimistic). Every handler guards on the in-flight mutex first,
// then issues exactly one request, then reconciles from the server response.
// Failure never mutates the rendered data: the server stays the source of truth.
// ---------------------------------------------------------------------------

/** Copy of the 409 visibility probes -> reason-specific advice (design v2 §2.5). */
function visibilityBlockedMessage(token: KBMemberErrorToken): string | undefined {
  switch (token) {
    case 'blockedKbSharedToOrg':
      return t('knowledgeEditor.members.visibility.blockedKbSharedToOrg')
    case 'blockedSharedAgent':
      return t('knowledgeEditor.members.visibility.blockedSharedAgent')
    case 'blockedEmbed':
      return t('knowledgeEditor.members.visibility.blockedEmbed')
    case 'blockedIm':
      return t('knowledgeEditor.members.visibility.blockedIm')
    case 'blockedAutomation':
      return t('knowledgeEditor.members.visibility.blockedAutomation')
    case 'blockedUnknown':
      return t('knowledgeEditor.members.visibility.blockedUnknown')
    default:
      return undefined
  }
}

/** Read-only alert: reason + advice, no navigation, no retry (design v2 §2.5). */
function showVisibilityBlockedDialog(message: string): void {
  DialogPlugin.alert({
    header: t('knowledgeEditor.members.visibility.blockedTitle'),
    body: message,
    theme: 'warning',
    confirmBtn: { content: t('common.confirm'), theme: 'primary' },
  })
}

/** Radio change: confirm first, only then PUT (pessimistic). */
function handleVisibilityChange(value: unknown): void {
  const next: KBVisibility = value === 'members' ? 'members' : 'tenant'
  if (!props.kbId || visibilityPending.value) return
  if (!canChangeVisibility.value) return
  // Same value: no request (the backend would answer idempotently).
  if (next === visibilityValue.value) return

  const toMembers = next === 'members'
  const dialog = DialogPlugin.confirm({
    header: toMembers
      ? t('knowledgeEditor.members.visibility.confirmToMembersTitle')
      : t('common.confirm'),
    body: toMembers
      ? t('knowledgeEditor.members.visibility.confirmToMembersBody', {
        count: memberCountWithoutCreator.value,
      })
      : t('knowledgeEditor.members.visibility.confirmToTenantBody'),
    theme: toMembers ? 'danger' : 'default',
    confirmBtn: {
      content: t('common.confirm'),
      theme: toMembers ? 'danger' : 'primary',
    },
    cancelBtn: t('common.cancel'),
    onConfirm: async () => {
      try {
        await performVisibilityChange(next)
      } finally {
        dialog.hide()
      }
    },
    onClose: () => dialog.destroy(),
  })
}

async function performVisibilityChange(next: KBVisibility): Promise<void> {
  if (disposed || !props.kbId || visibilityPending.value) return
  visibilityPending.value = true
  try {
    const response = await updateKBVisibility(props.kbId, next)
    if (disposed) return
    if (!response?.success) throw { message: response?.message }
    visibilityValue.value = next
    MessagePlugin.success(t('knowledgeEditor.members.visibility.updated'))
    emit('update:visibility', next)
    emit('need-reload-kb')
    // The caller block can change with the visibility (creator backfill /
    // dormant KB roles), so reload the authoritative list fire-and-forget; the
    // parent reloads the KB payload through update:visibility / need-reload-kb.
    void loadMembers()
  } catch (err: unknown) {
    if (disposed) return
    // Nothing was rendered optimistically: restore the radio to the truth value.
    visibilityValue.value = props.visibility
    const token = kbMemberErrorReason(err)
    const blocked = visibilityBlockedMessage(token)
    if (blocked) {
      // 4+1 conflict probes: read-only reason dialog, no jump, no auto retry.
      showVisibilityBlockedDialog(blocked)
    } else if (token === 'forbidden') {
      MessagePlugin.error(t('knowledgeEditor.members.forbidden'))
      reload()
    } else if (token === 'notFound') {
      phase.value = 'not-found'
      emit('not-found')
    } else {
      MessagePlugin.error(kbMemberErrorMessage(err) || t('knowledgeEditor.members.loadFailed'))
    }
  } finally {
    visibilityPending.value = false
  }
}

/** Row role change: same role is a no-op; the row only updates after the PUT. */
async function handleRoleChange(row: KBMember, value: unknown): Promise<void> {
  const next = value === 'admin' || value === 'editor' || value === 'viewer' ? value : null
  if (!next) return
  // Same role: no request (PUT would be an idempotent 200 without audit row).
  if (next === row.role) return
  if (!rowCanEditRole(row) || writesDisabled.value || roleBusyUserId.value) return
  roleBusyUserId.value = row.user_id
  try {
    const response = await updateKBMemberRole(props.kbId, row.user_id, next)
    if (disposed) return
    if (!response?.success) throw { message: response?.message }
    const updated = response.data
    const index = members.value.findIndex(item => item.user_id === row.user_id)
    if (index >= 0) {
      const current = members.value[index]
      const merged: KBMember = updated
        ? { ...current, ...updated, source: updated.source || current.source }
        : { ...current, role: next }
      const rows = members.value.slice()
      rows[index] = merged
      members.value = rows
    }
    MessagePlugin.success(t('knowledgeEditor.members.roleChange.success'))
    // A non-admin self-demotion removes the manage entry: ask the parent to
    // refresh the KB payload (design v2 §2.7). Tenant owner/admin keep it.
    if (isCurrentUser(row) && next !== 'admin' && !isTenantOwnerOrAdmin(props.tenantRole)) {
      emit('need-reload-kb')
      emit('back-to-list')
    }
  } catch (err: unknown) {
    if (disposed) return
    handleRoleChangeError(row, err)
  } finally {
    roleBusyUserId.value = ''
  }
}

function handleRoleChangeError(row: KBMember, err: unknown): void {
  const token = kbMemberErrorReason(err)
  if (token === 'memberNotFound') {
    // Idempotent convergence: the member is gone; drop the row.
    removeLocalRow(row.user_id)
    MessagePlugin.error(t('knowledgeEditor.members.remove.alreadyRemoved'))
    return
  }
  if (token === 'creatorProtected') {
    MessagePlugin.error(t('knowledgeEditor.members.roleChange.creatorLocked'))
    return
  }
  if (token === 'forbidden') {
    MessagePlugin.error(t('knowledgeEditor.members.forbidden'))
    reload()
    return
  }
  if (token === 'notFound') {
    phase.value = 'not-found'
    emit('not-found')
    return
  }
  if (token === 'roleCap' || token === 'invalid') {
    // The grant cap changed under us: surface the server message and re-sync.
    MessagePlugin.error(
      kbMemberErrorMessage(err) || t('knowledgeEditor.members.loadFailed'),
    )
    reload()
    return
  }
  MessagePlugin.error(kbMemberErrorMessage(err) || t('knowledgeEditor.members.loadFailed'))
}

/** Danger-confirm dialog, then DELETE (pessimistic). */
function requestRemove(row: KBMember): void {
  if (!rowCanRemove(row) || writesDisabled.value || removeBusyUserId.value) return
  const self = isCurrentUser(row)
  const dialog = DialogPlugin.confirm({
    header: t('common.confirmDelete'),
    body: self
      ? t('knowledgeEditor.members.remove.confirmSelfBody')
      : t('knowledgeEditor.members.remove.confirmBody', { name: displayName(row) }),
    theme: 'danger',
    confirmBtn: { content: t('common.delete'), theme: 'danger' },
    cancelBtn: t('common.cancel'),
    onConfirm: async () => {
      try {
        await performRemove(row)
      } finally {
        dialog.hide()
      }
    },
    onClose: () => dialog.destroy(),
  })
}

async function performRemove(row: KBMember): Promise<void> {
  if (disposed || !props.kbId || removeBusyUserId.value) return
  removeBusyUserId.value = row.user_id
  const self = isCurrentUser(row)
  try {
    const response = await removeKBMember(props.kbId, row.user_id)
    if (disposed) return
    if (!response?.success) throw { message: response?.message }
    removeLocalRow(row.user_id)
    MessagePlugin.success(t('knowledgeEditor.members.remove.success'))
    if (self) {
      // The caller lost access: close the panel / navigate away, no reload.
      emit('need-reload-kb')
      emit('back-to-list')
      return
    }
    await refreshPageAfterRemoval()
  } catch (err: unknown) {
    if (disposed) return
    const token = kbMemberErrorReason(err)
    if (token === 'memberNotFound') {
      removeLocalRow(row.user_id)
      MessagePlugin.error(t('knowledgeEditor.members.remove.alreadyRemoved'))
      await refreshPageAfterRemoval()
    } else if (token === 'creatorProtected') {
      MessagePlugin.error(t('knowledgeEditor.members.roleChange.creatorLocked'))
    } else if (token === 'forbidden') {
      MessagePlugin.error(t('knowledgeEditor.members.forbidden'))
      reload()
    } else {
      MessagePlugin.error(kbMemberErrorMessage(err) || t('knowledgeEditor.members.loadFailed'))
    }
  } finally {
    removeBusyUserId.value = ''
  }
}

/** Drop one row locally after the server confirmed it is gone. */
function removeLocalRow(userId: string): void {
  members.value = members.value.filter(item => item.user_id !== userId)
  total.value = Math.max(0, total.value - 1)
  emit('update:memberCount', total.value)
  finalizePhase()
}

/** After a removal: step back from an emptied page, otherwise re-pull the page. */
async function refreshPageAfterRemoval(): Promise<void> {
  if (members.value.length === 0 && page.value > 1) page.value -= 1
  await loadMembers()
}

function openAddDialog(): void {
  if (!canManage.value || writesDisabled.value || !props.kbId) return
  addDialogVisible.value = true
}

/** The add dialog owns its skipped/failed summary; the panel only re-pulls. */
function handleMembersAdded(result: { added: number }): void {
  if (disposed) return
  if (result.added > 0) reload()
}

function cancelSearchDebounce(): void {
  window.clearTimeout(searchTimer)
  searchTimer = undefined
}

/** Drop the in-flight request (late responses are ignored via `requestSeq`). */
function invalidateRequest(): void {
  requestSeq += 1
  cancelSearchDebounce()
}

/** Clamp to the last page while a page_size / total change makes the page invalid. */
function clampPage(): boolean {
  const lastPage = totalPages.value
  if (page.value <= lastPage) return false
  page.value = lastPage
  return true
}

function finalizePhase(): void {
  if (total.value === 0) {
    // Either no member at all (creator_id=""), or a search that missed everyone
    // including the creator (design v2 §1.2): both render the empty state.
    phase.value = 'empty'
    return
  }
  // "Only the creator" is the members-only KB empty state, but a search that
  // matches just the creator must still show the creator row.
  phase.value = total.value === 1 && appliedQuery.value.length === 0 ? 'empty' : 'ready'
}

function applyPage(data: KBMemberListData): void {
  members.value = Array.isArray(data.members) ? data.members : []
  total.value = Number.isFinite(data.total) ? Math.max(0, data.total) : 0
  if (Number.isFinite(data.page) && data.page > 0) page.value = data.page
  if (Number.isFinite(data.page_size) && data.page_size > 0) pageSize.value = data.page_size
  caller.value = data.caller ?? null
  loadedPage.value = page.value
  loadedOnce.value = true
  emit('update:memberCount', total.value)
  finalizePhase()
}

function handleLoadError(err: unknown): void {
  const token = kbMemberErrorReason(err)
  if (token === 'forbidden') {
    // Keep whatever read-only rows are already rendered (design v2 §2.3).
    phase.value = 'forbidden'
    emit('forbidden')
    return
  }
  if (token === 'notFound') {
    phase.value = 'not-found'
    emit('not-found')
    return
  }
  errorMessage.value = kbMemberErrorMessage(err) || t('knowledgeEditor.members.loadFailed')
  phase.value = 'error'
}

async function loadMembers(): Promise<void> {
  if (disposed || !props.kbId) return
  const query = searchQuery.value.trim()
  cancelSearchDebounce()
  appliedQuery.value = query
  const requestId = ++requestSeq
  phase.value = 'loading'
  errorMessage.value = ''
  try {
    const response = await listKBMembers(props.kbId, {
      page: page.value,
      page_size: pageSize.value,
      ...(query ? { q: query } : {}),
    })
    if (disposed || requestId !== requestSeq) return
    if (!response?.success || !response.data) {
      errorMessage.value = response?.message || t('knowledgeEditor.members.loadFailed')
      phase.value = 'error'
      return
    }
    applyPage(response.data)
    if (clampPage()) {
      await loadMembers()
    }
  } catch (err: unknown) {
    if (disposed || requestId !== requestSeq) return
    handleLoadError(err)
  }
}

/** Public reload hook (retry button + parent refresh after a write lands in F3). */
function reload(): void {
  if (disposed || !props.kbId) return
  void loadMembers()
}

function onPageChange(): void {
  if (disposed) return
  const target = Math.min(Math.max(1, page.value), totalPages.value)
  page.value = target
  if (target === loadedPage.value) return
  void loadMembers()
}

function clearSearch(): void {
  if (!searchQuery.value) return
  searchQuery.value = ''
}

function handleBackToList(): void {
  emit('back-to-list')
}

watch(
  () => props.active,
  (active) => {
    // First activation only: re-entering the tab reuses the loaded page (the
    // standalone dialog is destroy-on-close, so it always starts fresh).
    if (active && !loadedOnce.value) reload()
  },
  { immediate: true, flush: 'sync' },
)

watch(
  () => props.kbId,
  () => {
    // KB switch: drop the previous KB's rows and restart from page 1.
    invalidateRequest()
    members.value = []
    total.value = 0
    page.value = 1
    searchQuery.value = ''
    appliedQuery.value = ''
    caller.value = null
    loadedPage.value = 0
    loadedOnce.value = false
    errorMessage.value = ''
    phase.value = 'idle'
    // In-flight writes of the previous KB must not leak into the new one.
    visibilityValue.value = props.visibility
    visibilityPending.value = false
    addDialogVisible.value = false
    roleBusyUserId.value = ''
    removeBusyUserId.value = ''
    if (props.active) reload()
  },
)

watch(
  () => props.visibility,
  (value) => {
    // Keep the local radio in sync with the parent (no optimistic flip).
    visibilityValue.value = value
    // The caller's `can_manage_members` / `my_kb_role` can change with the
    // visibility (dormant KB roles); refresh the authoritative block.
    if (props.active) reload()
  },
)

watch(searchQuery, () => {
  // Same-tick invalidation: a late response for the previous query must not win
  // even when the debounce has not fired yet.
  invalidateRequest()
  if (disposed || !props.active || !props.kbId) return
  searchTimer = window.setTimeout(() => {
    searchTimer = undefined
    page.value = 1
    void loadMembers()
  }, SEARCH_DEBOUNCE_MS)
}, { flush: 'sync' })

onBeforeUnmount(() => {
  disposed = true
  invalidateRequest()
})
</script>

<style scoped>
.kb-member-settings {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-height: 240px;
}

.kb-member-branch {
  margin-bottom: 4px;
}

.kb-member-visibility {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 16px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--td-radius-medium);
  background: var(--td-bg-color-container);
}

.kb-member-subtitle {
  margin: 0;
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.kb-member-visibility-group {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.kb-member-visibility-label {
  display: inline-block;
  margin-right: 8px;
  font-weight: 500;
}

.kb-member-visibility-desc {
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.kb-member-hint {
  margin: 0;
  padding-left: 24px;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
}

.kb-member-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.kb-member-count {
  font-size: var(--app-text-base);
  font-weight: 600;
}

.kb-member-toolbar-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.kb-member-search {
  width: 220px;
}

.kb-member-loading {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 4px 0;
}

.kb-member-skeleton-row {
  display: flex;
  align-items: center;
}

.kb-member-empty {
  padding: 32px 0;
}

.kb-member-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
}

.kb-member-list-head,
.kb-member-row {
  display: grid;
  grid-template-columns: minmax(200px, 1.6fr) minmax(150px, 1fr) 110px;
  align-items: center;
  gap: 12px;
  padding: 10px 8px;
}

.kb-member-list-head {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
  border-bottom: 1px solid var(--td-component-stroke);
}

.kb-member-row {
  border-bottom: 1px solid var(--td-component-stroke);
}

.kb-member-row:last-child {
  border-bottom: none;
}

.kb-member-identity {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.kb-member-avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  flex: none;
  overflow: hidden;
  border-radius: 50%;
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
}

.kb-member-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.kb-member-name-wrap {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.kb-member-name {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.kb-member-name-text {
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.kb-member-email {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.kb-member-you {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
}

.kb-member-role {
  display: flex;
  align-items: center;
  gap: 6px;
}

.kb-member-lock {
  color: var(--td-text-color-placeholder);
}

.kb-member-role-select {
  min-width: 120px;
}

.kb-member-actions {
  justify-self: start;
}

.kb-member-none {
  color: var(--td-text-color-placeholder);
}

.kb-member-pager {
  display: flex;
  justify-content: flex-end;
  padding-top: 8px;
}

/* The standalone dialog columns collapse on narrow viewports. */
@media (max-width: 640px) {
  .kb-member-list-head,
  .kb-member-row {
    grid-template-columns: minmax(160px, 1.6fr) minmax(120px, 1fr);
  }

  .kb-member-col-source,
  .kb-member-source {
    display: none;
  }
}
</style>
