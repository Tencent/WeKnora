<template>
  <div class="sandbox-settings">
    <div class="section-header">
      <div class="section-header__top">
        <div class="section-header__main">
          <div class="section-header__titlewrap">
            <h2>{{ $t('settings.sandbox.title') }}</h2>
            <t-popup placement="bottom-left" trigger="hover" show-arrow :overlay-inner-style="{ maxWidth: 'min(380px, calc(100vw - 64px))' }">
              <button type="button" class="hint-trigger"
                :aria-label="$t('settings.sandbox.pageHintTitle')">
                <t-icon name="help-circle" size="16px" />
              </button>
              <template #content>
                <div class="hint-popover">
                  <p class="hint-popover__title">{{ $t('settings.sandbox.pageHintTitle') }}</p>
                  <p class="hint-popover__text">{{ $t('settings.sandbox.pageHint') }}</p>
                  <a class="hint-popover__link" :href="sandboxGuideUrl" target="_blank" rel="noopener noreferrer">
                    {{ $t('settings.sandbox.viewClusterGuide') }}
                    <t-icon name="jump" size="14px" />
                  </a>
                </div>
              </template>
            </t-popup>
          </div>
        </div>
        <div class="header-actions">
          <t-button v-if="canCreateOnTab" variant="text" class="header-action" @click="openCreate">
            <template #icon><t-icon name="add" /></template>
            {{ $t('settings.sandbox.addConfig') }}
          </t-button>
        </div>
      </div>
      <p class="section-description">{{ $t('settings.sandbox.description') }}</p>
    </div>

    <!--
      Workspace-wide kill switch. It used to be a text button next to the type
      tabs, where it read as a filter action; as a labelled switch row it is
      clearly a persistent workspace setting instead.
    -->
    <div class="setting-row">
      <div class="setting-info">
        <label>{{ $t('settings.sandbox.scriptPolicyLabel') }}</label>
        <p class="desc">{{ $t('settings.sandbox.scriptPolicyDesc') }}</p>
      </div>
      <div class="setting-control">
        <!--
          Only switching execution off needs a confirmation, and binding :value
          one-way means the switch cannot flip until the change is accepted.
        -->
        <t-popconfirm v-if="!workspaceScriptsDisabled" theme="warning"
          :content="$t('settings.sandbox.disableScriptsConfirm')"
          :confirm-btn="{ content: $t('settings.sandbox.disableScripts'), theme: 'danger' }"
          :cancel-btn="{ content: $t('common.cancel') }" placement="left"
          @confirm="setScriptsDisabled(true)">
          <t-switch :value="true" :loading="policySaving" :disabled="policySaving" />
        </t-popconfirm>
        <t-switch v-else :value="false" :loading="policySaving" :disabled="policySaving"
          @change="setScriptsDisabled(false)" />
      </div>
    </div>

    <div class="sandbox-tabs-row">
      <t-tabs v-model="activeType" class="sandbox-type-tabs">
        <t-tab-panel value="all">
          <template #label>
            <span class="sandbox-tab-label"><t-icon name="view-list" size="16px" />
              {{ $t('common.all') }}<span class="sandbox-tab-count">{{ records.length }}</span>
            </span>
          </template>
        </t-tab-panel>
        <t-tab-panel v-for="type in backendTypes" :key="type" :value="type">
          <template #label>
            <span class="sandbox-tab-label"><SandboxBackendBadge :type="type" size="xs" />
              {{ backendLabel(type) }}<span class="sandbox-tab-count">{{ countByType(type) }}</span>
            </span>
          </template>
        </t-tab-panel>
      </t-tabs>
      <t-input v-model="searchQuery" clearable class="sandbox-search" :placeholder="$t('menu.search')"
        :aria-label="$t('menu.search')">
        <template #prefix-icon><t-icon name="search" size="16px" /></template>
      </t-input>
    </div>

    <div class="sandbox-list-scroll">
      <t-loading :loading="loading" size="small" class="sandbox-list-loading">
        <t-alert v-if="!loading && dockerTabDisabled && filteredRecords.length > 0" theme="warning"
          class="sandbox-docker-banner" :message="$t('settings.sandbox.dockerDisabledAlert')">
          <template #description><p>{{ $t('settings.sandbox.dockerDisabledHint') }}</p></template>
        </t-alert>
        <div v-if="!loading && dockerTabDisabled && filteredRecords.length === 0" class="sandbox-docker-disabled">
          <t-empty :description="$t('settings.sandbox.dockerDisabledAlert')" />
          <p class="sandbox-empty-hint">{{ $t('settings.sandbox.dockerDisabledHint') }}</p>
        </div>
        <div v-else-if="!loading && filteredRecords.length" class="sandbox-grid">
          <div v-for="record in filteredRecords" :key="record.id" class="sandbox-card"
            :class="[`sandbox-card--${record.sandbox_type}`, { 'sandbox-card--clickable': !isLegacyRecord(record) }]"
            :role="isLegacyRecord(record) ? undefined : 'button'"
            :tabindex="isLegacyRecord(record) ? undefined : 0"
            @click="openCard(record)" @keydown.enter.self="openCard(record)" @keydown.space.self.prevent="openCard(record)">
            <SandboxBackendBadge :type="record.sandbox_type" />
            <div class="sandbox-card__body">
              <div class="sandbox-card__header">
                <h3 class="sandbox-card__title" :title="record.name">{{ record.name }}</h3>
                <t-tag v-if="isLegacyRecord(record)" theme="warning" variant="light" size="small">
                  {{ $t('settings.sandbox.legacyConfig') }}
                </t-tag>
                <div class="sandbox-card__actions" @click.stop>
                  <t-dropdown
                    :options="cardMenu(record)"
                    placement="bottom-right"
                    attach="body"
                    trigger="click"
                    @click="(data: any) => onMenuAction(data.value, record)"
                  >
                    <t-button variant="text" shape="square" size="small" class="sandbox-card__more"
                      :aria-label="$t('modelCatalog.more')">
                      <t-icon name="ellipsis" />
                    </t-button>
                  </t-dropdown>
                </div>
              </div>
              <div class="sandbox-card__subtitle">
                <span class="sandbox-card__type">{{ backendLabel(record.sandbox_type) }}</span>
                <template v-if="record.description">
                  <span class="sandbox-card__sep">·</span>
                  <span class="sandbox-card__desc" :title="record.description">{{ record.description }}</span>
                </template>
              </div>
              <div v-if="targetSummary(record)" class="sandbox-card__url" :title="targetSummary(record)">
                {{ targetSummary(record) }}
              </div>
              <ul v-if="cardWarnings[record.id]?.length" class="sandbox-card__warnings">
                <li v-for="item in cardWarnings[record.id]" :key="item.key">
                  <t-icon name="error-circle" size="12px" />
                  <span>{{ item.text }}</span>
                </li>
              </ul>
            </div>
          </div>
        </div>
        <div v-else-if="!loading" class="sandbox-empty">
          <t-empty :description="$t(records.length === 0 ? 'settings.sandbox.noConfigs' : 'common.noResult')" />
        </div>
      </t-loading>
    </div>

    <SandboxConfigEditorDrawer v-model:visible="showEditor" :record="editingRecord"
      :preset-type="createPresetType"
      @saved="load" />

    <!--
      Same SettingDrawer chrome as the skill editor. The list is chat sessions
      that still hold a live sandbox for this config — their titles often look
      like skill names, so the section label has to say "session".
    -->
    <SettingDrawer
      v-model:visible="showInventory"
      :title="$t('settings.sandbox.inventoryTitle')"
      :description="inventorySubtitle"
      width="400px"
      :resizable="false"
      storage-key="setting-drawer:width:sandbox-inventory"
      :hide-footer="inventoryNotice !== 'unverifiable'"
    >
      <t-loading :loading="inventoryLoading" size="small">
        <div v-if="inventoryNotice === 'blocked'" class="inventory-banner">
          <t-alert theme="warning"
            :message="$t('settings.sandbox.sandboxesStillLive', { count: inventory?.sandbox_count ?? 0 })">
            <template #description>
              <p>{{ $t('settings.sandbox.blockedHint') }}</p>
              <p v-if="inventory?.user_sandbox_count" class="section-help">
                {{ $t('settings.sandbox.userSandboxesInInventory', { count: inventory.user_sandbox_count }) }}
              </p>
            </template>
          </t-alert>
        </div>
        <div v-else-if="inventory?.unverifiable" class="inventory-banner">
          <t-alert theme="warning" :message="$t('settings.sandbox.inventoryUnverifiableHint')" />
        </div>

        <section class="setting-drawer__section inventory-section">
          <h4 class="setting-drawer__section-title">{{ $t('settings.sandbox.inventorySessions') }}</h4>
          <ul v-if="inventorySessions.length" class="inventory-list">
            <li v-for="id in inventorySessions" :key="id">
              <button type="button" class="inventory-row" @click="openSession(id)">
                <span class="inventory-row__text">
                  <span class="inventory-row__title" :title="id">{{ sessionTitle(id) }}</span>
                  <span class="inventory-row__meta">{{ $t('settings.sandbox.inventorySessionKind') }}</span>
                </span>
                <t-icon name="chevron-right" size="16px" />
              </button>
            </li>
          </ul>
          <p v-else-if="!inventoryLoading" class="inventory-empty">
            {{ $t('settings.sandbox.inventoryEmpty') }}
          </p>
        </section>

        <section v-if="inventoryAgents.length" class="setting-drawer__section inventory-section">
          <h4 class="setting-drawer__section-title">{{ $t('settings.sandbox.inventoryAgentsTitle') }}</h4>
          <p class="inventory-agents">{{ inventoryAgents.join('、') }}</p>
        </section>

        <section v-if="showUserSandboxes" class="setting-drawer__section inventory-section">
          <h4 class="setting-drawer__section-title">{{ $t('settings.sandbox.userSandboxesTitle') }}</h4>
          <div class="user-sandbox-table">
            <t-table
              row-key="digest"
              size="small"
              :data="userSandboxes"
              :columns="userSandboxColumns"
              :loading="userSandboxesLoading"
            >
              <template #owner="{ row }">
                {{ row.owner_id || $t('settings.sandbox.userSandboxOwnerOtherWorkspace') }}
              </template>
              <template #empty_since="{ row }">{{ formatSandboxTime(row.empty_since) }}</template>
              <template #reclaim_after="{ row }">{{ formatSandboxTime(row.reclaim_after) }}</template>
              <template #op="{ row }">
                <t-button
                  size="small"
                  theme="danger"
                  variant="text"
                  :loading="isReleasingUserSandbox(row)"
                  :disabled="isReleasingUserSandbox(row)"
                  @click="askRelease(row)"
                >
                  {{ $t('settings.sandbox.userSandboxRelease') }}
                </t-button>
              </template>
            </t-table>
          </div>
        </section>
      </t-loading>

      <!--
        Force delete only surfaces where its justification is on screen: the
        occupancy could not be verified, so the admin decides with the
        unverifiable warning above the button.
      -->
      <template v-if="inventoryNotice === 'unverifiable' && inventoryRecord" #footer-right>
        <t-popconfirm :key="drawerGen" theme="warning" :content="$t('settings.sandbox.forceDeleteConfirm')"
          :confirm-btn="{ content: $t('settings.sandbox.forceDelete'), theme: 'danger' }"
          :cancel-btn="{ content: $t('common.cancel') }" placement="top"
          @confirm="forceRemove(inventoryRecord)">
          <t-button theme="danger" :loading="deletingIds.has(inventoryRecord.id)"
            :disabled="deletingIds.has(inventoryRecord.id)">
            {{ $t('settings.sandbox.forceDelete') }}
          </t-button>
        </t-popconfirm>
      </template>
    </SettingDrawer>

    <t-dialog
      v-model:visible="releaseDialogVisible"
      :header="$t('settings.sandbox.userSandboxRelease')"
      :confirm-btn="{
        content: $t('settings.sandbox.userSandboxRelease'),
        theme: 'danger',
        loading: releasing,
      }"
      :cancel-btn="$t('common.cancel')"
      @confirm="confirmRelease"
    >
      <p class="user-sandbox-release-confirm">{{ $t('settings.sandbox.userSandboxReleaseConfirm') }}</p>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import SandboxConfigEditorDrawer from '@/components/SandboxConfigEditorDrawer.vue'
