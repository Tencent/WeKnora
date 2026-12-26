<template>
  <t-dialog
    :visible="visible"
    :header="t('agentUseAccess.title')"
    width="640px"
    :footer="false"
    :close-btn="!saving"
    :close-on-overlay-click="false"
    destroy-on-close
    class="agent-use-access-dialog"
    @close="requestClose"
  >
    <div class="aua">
      <div class="aua-agent">
        <t-icon name="lock-on" size="16px" />
        <span class="aua-agent-name">{{ agentLabel }}</span>
        <t-tag v-if="agent?.is_builtin" size="small" variant="light">{{ t('agentUseAccess.builtinTag') }}</t-tag>
      </div>
      <p class="aua-desc">{{ t('agentUseAccess.description') }}</p>

      <t-alert v-if="policyError" theme="error" class="aua-alert" :message="policyErrorText">
        <template #operation>
          <t-button size="small" variant="outline" :disabled="saving" @click="loadPolicy">
            {{ t('agentUseAccess.retry') }}
          </t-button>
        </template>
      </t-alert>

      <div v-if="policyLoading" class="aua-loading">
        <t-loading size="small" />
        <span>{{ t('agentUseAccess.loading') }}</span>
      </div>

      <template v-else-if="!policyError">
        <t-radio-group
          :value="mode"
          :disabled="saving"
          class="aua-mode-group"
          :aria-label="t('agentUseAccess.modeLabel')"
          @change="onModeChange"
        >
          <div class="aua-mode" :class="{ 'is-active': mode === 'workspace' }" @click="setMode('workspace')">
            <t-radio value="workspace" @click.stop />
            <div class="aua-mode-text">
              <strong>{{ t('agentUseAccess.mode.workspace') }}</strong>
              <small>{{ t('agentUseAccess.mode.workspaceDesc') }}</small>
            </div>
          </div>
          <div class="aua-mode" :class="{ 'is-active': mode === 'restricted' }" @click="setMode('restricted')">
            <t-radio value="restricted" @click.stop />
            <div class="aua-mode-text">
              <strong>{{ t('agentUseAccess.mode.restricted') }}</strong>
              <small>{{ t('agentUseAccess.mode.restrictedDesc') }}</small>
            </div>
          </div>
        </t-radio-group>

        <div v-if="mode === 'restricted'" class="aua-restricted">
          <section class="aua-section">
            <div class="aua-section-head">
              <span class="aua-section-title">{{ t('agentUseAccess.users.label') }}</span>
              <span class="aua-selected-count">{{ t('agentUseAccess.users.selected', { count: selectedIds.length }) }}</span>
            </div>
            <t-input
              v-model="memberQuery"
              class="aua-search"
              size="small"
              clearable
              :disabled="saving"
              :placeholder="t('agentUseAccess.users.searchPlaceholder')"
              :aria-label="t('agentUseAccess.users.searchPlaceholder')"
            >
              <template #prefix-icon>
                <t-icon name="search" />
              </template>
            </t-input>
            <div class="aua-member-list" :aria-busy="membersLoading ? 'true' : 'false'">
              <div v-if="membersLoading && members.length === 0" class="aua-members-state">
                <t-loading size="small" />
                <span>{{ t('agentUseAccess.loading') }}</span>
              </div>
              <t-alert v-else-if="membersError" theme="error" :message="t('agentUseAccess.users.loadFailed')">
                <template #operation>
                  <t-button size="small" variant="outline" :disabled="saving" @click="loadMembers(true)">
                    {{ t('agentUseAccess.retry') }}
                  </t-button>
                </template>
              </t-alert>
              <div v-else-if="members.length === 0" class="aua-members-state">
                {{ memberQuery.trim() ? t('agentUseAccess.users.noMatch') : t('agentUseAccess.users.empty') }}
              </div>
              <ul v-else class="aua-members">
                <li v-for="member in members" :key="member.user_id" class="aua-member">
                  <t-checkbox
                    :checked="selectedIds.includes(member.user_id)"
                    :disabled="saving"
                    @change="() => toggleUser(member.user_id)"
                  >
                    <span class="aua-member-identity">
                      <span class="aua-member-name">{{ member.username || member.email }}</span>
                      <span class="aua-member-email">{{ member.email }}</span>
                    </span>
                    <span class="aua-member-role">{{ memberRoleText(member.role) }}</span>
                  </t-checkbox>
                </li>
              </ul>
              <div v-if="membersHasMore && !membersError" class="aua-more">
                <t-button
                  variant="text"
                  size="small"
                  :loading="membersLoading"
                  :disabled="saving"
                  @click="loadMembers(false)"
                >
                  {{ t('agentUseAccess.users.loadMore') }}
                </t-button>
              </div>
            </div>
          </section>

          <section class="aua-section">
            <div class="aua-section-title">{{ t('agentUseAccess.roles.label') }}</div>
            <p class="aua-hint">{{ t('agentUseAccess.roles.hint') }}</p>
            <div class="aua-role-options">
              <t-checkbox
                :checked="selectedRoles.includes('viewer')"
                :disabled="saving"
                @change="() => toggleRole('viewer')"
              >
                {{ t('agentUseAccess.roles.viewer') }}
              </t-checkbox>
              <t-checkbox
                :checked="selectedRoles.includes('contributor')"
                :disabled="saving"
                @change="() => toggleRole('contributor')"
              >
                {{ t('agentUseAccess.roles.contributor') }}
              </t-checkbox>
            </div>
            <p class="aua-hint">{{ t('agentUseAccess.emptyAllowlistHint') }}</p>
          </section>

          <p class="aua-hint aua-admin-note">
            <t-icon name="info-circle" size="14px" />
            <span>{{ t('agentUseAccess.adminNote') }}</span>
          </p>
        </div>
      </template>

      <t-alert v-if="saveError" theme="error" class="aua-alert" :message="saveErrorText" />

      <div class="aua-footer">
        <t-button variant="outline" size="small" :disabled="saving" @click="requestClose">
          {{ t('common.cancel') }}
        </t-button>
        <t-button
          theme="primary"
          size="small"
          data-agent-use-access-action="save"
          :loading="saving"
          :disabled="saveDisabled"
          @click="handleSave"
        >
          {{ t('agentUseAccess.save') }}
        </t-button>
      </div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getAgentUseAccess, setAgentUseAccess, type AgentUseAccess, type AgentUseAccessRole } from '@/api/agent'
