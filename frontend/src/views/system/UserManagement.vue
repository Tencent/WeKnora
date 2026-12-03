<template>
  <section class="user-management" :aria-label="t('system.globalSettings.userList.rowLabel')">
    <Teleport to="#system-users-actions">
      <div v-show="active">
        <CreateUserDialog v-model:visible="createVisible" :active="active" @created="onUserCreated" @announced="announce">
          <t-button variant="text" size="small" class="user-management__create"
            :disabled="loading || locked">
            <template #icon><t-icon name="add" size="16px" /></template>
            {{ t('system.globalSettings.createUser.action') }}
          </t-button>
        </CreateUserDialog>
      </div>
    </Teleport>
    <Teleport to="#system-users-toolbar">
      <div v-show="active" class="user-management__tools">
        <t-input v-model="search" :disabled="locked" class="user-management__search" clearable
          :placeholder="t('system.globalSettings.userList.searchPlaceholder')"
          :aria-label="t('system.globalSettings.userList.searchPlaceholder')"
          @enter="applySearchNow">
          <template #prefix-icon><t-icon name="search" size="16px" /></template>
        </t-input>
        <t-button variant="text" shape="square" :loading="loading" :disabled="locked"
          :title="t('system.globalSettings.userList.refresh')" :aria-label="t('system.globalSettings.userList.refresh')"
          @click="refreshUsers">
          <template #icon><t-icon name="refresh" size="16px" /></template>
        </t-button>
      </div>
    </Teleport>
    <t-alert v-if="loadError" theme="error" :message="loadError" />
    <div class="user-management__table">
      <div class="user-management__scroll">
        <t-table :aria-label="t('system.globalSettings.userList.title')" row-key="id" :data="users" :columns="columns" :loading="loading" size="medium" hover>
          <template #user="{ row }">
            <div class="user-management__identity">
              <div class="user-management__name-row">
              <span class="user-management__name">{{ row.username }}
                <span v-if="row.id === authStore.currentUserId" class="user-management__self">{{ t('common.me') }}</span>
              </span>
              <t-button variant="text" theme="primary" size="small" class="user-management__action"
                :disabled="loading || locked" @click="openRename(row)">{{ t('system.globalSettings.userList.editUsername') }}</t-button>
              </div>
              <span class="user-management__email">{{ row.email }}</span>
            </div>
          </template>
          <template #status="{ row }">
            <span class="user-management__status" :class="{ 'is-active': row.is_active }">
              <span class="user-management__status-dot" aria-hidden="true" />
              {{ row.is_active ? t('system.globalSettings.userList.active') : t('system.globalSettings.userList.inactive') }}
            </span>
          </template>
          <template #role="{ row }">
            <span v-if="row.id === authStore.currentUserId" class="user-management__own-role">
              {{ t('system.globalSettings.userList.roleAdmin') }}
            </span>
            <t-popconfirm v-else :visible="active && pendingRole?.id === row.id"
              :content="row.is_system_admin
                ? t('system.globalSettings.userList.confirmRevoke', { name: row.username })
                : t('system.globalSettings.userList.confirmPromote', { name: row.username })"
              :popup-props="{ trigger: 'context-menu', overlayClassName: 'wk-popover user-management-confirm-popup' }" placement="left" theme="warning"
              :confirm-btn="{ content: t(row.is_system_admin ? 'system.globalSettings.userList.revokeBtn' : 'system.globalSettings.userList.promoteBtn'), theme: row.is_system_admin ? 'danger' : 'primary', loading: busyId === row.id }"
              :cancel-btn="t('common.cancel')" @confirm="changeRole(row)" @cancel="pendingRole = null"
              @visible-change="(v: boolean) => { if (!v && !busyId) pendingRole = null }">
              <t-select :model-value="row.is_system_admin ? 'admin' : 'user'" :options="roleOptions"
                :aria-label="`${row.username} · ${t('system.globalSettings.userList.colRole')}`" :borderless="true"
                class="user-management__role" :disabled="loading || locked"
                :popup-props="{ overlayClassName: 'wk-popover user-management-role-popup' }"
                @change="(value: unknown) => { if (value !== (row.is_system_admin ? 'admin' : 'user')) pendingRole = row }" />
            </t-popconfirm>
          </template>
          <template #created="{ row }"><span class="user-management__date">{{ formatDate(row.created_at) }}</span></template>
          <template #actions="{ row }">
            <div class="user-management__actions">
              <ResetPasswordDialog :visible="resetVisibleId === row.id" :active="active" :email="row.email"
                @update:visible="value => { resetVisibleId = value ? row.id : null }"
                @busy-change="resetBusy = $event" @announced="announce">
                <t-button variant="text" class="user-management__action"
                  :disabled="loading || busyId !== null || resetBusy || (resetVisibleId !== null && resetVisibleId !== row.id) || createVisible || identityAction !== null || row.id === authStore.currentUserId || !row.is_active"
                  :title="t('system.globalSettings.userList.resetPassword')" :aria-label="t('system.globalSettings.userList.resetPassword')">
                  {{ t('system.globalSettings.userList.resetPassword') }}
                </t-button>
              </ResetPasswordDialog>
              <t-popconfirm :visible="active && statusVisibleId === row.id" placement="left" theme="warning"
                :popup-props="{ overlayClassName: 'wk-popover user-management-confirm-popup' }"
                :content="t(row.is_active ? 'system.globalSettings.userList.confirmDisable' : 'system.globalSettings.userList.confirmEnable', { name: row.username })"
                :confirm-btn="{ content: t(row.is_active ? 'system.globalSettings.userList.disable' : 'system.globalSettings.userList.enable'), theme: row.is_active ? 'danger' : 'primary', loading: busyId === row.id }"
                :cancel-btn="t('common.cancel')" @visible-change="(value: boolean) => { statusVisibleId = value ? row.id : null }"
                @confirm="changeStatus(row)">
                <t-button variant="text" class="user-management__action"
                  :disabled="loading || locked || row.id === authStore.currentUserId"
                  :title="t(row.is_active ? 'system.globalSettings.userList.disable' : 'system.globalSettings.userList.enable')"
                  :aria-label="t(row.is_active ? 'system.globalSettings.userList.disable' : 'system.globalSettings.userList.enable')">
                  {{ t(row.is_active ? 'system.globalSettings.userList.disable' : 'system.globalSettings.userList.enable') }}
                </t-button>
              </t-popconfirm>
              <t-button variant="text" theme="danger" class="user-management__action"
                :disabled="loading || locked || row.is_system_admin || row.id === authStore.currentUserId" @click="openDelete(row)">
                {{ t('common.delete') }}
              </t-button>
            </div>
          </template>
        </t-table>
      </div>
      <div class="user-management__pager">
        <span class="user-management__count">{{ t('system.globalSettings.userList.pageCount', { total: users.length }) }}</span>
        <t-button variant="text" shape="square" size="small" :disabled="offset === 0 || loading || locked || hasPendingSearch"
          :aria-label="t('system.globalSettings.userList.prev')" :title="t('system.globalSettings.userList.prev')" @click="fetchPage(offset - limit, appliedQuery)">
          <template #icon><t-icon name="chevron-left" /></template>
        </t-button>
        <span class="user-management__page">{{ Math.floor(offset / limit) + 1 }}</span>
        <t-button variant="text" shape="square" size="small" :disabled="!hasMore || loading || locked || hasPendingSearch"
          :aria-label="t('system.globalSettings.userList.next')" :title="t('system.globalSettings.userList.next')" @click="fetchPage(offset + limit, appliedQuery)">
          <template #icon><t-icon name="chevron-right" /></template>
        </t-button>
      </div>
    </div>
    <t-dialog v-if="identityAction" :visible="active" :z-index="3100"
      :header="identityAction.kind === 'rename' ? t('system.globalSettings.userList.renameTitle') : t('system.globalSettings.userList.deleteTitle')"
      :confirm-btn="identityAction.kind === 'rename'
        ? { content: t('common.save'), disabled: !validUsername, loading: busyId !== null }
        : { content: t('common.delete'), theme: 'danger', loading: busyId !== null }"
      :cancel-btn="{ content: t('common.cancel'), disabled: busyId !== null }"
      :close-on-overlay-click="false" @close="closeIdentityAction" @confirm="submitIdentityAction">
      <p>{{ identityAction.user.username }} · {{ identityAction.user.email }}</p>
      <t-input v-if="identityAction.kind === 'rename'" v-model="usernameDraft" :disabled="busyId !== null"
        :aria-label="t('system.globalSettings.userList.colUsername')"
        :placeholder="t('system.globalSettings.createUser.usernamePlaceholder')" @enter="submitIdentityAction" />
      <p v-else>{{ t('system.globalSettings.userList.deleteNotice') }}</p>
    </t-dialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { listAllUsers, setUserStatus, promoteUserToSystemAdmin, revokeSystemAdmin, renameSystemUser, softDeleteSystemUser, type SystemAdminUser } from '@/api/system'