import SandboxBackendBadge from '@/components/settings/SandboxBackendBadge.vue'
import SettingDrawer from '@/components/settings/SettingDrawer.vue'
import { useConfirmDelete } from '@/components/settings/useConfirmDelete'
import { getSession } from '@/api/chat/index'
import { useDeploymentCapabilitiesStore } from '@/stores/deploymentCapabilities'
import { formatStringDate } from '@/utils'
import { docsUrl } from '@/utils/docsUrl'
import { matchesResourceQuery } from '@/utils/resourceListSearch'
import {
  deleteSandboxConfig,
  getSandboxConfigInventory,
  isNamedSandboxBackend,
  listSandboxConfigs,
  listUserSandboxes,
  NAMED_SANDBOX_BACKEND_TYPES,
  parseSandboxConflict,
  releaseUserSandbox,
  setSandboxWorkspacePolicy,
  type SandboxConfigRecord,
  type SandboxInventory,
  type UserSandbox,
} from '@/api/system'

const { t } = useI18n()
const router = useRouter()
const confirmDelete = useConfirmDelete()
const deploymentCapabilities = useDeploymentCapabilitiesStore()

let isUnmounted = false
let listSeq = 0
let policySeq = 0
// Only a successful save supersedes the policy from an earlier list request.
let policyAppliedSeq = 0
const drawerGen = ref(0)
let inventoryReqSeq = 0
let userSandboxesSeq = 0
let sessionTitlesSeq = 0
let releaseTicket = 0
let deleteConfirmSeq = 0
let activeDeleteDialog: { hide?: () => void; destroy?: () => void } | null = null
let activeReleaseCtx: {
  gen: number
  ticket: number
  configId: string
  digest: string
  allocationMode?: string
} | null = null