import { listMembers, type TenantMember, type TenantRole } from '@/api/tenant/members'
import { useAuthStore } from '@/stores/auth'
import {
  AGENT_USE_ACCESS_MAX_USERS,
  buildUseAccessPayload,
  normalizeUseAccessPolicy,
  useAccessErrorKey,
  type AgentUseAccessErrorKey,
} from './agentUseAccess'

interface UseAccessAgent {
  id: string
  name?: string
  is_builtin?: boolean
}

interface Props {
  visible: boolean
  agent?: UseAccessAgent | null
}

const props = withDefaults(defineProps<Props>(), { agent: null })
const emit = defineEmits<{
  (event: 'update:visible', value: boolean): void
  (event: 'saved', policy: AgentUseAccess): void
}>()

const { t } = useI18n()
const authStore = useAuthStore()

const MEMBER_PAGE_SIZE = 50
const ROLE_KEYS: Record<TenantRole, string> = {
  owner: 'tenantMember.role.owner',
  admin: 'tenantMember.role.admin',
  contributor: 'tenantMember.role.contributor',
  viewer: 'tenantMember.role.viewer',
}

const mode = ref<'workspace' | 'restricted'>('workspace')
const selectedIds = ref<string[]>([])
const selectedRoles = ref<AgentUseAccessRole[]>([])
const policyLoading = ref(false)
const policyError = ref<AgentUseAccessErrorKey | null>(null)
const saving = ref(false)
const saveError = ref<AgentUseAccessErrorKey | null>(null)

const members = ref<TenantMember[]>([])
const membersLoading = ref(false)
const membersError = ref(false)
const membersLoaded = ref(false)
const membersPage = ref(1)
const membersTotal = ref(0)
const memberQuery = ref('')
let searchTimer: ReturnType<typeof setTimeout> | null = null
let memberRequest = 0

