<template>
  <!-- "My invitations" inbox as a dialog. The previous version of
       this was a full /platform/invitations route, but the inbox is
       intrinsically transient — open it, act, dismiss — and a modal
       keeps the user in whatever context the bell icon was clicked
       from rather than yanking them to a separate page. The trigger
       lives in UserMenu's avatar-row bell. -->
  <t-dialog v-model:visible="visibleModel" :header="$t('tenantInvitation.myInbox.title')" :footer="false" width="540px"
    :close-on-overlay-click="true">
    <p class="my-invitations-desc">{{ $t('tenantInvitation.myInbox.description') }}</p>

    <div v-if="loading" class="loading-inline">
      <t-loading size="small" />
      <span>{{ $t('tenantMember.loading') }}</span>
    </div>

    <div v-else-if="error" class="error-inline">
      <t-alert theme="error" :message="error">
        <template #operation>
          <t-button size="small" @click="reload">{{ $t('tenantMember.retry') }}</t-button>
        </template>
      </t-alert>
    </div>

    <div v-else-if="invitations.length === 0" class="empty-state">
      <t-empty :description="$t('tenantInvitation.myInbox.empty')" />
    </div>

    <ul v-else class="invitation-list">
      <li v-for="row in invitations" :key="row.id" class="invitation-card">
        <div class="invitation-card-main">
          <div class="invitation-card-header">
            <span class="tenant-name">
              {{ row.tenant_name || $t('tenantInvitation.myInbox.tenantLabel') + ' #' + row.tenant_id }}
            </span>
            <t-tag :theme="roleTagTheme(row.role)" size="small">
              {{ $t('tenantMember.role.' + row.role) }}
            </t-tag>
          </div>
          <div class="invitation-card-meta">
            <span class="meta-row">
              <t-icon name="user" size="14px" class="meta-icon" />
              <span class="meta-label">{{ $t('tenantInvitation.myInbox.from') }}：</span>
              <span class="meta-value">{{ inviterDisplay(row) }}</span>
            </span>
            <span class="meta-row">
              <t-icon name="time" size="14px" class="meta-icon" />
              <span class="meta-value">
                {{ $t('tenantInvitation.myInbox.expiresIn', { date: formatDate(row.expires_at) }) }}
              </span>
            </span>
            <span v-if="row.message" class="meta-row meta-row--message">
              <t-icon name="chat" size="14px" class="meta-icon" />
              <span class="meta-label">{{ $t('tenantInvitation.myInbox.messageLabel') }}：</span>
              <span class="meta-value">{{ row.message }}</span>
            </span>
          </div>
        </div>
        <div class="invitation-card-actions">
          <t-button theme="primary" size="small" :loading="isActing(row.id)" :disabled="isActing(row.id)"
            @click="onAccept(row)">
            {{ $t('tenantInvitation.myInbox.acceptButton') }}
          </t-button>
          <t-button theme="default" variant="outline" size="small" :loading="isActing(row.id)"
            :disabled="isActing(row.id)" @click="onDecline(row)">
            {{ $t('tenantInvitation.myInbox.declineButton') }}
          </t-button>
        </div>
      </li>
    </ul>
  </t-dialog>
</template>

<script lang="ts">
import { effectScope, watch as watchAuthSession } from 'vue'

/**
 * Inbox state that must outlive a single dialog instance (the sidebar can
 * rebuild the dialog while an accept/decline or a reload is in flight).
 * One coordinator exists per auth store instance.
 */
interface InvitationStoreCoordinator {
  /** Bumped whenever the signed-in user id or token changes. */
  sessionEpoch: number
  /** Rows already accepted/declined in this session; hidden from late reloads. */
  handledIds: Set<number>
  /** Mounted dialogs, notified to drop a handled row from their list. */
  onHandled: Set<(id: number) => void>
}

interface InvitationSessionSource {
  user?: { id?: string } | null
  token?: string | null
}

const coordinators = new WeakMap<object, InvitationStoreCoordinator>()

function getCoordinator(authStore: InvitationSessionSource): InvitationStoreCoordinator {
  const existing = coordinators.get(authStore)
  if (existing) return existing
  const coord: InvitationStoreCoordinator = {
    sessionEpoch: 0,
    handledIds: new Set(),
    onHandled: new Set(),
  }
  coordinators.set(authStore, coord)
  // Detached scope: keeps observing logout / re-login while every dialog is
  // unmounted. Watch the id and token as separate sources (not the `user`
  // object) so refreshFromAuthMe() replacing `user` within the same login
  // does not count as a new session.
  effectScope(true).run(() => {
    watchAuthSession(
      [() => authStore.user?.id ?? null, () => authStore.token ?? ''],
      () => {
        coord.sessionEpoch += 1
        coord.handledIds.clear()
      },
      { flush: 'sync' },
    )
  })
  return coord
}
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { useAuthStore } from '@/stores/auth'
import {
  listMyInvitations,
  acceptInvitation,
  declineInvitation,
  type TenantInvitation,
} from '@/api/tenant/invitations'
import type { TenantRole } from '@/api/tenant/members'