const dockerBackendEnabled = computed(() =>
  deploymentCapabilities.isSupported('settings.sandbox.docker'),
)

const sandboxGuideUrl = docsUrl('sandboxDeployment')

const backendTypes = [...NAMED_SANDBOX_BACKEND_TYPES]

const dockerTabDisabled = computed(() =>
  activeType.value === 'docker' && !dockerBackendEnabled.value,
)

const canCreateOnTab = computed(() => !dockerTabDisabled.value)

const createPresetType = computed(() => {
  if (activeType.value === 'all') return ''
  if (dockerTabDisabled.value) return ''
  return activeType.value
})

const loading = ref(false)
const policySaving = ref(false)
const workspaceScriptsDisabled = ref(false)
const records = ref<SandboxConfigRecord[]>([])
const activeType = ref<string>('all')
const searchQuery = ref('')

const showEditor = ref(false)
const editingRecord = ref<SandboxConfigRecord | null>(null)

const showInventory = ref(false)
const inventoryLoading = ref(false)
const inventory = ref<SandboxInventory | null>(null)
const inventoryRecord = ref<SandboxConfigRecord | null>(null)
// Why the drawer is open: a plain look, or a delete the server refused.
const inventoryNotice = ref<'' | 'blocked' | 'unverifiable'>('')
// Agent names per config, filled in when a delete confirmation opens.
const deleteAgents = ref<Record<string, string[]>>({})
const deletingIds = ref(new Set<string>())