const authStoreAny = authStore as unknown as { effectiveTenantId?: number | null; currentTenantId?: string | number | null }
const tenantId = computed(() => Number(authStoreAny.effectiveTenantId ?? authStoreAny.currentTenantId ?? 0))

const agentLabel = computed(() => props.agent?.name || props.agent?.id || '')
const membersHasMore = computed(() => members.value.length < membersTotal.value)
const saveDisabled = computed(() => {
  if (!props.agent || saving.value || policyLoading.value || policyError.value) return true
  if (mode.value === 'restricted' && selectedIds.value.length > AGENT_USE_ACCESS_MAX_USERS) return true
  return false
})

function errorText(key: AgentUseAccessErrorKey | null): string {
  switch (key) {
    case 'forbidden': return t('agentUseAccess.errors.forbidden')
    case 'notFound': return t('agentUseAccess.errors.notFound')
    case 'invalid': return t('agentUseAccess.errors.invalid')
    case 'unknown': return t('agentUseAccess.errors.unknown')
    default: return ''
  }
}
const policyErrorText = computed(() => errorText(policyError.value))
const saveErrorText = computed(() => errorText(saveError.value))

function memberRoleText(role: TenantRole): string {
  return t(ROLE_KEYS[role] ?? 'tenantMember.role.viewer')
}

function resetState() {
  mode.value = 'workspace'
  selectedIds.value = []
  selectedRoles.value = []
  policyError.value = null
  saveError.value = null
  members.value = []
  membersError.value = false
  membersLoaded.value = false
  membersPage.value = 1
  membersTotal.value = 0
  memberQuery.value = ''
  memberRequest++
}

async function loadPolicy() {
  if (!props.agent) return
  policyLoading.value = true
  policyError.value = null
  try {
    const response = await getAgentUseAccess(props.agent.id)
    const body = response as unknown as { data?: AgentUseAccess } & AgentUseAccess
    const policy = (body.data ?? body) as AgentUseAccess
    const state = normalizeUseAccessPolicy(policy)
    mode.value = state.mode
    selectedIds.value = state.userIds
    selectedRoles.value = state.roles
    if (state.mode === 'restricted') void ensureMembersLoaded()
  } catch (error) {
    policyError.value = useAccessErrorKey(error)
  } finally {
    policyLoading.value = false
  }
}

async function ensureMembersLoaded() {
  if (membersLoaded.value || membersLoading.value) return
  await loadMembers(true)
}

async function loadMembers(reset: boolean) {
  if (membersLoading.value) return
  if (!tenantId.value) {
    membersError.value = true
    return
  }
  const requestId = ++memberRequest
  const page = reset ? 1 : membersPage.value + 1
  membersLoading.value = true
  membersError.value = false
  try {
    const query = memberQuery.value.trim()
    const response = await listMembers(tenantId.value, {
      page,
      page_size: MEMBER_PAGE_SIZE,
      ...(query ? { q: query } : {}),
    })
    if (requestId !== memberRequest) return
    if (!response?.success || !response.data) throw new Error('member lookup failed')
    const incoming = (response.data.members || []).filter((member) => member.status === 'active')
    if (reset) {
      members.value = incoming
      membersPage.value = 1
    } else {
      const seen = new Set(members.value.map((member) => member.user_id))
      members.value = [...members.value, ...incoming.filter((member) => !seen.has(member.user_id))]
      membersPage.value = page
    }
    membersTotal.value = Number(response.data.total ?? members.value.length)
    membersLoaded.value = true
  } catch {
    if (requestId !== memberRequest) return
    if (reset) {
      members.value = []
      membersTotal.value = 0
    }
    membersError.value = true
  } finally {
    if (requestId === memberRequest) membersLoading.value = false
  }
}

function setMode(next: 'workspace' | 'restricted') {
  if (saving.value || mode.value === next) return
  mode.value = next
  saveError.value = null
  if (next === 'restricted') void ensureMembersLoaded()
}