import { useAuthStore } from '@/stores/auth'
import CreateUserDialog from './CreateUserDialog.vue'
import ResetPasswordDialog from './ResetPasswordDialog.vue'

const SEARCH_DEBOUNCE_MS = 250
const props = defineProps<{ active: boolean }>()
const emit = defineEmits<{ announced: [string] }>()
const { t, locale } = useI18n()
const authStore = useAuthStore()
const users = ref<SystemAdminUser[]>([])
const loading = ref(false)
const loadError = ref('')
const offset = ref(0)
const limit = 20
const hasMore = ref(false)
const search = ref('')
const appliedQuery = ref('')
const busyId = ref<string | null>(null)
const pendingRole = ref<SystemAdminUser | null>(null)
const statusVisibleId = ref<string | null>(null)
const resetVisibleId = ref<string | null>(null)
const resetBusy = ref(false)
const createVisible = ref(false)
const identityAction = ref<{ kind: 'rename' | 'delete'; user: SystemAdminUser } | null>(null)
const usernameDraft = ref('')
const validUsername = computed(() => {
  const name = usernameDraft.value.trim()
  const length = Array.from(name).length
  return length >= 2 && length <= 50 && name !== identityAction.value?.user.username
})
let requestSeq = 0
let inFlightQuery: string | null = null
let searchTimer: ReturnType<typeof setTimeout> | undefined
let unmounted = false