const backendLabel = (value: string) => t(`settings.sandbox.backends.${value}`)

const isLegacyRecord = (record: SandboxConfigRecord) => !isNamedSandboxBackend(record.sandbox_type)

const filteredRecords = computed(() => {
  const base = activeType.value === 'all'
    ? records.value
    : records.value.filter((r) => r.sandbox_type === activeType.value)
  return base.filter((record) => matchesResourceQuery({
    name: record.name,
    description: `${record.description || ''} ${backendLabel(record.sandbox_type)} ${targetSummary(record)}`,
  }, searchQuery.value))
})

const countByType = (type: string) =>
  records.value.filter((r) => r.sandbox_type === type && isNamedSandboxBackend(r.sandbox_type)).length

type CardMenuOption = { content: string; value: string; theme?: 'error' }

// Card click opens the connection editor. Skills live on their own settings page.
const cardMenu = (record: SandboxConfigRecord): CardMenuOption[] => {
  if (isLegacyRecord(record)) {
    return [{ content: t('common.delete'), value: 'delete', theme: 'error' }]
  }
  const options: CardMenuOption[] = [
    { content: t('common.edit'), value: 'edit' },
  ]
  if (record.sandbox_type === 'cube' || record.sandbox_type === 'e2b') {
    options.push({ content: t('settings.sandbox.viewSandboxes'), value: 'inventory' })
  }
  options.push({ content: t('common.delete'), value: 'delete', theme: 'error' })
  return options
}

const inventorySubtitle = computed(() => {
  const record = inventoryRecord.value
  if (!record) return ''
  return `${record.name} · ${backendLabel(record.sandbox_type)}`
})

const inventorySessions = computed(() => inventory.value?.session_ids || [])
const inventoryAgents = computed(() => inventory.value?.agent_names || [])
const showUserSandboxes = computed(() => inventoryRecord.value?.config?.allocation_mode === 'user')
const userSandboxes = ref<UserSandbox[]>([])
const userSandboxesLoading = ref(false)
const releaseTarget = ref<UserSandbox | null>(null)
const releaseDialogVisible = ref(false)
const releasing = ref(false)
const releasingKeys = ref(new Set<string>())
const userSandboxColumns = computed(() => [
  { colKey: 'owner', title: t('settings.sandbox.userSandboxOwner'), ellipsis: true, minWidth: 120 },
  { colKey: 'live_sessions', title: t('settings.sandbox.userSandboxLiveSessions'), width: 88 },
  { colKey: 'empty_since', title: t('settings.sandbox.userSandboxEmptySince'), width: 160 },
  { colKey: 'reclaim_after', title: t('settings.sandbox.userSandboxReclaimAfter'), width: 160 },
  { colKey: 'op', title: t('settings.sandbox.userSandboxRelease'), width: 80 },
])

function invalidateInventoryDrawer() {
  ++drawerGen.value
  ++inventoryReqSeq
  ++userSandboxesSeq
  ++sessionTitlesSeq
  ++releaseTicket
  activeReleaseCtx = null
  releaseDialogVisible.value = false
  releaseTarget.value = null
  releasing.value = false
  inventoryLoading.value = false
  userSandboxesLoading.value = false
}

// Invalidate on close even when another drawer or dialog opens in the same tick.
watch(showInventory, (visible) => {
  if (!visible) invalidateInventoryDrawer()
}, { flush: 'sync' })

watch(releaseDialogVisible, (visible) => {
  if (visible) return
  ++releaseTicket
  activeReleaseCtx = null
  releaseTarget.value = null
  releasing.value = false
}, { flush: 'sync' })

function formatSandboxTime(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return formatStringDate(value)
}

function isUserSandboxBusy(err: unknown): boolean {
  if (typeof err !== 'object' || err === null) return false
  const body = err as { status?: number; error?: unknown; $httpStatus?: number }
  return body.status === 409 || body.$httpStatus === 409 || body.error === 'USER_SANDBOX_BUSY'
}

async function loadUserSandboxes(
  configId: string,
  gen = drawerGen.value,
  allocationMode: string | undefined = inventoryRecord.value?.config?.allocation_mode,
) {
  if (isUnmounted || gen !== drawerGen.value) return
  const seq = ++userSandboxesSeq
  if (allocationMode !== 'user') {
    userSandboxes.value = []
    userSandboxesLoading.value = false
    return
  }
  userSandboxesLoading.value = true
  try {
    const res = await listUserSandboxes(configId)
    if (isUnmounted || gen !== drawerGen.value || seq !== userSandboxesSeq) return
    userSandboxes.value = res?.data || []
  } catch (e: any) {
    if (isUnmounted || gen !== drawerGen.value || seq !== userSandboxesSeq) return
    userSandboxes.value = []
    MessagePlugin.error(e?.message || t('settings.sandbox.inventoryFailed'))
  } finally {
    if (!isUnmounted && gen === drawerGen.value && seq === userSandboxesSeq) {
      userSandboxesLoading.value = false
    }
  }
}

function isReleasingUserSandbox(row: UserSandbox): boolean {
  const record = inventoryRecord.value
  return !!record && releasingKeys.value.has(`${record.id}:${row.digest}`)
}