function onModeChange(value: unknown) {
  if (value === 'workspace' || value === 'restricted') setMode(value)
}

function toggleUser(userId: string) {
  if (saving.value) return
  if (selectedIds.value.includes(userId)) {
    selectedIds.value = selectedIds.value.filter((id) => id !== userId)
  } else {
    if (selectedIds.value.length >= AGENT_USE_ACCESS_MAX_USERS) return
    selectedIds.value = [...selectedIds.value, userId]
  }
}

function toggleRole(role: AgentUseAccessRole) {
  if (saving.value) return
  selectedRoles.value = selectedRoles.value.includes(role)
    ? selectedRoles.value.filter((item) => item !== role)
    : [...selectedRoles.value, role]
}

function requestClose() {
  if (saving.value) return
  emit('update:visible', false)
}

async function handleSave() {
  if (!props.agent || saveDisabled.value || saving.value) return
  saveError.value = null
  saving.value = true
  try {
    const payload = buildUseAccessPayload({
      mode: mode.value,
      userIds: selectedIds.value,
      roles: selectedRoles.value,
    })
    const response = await setAgentUseAccess(props.agent.id, payload)
    const body = response as unknown as { data?: AgentUseAccess } & AgentUseAccess
    const saved = (body.data ?? body) as AgentUseAccess
    emit('saved', saved)
    MessagePlugin.success(t('agentUseAccess.saved'))
    emit('update:visible', false)
  } catch (error) {
    saveError.value = useAccessErrorKey(error)
  } finally {
    saving.value = false
  }
}

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    resetState()
    void loadPolicy()
  },
  { immediate: true },
)

watch(memberQuery, () => {
  if (mode.value !== 'restricted') return
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    void loadMembers(true)
  }, 250)
})

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
  memberRequest++
})
</script>

<style scoped>
.aua {
  display: flex;
  flex-direction: column;
  gap: 14px;
  color: var(--td-text-color-primary);
}

.aua-agent {
  display: flex;
  align-items: center;
  gap: 8px;
  font-weight: 600;
}

.aua-agent-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.aua-desc {
  margin: 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-md);
  line-height: 1.6;
}

.aua-alert {
  margin: 0;
}

.aua-loading {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 18px 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-md);
}

.aua-mode-group {
  display: grid;
  gap: 10px;
  width: 100%;
}

.aua-mode {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-md);
  cursor: pointer;
  transition: border-color var(--app-motion-base), background-color var(--app-motion-base);
}

.aua-mode.is-active {
  border-color: var(--td-brand-color);
  background: var(--td-brand-color-light);
}

.aua-mode-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: var(--app-text-md);
  line-height: 1.5;
}

.aua-mode-text strong {
  font-weight: 600;
}

.aua-mode-text small {
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.aua-restricted {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.aua-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.aua-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.aua-section-title {
  font-size: var(--app-text-md);
  font-weight: 600;
}

.aua-selected-count {
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.aua-search {
  width: 100%;
}

.aua-member-list {
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-md);
  max-height: 220px;
  overflow-y: auto;
  padding: 4px 12px;
}

.aua-members {
  list-style: none;
  margin: 0;
  padding: 0;
}

.aua-member {
  padding: 6px 0;
}

.aua-member :deep(.t-checkbox) {
  width: 100%;
  align-items: center;
}

.aua-member :deep(.t-checkbox__label) {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  flex: 1;
}

.aua-member-identity {
  display: flex;
  flex-direction: column;
  min-width: 0;
  line-height: 1.4;
}

.aua-member-name {
  font-size: var(--app-text-md);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.aua-member-email {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.aua-member-role {
  flex-shrink: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  padding: 0 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
}

.aua-members-state {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 16px 0;
  justify-content: center;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-md);
}

.aua-more {
  display: flex;
  justify-content: center;
  padding: 2px 0;
}

.aua-role-options {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 24px;
}

.aua-hint {
  margin: 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  line-height: 1.6;
}

.aua-admin-note {
  display: flex;
  align-items: center;
  gap: 6px;
}

.aua-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 4px;
}
</style>