// v-model:visible — the parent (UserMenu) owns the open/close state
// so the bell icon stays the single source of truth. Reload is run
// on every open transition so the list reflects accept/decline
// actions taken in another tab while the dialog was closed.
const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()
const visibleModel = computed({
  get: () => props.visible,
  set: (v) => emit('update:visible', v),
})

const { t, locale } = useI18n()
const authStore = useAuthStore()
const coord = getCoordinator(authStore)

const invitations = ref<TenantInvitation[]>([])
const loading = ref(false)
const error = ref('')
// Rows with an accept/decline request in flight. Tracked per row so one
// row finishing never clears another row's loading state.
const actingIds = ref<Set<number>>(new Set())
// Monotonic token: any bump invalidates every reload() already in flight
// for this instance (closing the dialog, a newer reload()).
let reloadSeq = 0
let isUnmounted = false

function isActing(id: number): boolean {
  return actingIds.value.has(id)
}

function setActing(id: number, active: boolean) {
  const next = new Set(actingIds.value)
  if (active) next.add(id)
  else next.delete(id)
  actingIds.value = next
}

function currentUserId(): string | null {
  return authStore.user?.id ?? null
}

// True while the login session captured at call time is still the active one.
// The epoch also catches u1 -> null -> u1, which the user id alone cannot.
function isSameSession(sessionEpoch: number, actorUid: string | null): boolean {
  return coord.sessionEpoch === sessionEpoch && currentUserId() === actorUid
}

function roleTagTheme(role: TenantRole): 'primary' | 'warning' | 'success' | 'default' {
  switch (role) {
    case 'owner':
      return 'primary'
    case 'admin':
      return 'warning'
    case 'contributor':
      return 'success'
    default:
      return 'default'
  }
}

function inviterDisplay(row: TenantInvitation): string {
  return row.inviter_name?.trim() || row.inviter_email?.trim() || row.invited_by || '—'
}

function formatDate(s: string): string {
  if (!s) return '-'
  try {
    return new Intl.DateTimeFormat(locale.value || 'zh-CN', {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
    }).format(new Date(s))
  } catch {
    return s
  }
}

// Loads the inbox. Only the newest call for the same open dialog and the
// same login session may write local list/error state; anything older,
// closed, unmounted or from another session is dropped. The shared badge is
// never written here: the list is offered to the auth store as a snapshot
// taken at send time, and the store orders it against every other writer.
// Rows already accepted or declined in this session (coord.handledIds) are
// filtered out of the response.
async function reload() {
  if (isUnmounted || !props.visible) return
  const actorUid = currentUserId()
  const sessionEpoch = coord.sessionEpoch
  const countSeq = authStore.beginPendingInvitationRequest()
  const seq = ++reloadSeq
  const isCurrent = () =>
    !isUnmounted && props.visible && seq === reloadSeq && isSameSession(sessionEpoch, actorUid)
  loading.value = true
  error.value = ''
  try {
    const resp = await listMyInvitations()
    if (!isCurrent()) return
    if (resp.success && resp.data) {
      const visibleRows = resp.data.invitations.filter((i) => !coord.handledIds.has(i.id))
      invitations.value = visibleRows
      const pendingVisible = visibleRows.filter((i) => i.status === 'pending')
      authStore.applyPendingInvitationSnapshot(
        countSeq,
        pendingVisible.length,
        pendingVisible.map((i) => i.id),
      )
    } else {
      error.value = resp.message || t('tenantInvitation.errors.generic')
    }
  } catch (err: any) {
    if (!isCurrent()) return
    error.value = err?.message || t('tenantInvitation.errors.generic')
  } finally {
    // The latest request owns `loading`, even if the session changed
    // meanwhile (its results were discarded above). Superseded requests
    // must not clear it: a newer reload (or close) takes over.
    if (!isUnmounted && seq === reloadSeq) loading.value = false
  }
}

// Drops a handled row from this instance's list. Deliberately leaves
// `loading` and `reloadSeq` alone: an in-flight reload (possibly a newer one
// after close + reopen) must still finish on its own; coord.handledIds keeps
// it from resurrecting the row.
function onRowHandled(id: number) {
  invitations.value = invitations.value.filter((x) => x.id !== id)
}

// Records a successful accept/decline for the current session: hides the row
// from late reloads, notifies every mounted dialog and lets the auth store
// adjust and re-verify the shared badge (it decides whether to decrement).
function commitHandled(id: number, actionStartSeq: number) {
  coord.handledIds.add(id)
  authStore.commitPendingInvitationHandled(id, actionStartSeq)
  for (const listener of Array.from(coord.onHandled)) listener(id)
}