function askRelease(row: UserSandbox) {
  const record = inventoryRecord.value
  if (isUnmounted || !record || !showInventory.value) return
  if (releasingKeys.value.has(`${record.id}:${row.digest}`)) return
  const ticket = ++releaseTicket
  activeReleaseCtx = {
    gen: drawerGen.value,
    ticket,
    configId: record.id,
    digest: row.digest,
    allocationMode: record.config?.allocation_mode,
  }
  releaseTarget.value = row
  releasing.value = false
  releaseDialogVisible.value = true
}

async function confirmRelease() {
  const ctx = activeReleaseCtx
  if (isUnmounted || !ctx || !releaseDialogVisible.value || ctx.gen !== drawerGen.value || ctx.ticket !== releaseTicket) return
  const key = `${ctx.configId}:${ctx.digest}`
  if (releasing.value || releasingKeys.value.has(key)) return

  releasingKeys.value.add(key)
  releasing.value = true
  try {
    try {
      await releaseUserSandbox(ctx.configId, ctx.digest)
    } catch (e: any) {
      if (isUserSandboxBusy(e)) {
        MessagePlugin.warning(t('settings.sandbox.userSandboxBusy'))
      } else {
        MessagePlugin.error(e?.message || t('common.operationFailed'))
      }
      return
    }

    MessagePlugin.success(t('common.success'))
    if (isUnmounted || drawerGen.value !== ctx.gen) return
    if (releaseTicket === ctx.ticket) {
      releaseDialogVisible.value = false
      releaseTarget.value = null
    }
    await Promise.all([
      refreshInventory(ctx.configId, ctx.gen),
      loadUserSandboxes(ctx.configId, ctx.gen, ctx.allocationMode),
    ])
  } finally {
    releasingKeys.value.delete(key)
    if (!isUnmounted && releaseTicket === ctx.ticket && drawerGen.value === ctx.gen) {
      releasing.value = false
    }
  }
}

async function refreshInventory(configId: string, gen: number) {
  if (isUnmounted || gen !== drawerGen.value) return
  const seq = ++inventoryReqSeq
  try {
    const res = await getSandboxConfigInventory(configId)
    if (isUnmounted || gen !== drawerGen.value || seq !== inventoryReqSeq) return
    inventory.value = res?.data || inventory.value
    await loadSessionTitles(inventory.value?.session_ids || [], gen)
  } catch (e: any) {
    if (isUnmounted || gen !== drawerGen.value || seq !== inventoryReqSeq) return
    MessagePlugin.error(e?.message || t('settings.sandbox.inventoryFailed'))
  } finally {
    // A refresh can supersede the initial inventory load while its child reads are pending.
    if (!isUnmounted && gen === drawerGen.value && seq === inventoryReqSeq) inventoryLoading.value = false
  }
}

const sessionTitles = ref<Record<string, string>>({})

function sessionTitle(id: string) {
  const title = sessionTitles.value[id]
  if (title) return title
  return t('settings.sandbox.inventoryUntitledSession')
}

async function loadSessionTitles(ids: string[], gen = drawerGen.value) {
  if (isUnmounted || gen !== drawerGen.value) return
  const seq = ++sessionTitlesSeq
  const unique = [...new Set(ids.filter(Boolean))]
  if (!unique.length) {
    sessionTitles.value = {}
    return
  }
  const next: Record<string, string> = {}
  await Promise.all(unique.map(async (id) => {
    try {
      const res: any = await getSession(id)
      next[id] = String(res?.data?.title || '').trim()
    } catch {
      next[id] = ''
    }
  }))
  if (!isUnmounted && gen === drawerGen.value && seq === sessionTitlesSeq) sessionTitles.value = next
}

function openSession(id: string) {
  showInventory.value = false
  router.push(`/platform/chat/${encodeURIComponent(id)}`)
}

// The endpoint host is what tells two configs of the same backend apart at a
// glance, which is the whole point of allowing several of them.
function endpointHost(record: SandboxConfigRecord): string {
  const raw = record.config?.e2b?.api_url || record.config?.cube?.api_url || ''
  if (!raw) return ''
  try {
    return new URL(raw).host
  } catch {
    return raw
  }
}

// Agent references never block deletion, but the admin has to see which agents
// will start failing — otherwise the breakage is discovered mid-conversation.
// The lookup happens when the confirmation opens, so the warning appears in the
// same popup without every card probing its backend on page load.
function deleteConfirmText(record: SandboxConfigRecord): string {
  const agents = deleteAgents.value[record.id]
  if (agents?.length) {
    return t('settings.sandbox.confirmDeleteWithAgents', {
      name: record.name,
      agents: t('settings.sandbox.affectedAgents', { names: agents.join('、') }) + ' ',
    })
  }
  return t('settings.sandbox.confirmDelete', { name: record.name })
}

function openCreate() {
  if (!canCreateOnTab.value) return
  editingRecord.value = null
  showEditor.value = true
}

function openEdit(record: SandboxConfigRecord) {
  if (isLegacyRecord(record)) return
  editingRecord.value = record
  showEditor.value = true
}

function openCard(record: SandboxConfigRecord) {
  openEdit(record)
}