const rowActionBlocked = computed(() => busyId.value !== null || resetVisibleId.value !== null || resetBusy.value)
const locked = computed(() => busyId.value !== null || resetVisibleId.value !== null || createVisible.value || identityAction.value !== null)
const hasPendingSearch = computed(() => search.value.trim() !== appliedQuery.value)
const roleOptions = computed(() => [
  { value: 'user', label: t('system.globalSettings.userList.roleUser') },
  { value: 'admin', label: t('system.globalSettings.userList.roleAdmin') },
])
const columns = computed(() => [
  { colKey: 'user', title: t('system.globalSettings.userList.colUsername'), minWidth: 230 },
  { colKey: 'role', title: t('system.globalSettings.userList.colRole'), width: 160 },
  { colKey: 'status', title: t('system.globalSettings.userList.colStatus'), width: 100 },
  { colKey: 'created', title: t('system.globalSettings.userList.colCreated'), width: 130 },
  { colKey: 'actions', title: t('system.globalSettings.userList.colAction'), width: 225 },
])
function clearSearchTimer() {
  if (searchTimer !== undefined) {
    clearTimeout(searchTimer)
    searchTimer = undefined
  }
}
function formatDate(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleDateString(locale.value)
}
function errorMessage(error: any, key: string): string {
  return error?.response?.data?.error || error?.message || t(key)
}
function announce(message: string) { emit('announced', message) }
async function fetchPage(nextOffset: number, query = search.value.trim()) {
  if (unmounted || rowActionBlocked.value || identityAction.value) return
  clearSearchTimer()
  const normalizedQuery = query.trim()
  const safeOffset = Math.max(0, nextOffset)
  const seq = ++requestSeq
  inFlightQuery = normalizedQuery
  loading.value = true
  loadError.value = ''
  pendingRole.value = null
  statusVisibleId.value = null
  try {
    const response = await listAllUsers({
      offset: safeOffset,
      limit,
      q: normalizedQuery || undefined,
    })
    if (unmounted || seq !== requestSeq || rowActionBlocked.value) return
    if (safeOffset > 0 && response.users.length === 0) {
      await fetchPage(Math.max(0, safeOffset - limit), normalizedQuery)
      return
    }
    users.value = response.users
    hasMore.value = response.has_more
    offset.value = response.offset
    appliedQuery.value = normalizedQuery
  } catch (error) {
    if (unmounted || seq !== requestSeq) return
    loadError.value = errorMessage(error, 'system.globalSettings.userList.loadFailed')
  } finally {
    if (!unmounted && seq === requestSeq) {
      inFlightQuery = null
      loading.value = false
    }
  }
}
function applySearchNow() {
  void fetchPage(0, search.value.trim())
}
function refreshUsers() {
  const nextQuery = search.value.trim()
  void fetchPage(nextQuery !== appliedQuery.value ? 0 : offset.value, nextQuery)
}
function onUserCreated() {
  void fetchPage(0, search.value.trim())
}
function openRename(user: SystemAdminUser) {
  if (!props.active || locked.value || loading.value) return
  usernameDraft.value = user.username
  identityAction.value = { kind: 'rename', user }
}
function openDelete(user: SystemAdminUser) {
  if (!props.active || locked.value || loading.value || user.is_system_admin || user.id === authStore.currentUserId) return
  identityAction.value = { kind: 'delete', user }
}
function closeIdentityAction() {
  if (busyId.value === null) identityAction.value = null
}
async function submitIdentityAction() {
  const action = identityAction.value
  if (!props.active || !action || busyId.value !== null) return
  if (action.kind === 'rename' ? !validUsername.value : action.user.id === authStore.currentUserId) return
  const { user, kind } = action
  busyId.value = user.id
  try {
    if (kind === 'rename') {
      const updated = await renameSystemUser(user.id, usernameDraft.value.trim())
      user.username = updated.username
      if (user.id === authStore.currentUserId) void authStore.refreshFromAuthMe().catch(() => {})
    } else {
      await softDeleteSystemUser(user.id)
      users.value = users.value.filter(row => row.id !== user.id)
    }
    identityAction.value = null
    const message = kind === 'rename' ? t('system.globalSettings.userList.renamedMsg') : t('system.globalSettings.userList.deletedMsg')
    MessagePlugin.success(message)
    announce(message)
  } catch (error) {
    MessagePlugin.error(errorMessage(error, 'system.globalSettings.userList.actionFailed'))
    return
  } finally { busyId.value = null }
  if (props.active) refreshUsers()
}
async function changeStatus(row: SystemAdminUser) {
  if (busyId.value || row.id === authStore.currentUserId) return
  busyId.value = row.id
  try {
    const response = await setUserStatus({ user_id: row.id, is_active: !row.is_active })
    row.is_active = response.is_active
    const message = t(row.is_active ? 'system.globalSettings.userList.enabledMsg' : 'system.globalSettings.userList.disabledMsg', { name: row.username })
    MessagePlugin.success(message)
    announce(message)
  } catch (error) { MessagePlugin.error(errorMessage(error, 'system.globalSettings.userList.actionFailed')) }
  finally { busyId.value = null; statusVisibleId.value = null }
}
async function changeRole(row: SystemAdminUser) {
  if (busyId.value || row.id === authStore.currentUserId) return
  busyId.value = row.id
  try {
    const updated = row.is_system_admin ? await revokeSystemAdmin(row.id) : await promoteUserToSystemAdmin({ user_id: row.id })
    row.is_system_admin = updated.is_system_admin
    const message = t(row.is_system_admin ? 'system.globalSettings.userList.promotedMsg' : 'system.globalSettings.userList.revokedMsg', { name: row.username })
    MessagePlugin.success(message)
    announce(message)
  } catch (error) { MessagePlugin.error(errorMessage(error, 'system.globalSettings.userList.roleFailed')) }
  finally { busyId.value = null; pendingRole.value = null }
}
watch(search, value => {
  clearSearchTimer()
  const nextQuery = value.trim()
  const effectiveQuery = inFlightQuery ?? appliedQuery.value
  if (nextQuery === effectiveQuery && !loadError.value) return
  if (inFlightQuery !== null) {
    requestSeq++
    inFlightQuery = null
    loading.value = false
  }
  if (!props.active) return
  if (nextQuery === '') {
    void fetchPage(0, '')
    return
  }
  searchTimer = setTimeout(() => {
    searchTimer = undefined
    if (!props.active) return
    void fetchPage(0, search.value.trim())
  }, SEARCH_DEBOUNCE_MS)
})
watch(() => locked.value || resetBusy.value, blocked => {
  if (!blocked && props.active && hasPendingSearch.value && searchTimer === undefined && !loading.value && !loadError.value) {
    void fetchPage(0, search.value.trim())
  }
})
watch(() => props.active, active => {
  if (active && !locked.value && !resetBusy.value) refreshUsers()
  if (!active) {
    clearSearchTimer()
    pendingRole.value = null
    statusVisibleId.value = null
    closeIdentityAction()
  }
}, { immediate: true })
onBeforeUnmount(() => {
  unmounted = true
  requestSeq++
  inFlightQuery = null
  clearSearchTimer()
})
</script>

<style scoped lang="less" src="./userManagement.less"></style>
<style lang="less">
.user-management-role-popup, .user-management-confirm-popup { z-index: 3050 !important; }
</style>