function toastActionError(err: any) {
  const status = err?.status
  if (status === 404) MessagePlugin.error(t('tenantInvitation.errors.notFound'))
  else if (status === 403) MessagePlugin.error(t('tenantInvitation.errors.forbidden'))
  else if (status === 409) MessagePlugin.error(err?.message || t('tenantInvitation.errors.notPending'))
  else MessagePlugin.error(err?.message || t('tenantInvitation.errors.generic'))
}

async function onAccept(row: TenantInvitation) {
  if (isUnmounted || isActing(row.id)) return
  const actorUid = currentUserId()
  const sessionEpoch = coord.sessionEpoch
  const actionStartSeq = authStore.beginPendingInvitationAction()
  const sameSession = () => isSameSession(sessionEpoch, actorUid)
  setActing(row.id, true)
  try {
    const resp = await acceptInvitation(row.id)
    if (resp.success) {
      if (sameSession()) {
        // Server-side state changed regardless of dialog lifetime, so keep
        // the shared badge / auth state in sync even after unmount.
        commitHandled(row.id, actionStartSeq)
        try {
          await authStore.refreshFromAuthMe()
        } catch {
          // The invitation is already accepted; a refresh failure is not an accept failure.
        }
        if (!isUnmounted && sameSession()) {
          MessagePlugin.success(
            t('tenantInvitation.myInbox.acceptSuccess', {
              tenant: row.tenant_name || `#${row.tenant_id}`,
            }),
          )
        }
      }
    } else if (!isUnmounted && sameSession()) {
      MessagePlugin.error(resp.message || t('tenantInvitation.errors.generic'))
    }
  } catch (err: any) {
    if (!isUnmounted && sameSession()) toastActionError(err)
  } finally {
    if (!isUnmounted) setActing(row.id, false)
  }
}

async function onDecline(row: TenantInvitation) {
  if (isUnmounted || isActing(row.id)) return
  const actorUid = currentUserId()
  const sessionEpoch = coord.sessionEpoch
  const actionStartSeq = authStore.beginPendingInvitationAction()
  const sameSession = () => isSameSession(sessionEpoch, actorUid)
  setActing(row.id, true)
  try {
    const resp = await declineInvitation(row.id)
    if (resp.success) {
      if (sameSession()) {
        commitHandled(row.id, actionStartSeq)
        if (!isUnmounted) MessagePlugin.success(t('tenantInvitation.myInbox.declineSuccess'))
      }
    } else if (!isUnmounted && sameSession()) {
      MessagePlugin.error(resp.message || t('tenantInvitation.errors.generic'))
    }
  } catch (err: any) {
    if (!isUnmounted && sameSession()) toastActionError(err)
  } finally {
    if (!isUnmounted) setActing(row.id, false)
  }
}

// Refetch on every open. Costs one round-trip but the user clicked
// here specifically to see the latest state; serving stale data
// would only confuse the empty-state vs "1 invitation" cases.
// On close, invalidate any in-flight reload immediately.
watch(
  () => props.visible,
  (v) => {
    if (v) {
      void reload()
    } else {
      reloadSeq += 1
      loading.value = false
    }
  },
)

coord.onHandled.add(onRowHandled)

onBeforeUnmount(() => {
  isUnmounted = true
  reloadSeq += 1
  coord.onHandled.delete(onRowHandled)
  actingIds.value = new Set()
})
</script>

<style lang="less" scoped>
.my-invitations-desc {
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-md);
  line-height: 1.55;
  margin: 0 0 16px 0;
}

.loading-inline,
.error-inline {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 0;
}

.empty-state {
  padding: 16px 0 8px;
  display: flex;
  justify-content: center;
}

.invitation-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
  /* Cap height so a user with many invitations can scroll within
     the dialog rather than the dialog growing past the viewport. */
  max-height: 60vh;
  overflow-y: auto;
}

.invitation-card {
  display: flex;
  align-items: stretch;
  gap: 12px;
  padding: 12px 14px;
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);

  .invitation-card-main {
    flex: 1 1 auto;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .invitation-card-header {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;

    .tenant-name {
      font-size: var(--app-text-base);
      font-weight: 600;
      color: var(--td-text-color-primary);
    }
  }

  .invitation-card-meta {
    display: flex;
    flex-direction: column;
    gap: 3px;
    color: var(--td-text-color-secondary);
    font-size: var(--app-text-sm);

    .meta-row {
      display: inline-flex;
      align-items: center;
      gap: 4px;

      .meta-icon {
        color: var(--td-text-color-placeholder);
        flex-shrink: 0;
      }

      .meta-value {
        color: var(--td-text-color-primary);
      }

      &--message {
        align-items: flex-start;

        .meta-icon {
          margin-top: 2px;
        }

        .meta-value {
          word-break: break-word;
        }
      }
    }
  }

  .invitation-card-actions {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    justify-content: center;
    gap: 6px;
    flex-shrink: 0;
  }
}
</style>