// What this config actually points at: the remote host or the container image.
// Two configs of the same backend are told apart by it.
function targetSummary(record: SandboxConfigRecord): string {
  if (record.sandbox_type === 'docker') {
    return record.config?.docker?.image || ''
  }
  return endpointHost(record)
}

interface CardWarning {
  key: string
  text: string
}

const REMOTE_BACKENDS = new Set(['cube', 'e2b'])

// Cards only surface blockers: healthy defaults (template present, timeout,
// TTL, env count) belong in the editor, not on every tile. Nothing here
// probes a provider; liveness stays behind the card menu.
const cardWarnings = computed<Record<string, CardWarning[]>>(() => {
  const map: Record<string, CardWarning[]> = {}
  for (const record of records.value) {
    map[record.id] = buildCardWarnings(record)
  }
  return map
})

function buildCardWarnings(record: SandboxConfigRecord): CardWarning[] {
  const warnings: CardWarning[] = []
  const config = record.config || {}
  const remote = config.cube || config.e2b

  if (REMOTE_BACKENDS.has(record.sandbox_type)) {
    if (!remote?.template_id?.trim()) {
      warnings.push({
        key: 'template',
        text: t('settings.sandbox.templateNotConfigured'),
      })
    }
    // Cube API keys are optional; only E2B fails at runtime without one.
    if (record.sandbox_type === 'e2b' && !remote?.api_key?.trim()) {
      warnings.push({
        key: 'credential',
        text: t('settings.sandbox.cardCredentialMissing'),
      })
    }
  }
  if (record.sandbox_type === 'docker' && !dockerBackendEnabled.value) {
    warnings.push({
      key: 'docker-disabled',
      text: t('settings.sandbox.dockerDisabledCard'),
    })
  }
  if (record.sandbox_type === 'docker' && !config.docker?.image?.trim()) {
    warnings.push({
      key: 'image',
      text: t('settings.sandbox.imageNotConfigured'),
    })
  }
  return warnings
}

async function load() {
  if (isUnmounted) return
  const seq = ++listSeq
  const pApplied = policyAppliedSeq
  loading.value = true
  try {
    const res = await listSandboxConfigs()
    if (isUnmounted || seq !== listSeq) return
    records.value = res?.data || []
    if (!policySaving.value && pApplied === policyAppliedSeq) {
      workspaceScriptsDisabled.value = res?.workspace_scripts_disabled === true
    }
  } catch (e: any) {
    if (!isUnmounted && seq === listSeq) MessagePlugin.error(e?.message || t('settings.sandbox.loadFailed'))
  } finally {
    if (!isUnmounted && seq === listSeq) loading.value = false
  }
}

async function setScriptsDisabled(disabled: boolean) {
  if (isUnmounted || policySaving.value) return
  policySaving.value = true
  const pSeq = ++policySeq
  try {
    const res = await setSandboxWorkspacePolicy(disabled)
    if (!isUnmounted && pSeq === policySeq) {
      ++policyAppliedSeq
      workspaceScriptsDisabled.value = res?.workspace_scripts_disabled === true
    }
    MessagePlugin.success(
      disabled ? t('settings.sandbox.scriptsDisabled') : t('settings.sandbox.scriptsEnabled'),
    )
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('settings.sandbox.policySaveFailed'))
  } finally {
    if (pSeq === policySeq) policySaving.value = false
  }
}

async function onMenuAction(action: string, record: SandboxConfigRecord) {
  if (action === 'edit') {
    openEdit(record)
    return
  }
  if (action === 'inventory') {
    await openInventory(record)
    return
  }
  if (action === 'delete') {
    void confirmRemove(record)
  }
}

async function confirmRemove(record: SandboxConfigRecord) {
  if (isUnmounted || deletingIds.value.has(record.id)) return
  const seq = ++deleteConfirmSeq
  closeDeleteDialog()

  let agents: string[] = []
  try {
    const res = await getSandboxConfigInventory(record.id)
    agents = res?.data?.agent_names || []
  } catch {
    // An unreachable backend must not stop the admin from trying to delete.
  }
  if (isUnmounted || seq !== deleteConfirmSeq || deletingIds.value.has(record.id)) return
  deleteAgents.value = { ...deleteAgents.value, [record.id]: agents }
  activeDeleteDialog = confirmDelete({
    body: deleteConfirmText(record),
    onConfirm: () => {
      if (!isUnmounted && seq === deleteConfirmSeq) return removeRecord(record)
    },
  })
}

function closeDeleteDialog() {
  const dialog = activeDeleteDialog
  activeDeleteDialog = null
  try {
    dialog?.hide?.()
  } catch {}
  try {
    dialog?.destroy?.()
  } catch {}
}

async function openInventory(record: SandboxConfigRecord) {
  if (isUnmounted) return
  invalidateInventoryDrawer()
  const gen = ++drawerGen.value
  const reqSeq = ++inventoryReqSeq
  const configId = record.id
  const allocationMode = record.config?.allocation_mode
  inventoryRecord.value = record
  inventoryNotice.value = ''
  showInventory.value = true
  inventoryLoading.value = true
  inventory.value = null
  sessionTitles.value = {}
  userSandboxes.value = []
  try {
    const res = await getSandboxConfigInventory(configId)
    if (isUnmounted || gen !== drawerGen.value || reqSeq !== inventoryReqSeq) return
    inventory.value = res?.data || null
    await Promise.all([
      loadSessionTitles(inventory.value?.session_ids || [], gen),
      loadUserSandboxes(configId, gen, allocationMode),
    ])
  } catch (e: any) {
    if (isUnmounted || gen !== drawerGen.value || reqSeq !== inventoryReqSeq) return
    MessagePlugin.error(e?.message || t('settings.sandbox.inventoryFailed'))
    showInventory.value = false
  } finally {
    if (!isUnmounted && gen === drawerGen.value && reqSeq === inventoryReqSeq) inventoryLoading.value = false
  }
}

async function removeRecord(record: SandboxConfigRecord, force = false) {
  const configId = record.id
  if (isUnmounted || deletingIds.value.has(configId)) return
  deletingIds.value.add(configId)
  try {
    try {
      await deleteSandboxConfig(configId, force)
    } catch (e: any) {
      const refusal = parseSandboxConflict(e)
      // Both refusals explain the occupancy in the drawer. Only unverifiable
      // occupancy can be overridden because known sandboxes would be orphaned.
      if (!isUnmounted && refusal?.code === 'sandboxes_still_live') {
        showRefusal(record, 'blocked', refusal.inventory)
      } else if (!isUnmounted && refusal?.code === 'sandbox_inventory_unverifiable') {
        showRefusal(record, 'unverifiable', refusal.inventory)
      } else {
        MessagePlugin.error(e?.message || t('settings.sandbox.deleteFailed'))
      }
      return
    }

    MessagePlugin.success(t('settings.sandbox.deleted'))
    if (isUnmounted) return
    if (showInventory.value && inventoryRecord.value?.id === configId) showInventory.value = false
    await load()
  } finally {
    deletingIds.value.delete(configId)
  }
}

function showRefusal(
  record: SandboxConfigRecord,
  notice: 'blocked' | 'unverifiable',
  inv?: SandboxInventory,
) {
  if (isUnmounted) return
  invalidateInventoryDrawer()
  const gen = ++drawerGen.value
  const configId = record.id
  const allocationMode = record.config?.allocation_mode
  inventoryRecord.value = record
  inventoryNotice.value = notice
  inventory.value = inv || { sandbox_count: 0, unverifiable: notice === 'unverifiable' }
  inventoryLoading.value = false
  sessionTitles.value = {}
  userSandboxes.value = []
  userSandboxesLoading.value = false
  showInventory.value = true
  void loadSessionTitles(inventory.value.session_ids || [], gen)
  void loadUserSandboxes(configId, gen, allocationMode)
}

async function forceRemove(record: SandboxConfigRecord) {
  if (isUnmounted || !showInventory.value || inventoryRecord.value?.id !== record.id || inventoryNotice.value !== 'unverifiable') return
  await removeRecord(record, true)
}

onMounted(async () => {
  await deploymentCapabilities.ensureLoaded()
  if (isUnmounted) return
  void load()
})

onBeforeUnmount(() => {
  isUnmounted = true
  ++listSeq
  ++policySeq
  ++deleteConfirmSeq
  invalidateInventoryDrawer()
  closeDeleteDialog()
})
</script>

<style lang="less" scoped>
@import (reference) '@/components/css/settings-section.less';
@import (reference) '@/components/css/provider-card.less';

.sandbox-settings { .settings-list-page(); container-type: inline-size; }
.section-header { .settings-section-header(); flex-shrink: 0; margin-bottom: 20px; }
.section-header__main { min-width: 0; }
.section-header__top { margin-bottom: 8px; padding-right: 28px; }
.section-header__titlewrap {
  display: flex; align-items: center; gap: 6px;
  h2 { margin-bottom: 0; }
}
.header-actions { display: flex; align-items: center; gap: 12px; flex-shrink: 0; }
.header-action { .settings-list-action(); }
.hint-popover__link {
  display: inline-flex; align-items: center; align-self: flex-start; gap: 5px; margin-top: 4px;
  color: var(--td-brand-color); font-size: var(--app-text-sm); text-decoration: none;
  &:hover { color: var(--td-brand-color-hover); text-decoration: underline; }
}
.hint-trigger { .settings-title-help(); }
.hint-popover { display: flex; flex-direction: column; gap: 4px; max-width: 340px; }
.hint-popover__title { margin: 0; color: var(--td-text-color-primary); font-size: var(--app-text-md); font-weight: 600; }
.hint-popover__text { margin: 0; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); line-height: 1.55; }
.setting-row {
  display: flex; align-items: center; justify-content: space-between; gap: 24px;
  flex-shrink: 0; padding: 14px 16px; margin-bottom: 16px;
  border: 1px solid var(--td-component-stroke); border-radius: var(--app-radius-lg);
  background: var(--td-bg-color-container);
}
.setting-info {
  .setting-info(); max-width: none;
  label { font-size: var(--app-text-md); }
  .desc { font-size: var(--app-text-sm); }
}
.setting-control { display: flex; align-items: center; flex-shrink: 0; }
.sandbox-tabs-row {
  display: flex; align-items: center; gap: 20px; flex-shrink: 0;
  border-bottom: 1px solid var(--td-component-stroke);
}
.sandbox-type-tabs {
  flex: 1; min-width: 0; background: transparent;
  :deep(.t-tabs__nav-item) { height: 44px; margin-right: 24px; font-size: var(--app-text-base); }
  :deep(.t-tabs__nav-item-wrapper) { margin: 0; padding: 0 2px; }
  :deep(.t-tabs__nav-item:not(.t-is-disabled):hover .t-tabs__nav-item-wrapper) { background: transparent; }
  :deep(.t-tabs__nav-container.t-is-top::after),
  :deep(.t-tabs__bar), :deep(.t-tabs__content), :deep(.t-tabs__operations) { display: none; }
  :deep(.t-tabs__nav-scroll) { overflow-x: auto; scrollbar-width: none; }
  :deep(.t-tabs__nav-item.t-is-active) {
    color: var(--td-text-color-primary); text-shadow: none;
    .t-icon { color: var(--td-brand-color); }
    .sandbox-tab-count { color: var(--td-brand-color); background: var(--td-brand-color-light); }
    &::after {
      content: ''; position: absolute; bottom: 0; left: 0; right: 0; height: 2px;
      background: var(--td-brand-color); border-radius: var(--app-radius-pill);
    }
  }
}
.sandbox-tab-label {
  display: inline-flex; align-items: center; gap: 6px;
  :deep(.sandbox-badge) { background: transparent; }
}
.sandbox-tab-count {
  min-width: 20px; height: 20px; padding: 0 6px; box-sizing: border-box;
  border-radius: var(--app-radius-pill); background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary); font-size: var(--app-text-xs); line-height: 20px;
  text-align: center; font-variant-numeric: tabular-nums;
}
.sandbox-search {
  flex: 0 0 240px;
  width: 240px;
  :deep(.t-input) { border-radius: var(--app-radius-sm); }
}
.sandbox-list-scroll { flex: 1; min-height: 0; overflow: auto; padding: 16px 0 28px; }
.sandbox-list-loading { display: block; min-height: 160px; }
.sandbox-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr));
  gap: 12px;
}
.sandbox-card {
  .provider-card();
  &--clickable { .provider-card-interactive(); }
}
.sandbox-empty { padding: 40px 16px; }
.sandbox-card__body {
  .provider-card-body();
}

.sandbox-card__header {
  .provider-card-header();
}

.sandbox-card__title {
  .provider-card-title();
}

.sandbox-card__subtitle {
  .provider-card-subtitle();
}

.sandbox-card__type {
  font-weight: 500;
}

.sandbox-card__sep {
  color: var(--td-text-color-placeholder);
}

.sandbox-card__desc {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
}

.sandbox-card__url {
  font-family: ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace;
  font-size: var(--app-text-xs);
  line-height: 1.4;
  color: var(--td-text-color-placeholder);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  min-width: 0;
}

.sandbox-card__warnings {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 8px;
  margin: 2px 0 0;
  padding: 0;
  list-style: none;

  li {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--td-warning-color-7);
    font-size: var(--app-text-sm);
    line-height: 1.4;
  }
}

.sandbox-card__actions {
  flex-shrink: 0;
}

.sandbox-card__more {
  .provider-card-more();
}

.sandbox-card:hover .sandbox-card__more,
.sandbox-card:focus-within .sandbox-card__more,
.sandbox-card__actions:focus-within .sandbox-card__more {
  opacity: 1;
}

.sandbox-docker-banner { margin-bottom: 12px; }
.sandbox-docker-disabled { padding: 48px 16px 24px; text-align: center; }
.sandbox-empty-hint { margin: 8px 0 0; font-size: var(--app-text-md); color: var(--td-text-color-placeholder); }
@container (max-width: 760px) {
  .section-header__top { align-items: flex-start; flex-wrap: wrap; gap: 12px; }
  .sandbox-tabs-row { flex-wrap: wrap; gap: 0; }
  .sandbox-type-tabs { flex-basis: 100%; }
  .sandbox-search { flex: 1 1 100%; width: 100%; margin: 8px 0; }
}

.inventory-banner {
  margin-bottom: 4px;
}

.inventory-list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.inventory-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  margin: 0;
  padding: 6px 8px;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;

  &:hover,
  &:focus-visible {
    background: var(--td-bg-color-container-hover);
  }

  &:focus-visible {
    outline: 2px solid var(--td-brand-color);
    outline-offset: 2px;
  }
}

.inventory-row__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.inventory-row__title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--td-text-color-primary);
  font-size: var(--app-text-md);
  line-height: 1.4;
}

.inventory-row__meta {
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  line-height: 1.4;
}

.inventory-row .t-icon {
  flex-shrink: 0;
  color: var(--td-text-color-placeholder);
}

.inventory-empty,
.inventory-agents {
  margin: 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-md);
  line-height: 1.5;
}

.section-help {
  margin: 8px 0 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  line-height: 1.5;
}

.user-sandbox-table {
  overflow-x: auto;
}

.user-sandbox-release-confirm {
  margin: 0;
  line-height: 1.5;
}
</style>

<style lang="less">
.setting-drawer .inventory-section.setting-drawer__section {
  padding: 0;
  gap: 8px;
  border-bottom: none;
  animation: none;
}
</style>
