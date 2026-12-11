<script setup lang="ts">
import { DEFAULT_DATA_SOURCE_SCHEDULE, DEFAULT_DATA_SOURCE_SYNC_MODE } from '@/utils/dataSourceDefaults'
import { ref, computed, watch, nextTick, onBeforeUnmount } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { DynamicScroller, DynamicScrollerItem } from 'vue-virtual-scroller'
import {
  createDataSource,
  updateDataSource,
  triggerSync,
  validateConnection,
  probeResourceAccess,
  type ResourceAccessReport,
  validateCredentials,
  getConnectorTypes,
  listResources,
  listResourcePage,
  resolveResourceAncestors,
  resolveResources,
  deleteDataSource,
  putDataSourceCredentials,
  deleteDataSourceCredentials,
  switchDataSourceCredentialMode,
  type DataSource,
  type Resource,
  type UnresolvedResourceTarget,
} from '@/api/datasource'
import SettingDrawer from '@/components/settings/SettingDrawer.vue'
import DataSourceTypeIcon from './DataSourceTypeIcon.vue'
import { getDatasourceIconUrl } from './datasourceIcons'

const props = defineProps<{
  kbId: string
  dataSource: DataSource | null
}>()

const visible = defineModel<boolean>('visible', { default: false })
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()

const isEdit = computed(() => !!props.dataSource)
const step = ref(0)
const submitting = ref(false)

const probingResources = ref(false)
const resourceAccessReport = ref<ResourceAccessReport | null>(null)
let probeRun = 0
onBeforeUnmount(() => { probeRun++ })
watch(() => [visible.value, props.dataSource?.id, props.kbId], () => {
  probeRun++
  resourceAccessReport.value = null
  probingResources.value = false
}, { flush: 'sync' })

async function checkSelectedResourceAccess() {
  if (probingResources.value || !tempDsId.value || !selectedResourceIds.value.length ||
      selectedResourceIds.value.length > 20 || replaceCredentialsMode.value || feishuCredentialModeChanged.value) return
  const run = ++probeRun
  const id = tempDsId.value
  const ids = [...selectedResourceIds.value]
  probingResources.value = true
  resourceAccessReport.value = null
  try {
    const report = await probeResourceAccess(id, ids)
    if (run !== probeRun || id !== tempDsId.value || !visible.value) return
    resourceAccessReport.value = report
  } catch {
    if (run === probeRun) MessagePlugin.error(t('datasource.resourceAccess.failed'))
  } finally {
    if (run === probeRun) probingResources.value = false
  }
}

// In edit mode the credential "configured?" flag travels on the main
// DataSource response (DataSource.credentials.credentials.configured —
// server-side dto.DataSourceResponse.Credentials). True iff a credential
// map is currently stored server-side.
const credentialsConfigured = ref(false)

// "Replace credentials" mode toggle in edit. Defaults to false: a configured
// connector shows a small "Credentials configured ✓" line with Replace /
// Remove actions. Toggling Replace reveals the credential inputs so the
// user can type a new set. Untoggling discards anything typed.
const replaceCredentialsMode = ref(false)
const builtinConfluence = ref<{ enabled: boolean; base_url?: string }>({ enabled: false })
const loadingBuiltinConfluence = ref(false)
const usesSystemConfluence = computed(() => form.value.type === 'confluence' &&
  form.value.config.settings.credential_source === 'system')

const DEFAULT_FEISHU_DISPLAY_NAME = '文档小助手（CSBU知识库）'
const builtinFeishu = ref<{ enabled: boolean; display_name?: string }>({ enabled: false })
const loadingBuiltinFeishu = ref(false)
const originalFeishuSystemMode = ref(false)
// True once a credential-mode switch has been persisted for this edit. The
// switch neither changes resource_ids nor can be undone without destroying a
// secret, so a later save failure must be reported rather than mimed away.
const credentialModeCommitted = ref(false)

function isSystemFeishuConnector(type: string): boolean {
  return type === 'feishu' || type === 'feishu_drive'
}

const feishuPlatformAppDisplayName = computed(() =>
  (builtinFeishu.value.display_name || '').trim() || DEFAULT_FEISHU_DISPLAY_NAME,
)

const usesSystemFeishu = computed(() =>
  isSystemFeishuConnector(form.value.type) && form.value.config.settings.credential_source === 'system',
)

const feishuCredentialModeChanged = computed(() =>
  isEdit.value && isSystemFeishuConnector(form.value.type) && usesSystemFeishu.value !== originalFeishuSystemMode.value,
)

function cleanupTempDraftOnModeChange() {
  discardTargetPreviewDraft()
  if (!isEdit.value && tempDsId.value) {
    const staleId = tempDsId.value
    tempDsId.value = ''
    void deleteDataSource(staleId).catch(() => {})
  }
}

// Explicit-target state belongs to the platform-app credential mode. Switching
// away from it (or switching type) discards anything typed or resolved.
function resetFeishuTargets() {
  feishuTargetInput.value = ''
  feishuTargets.value = []
  feishuTargetError.value = ''
  loadingFeishuTargets.value = false
  restoringFeishuTargets.value = false
  feishuRestorePending.value = false
}

// seedFeishuTargetsFromSaved restores the saved selection as placeholders after
// a custom→system switch, so the targets the source already syncs stay visible
// (and the step-2 guard passes) instead of silently disappearing. Names resolve
// through the resolve API once the user acts on them.
function seedFeishuTargetsFromSaved() {
  const saved = form.value.config.resource_ids || []
  if (!isEdit.value || saved.length === 0) return
  feishuTargets.value = saved.map(id => ({
    resourceId: id,
    name: id,
    scopeType: id.includes(':') ? 'node' as const : 'space' as const,
    url: '',
    unavailable: false,
  }))
  syncFeishuSelection()
}

function useSystemConfluence() {
  const settings = { ...form.value.config.settings }
  for (const key of ['username', 'password', 'api_token', 'token', 'base_url', 'edition']) delete settings[key]
  settings.credential_source = 'system'
  form.value.config.settings = settings
  form.value.config.credentials = { credential_source: 'system' }
  replaceCredentialsMode.value = false
  pendingRemoveCredentials.value = false
  testResult.value = ''
  testErrorMsg.value = ''
}

function useSystemFeishu() {
  cleanupTempDraftOnModeChange()
  resetFeishuTargets()
  const settings = { ...form.value.config.settings }
  settings.credential_source = 'system'
  form.value.config.settings = settings
  form.value.config.credentials = { credential_source: 'system' }
  // Editing a source that already syncs wiki targets: keep them visible while
  // the persisted row is still in custom mode, so the same edit can add more.
  if (isEdit.value) seedFeishuTargetsFromSaved()
  replaceCredentialsMode.value = false
  pendingRemoveCredentials.value = false
  testErrorMsg.value = ''
  if (isEdit.value && originalFeishuSystemMode.value && credentialsConfigured.value && builtinFeishu.value.enabled) {
    testResult.value = 'success'
  } else {
    testResult.value = ''
  }
}

function useCustomFeishu() {
  cleanupTempDraftOnModeChange()
  resetFeishuTargets()
  const settings = { ...form.value.config.settings }
  delete settings.credential_source
  form.value.config.settings = settings
  form.value.config.credentials = {}
  replaceCredentialsMode.value = false
  pendingRemoveCredentials.value = false
  testErrorMsg.value = ''
  if (isEdit.value && !originalFeishuSystemMode.value && credentialsConfigured.value) {
    testResult.value = 'success'
  } else {
    testResult.value = ''
  }
}

// Whether the credential input section is interactive right now. In create
// mode it's always shown; in edit mode only when the user opted in to
// Replace, switched from system mode to custom mode, OR when nothing is
// configured yet.
const credentialsInputVisible = computed(() => {
  if (usesSystemConfluence.value || usesSystemFeishu.value) return false
  if (feishuCredentialModeChanged.value) return true
  if (!isEdit.value) return true
  if (!credentialsConfigured.value) return true
  return replaceCredentialsMode.value
})

function refreshCredentialsStatus() {
  // Re-derive from whatever the parent passed in props.dataSource. Called
  // when the dialog opens or props.dataSource is swapped; the parent is
  // expected to re-fetch the data source list after credential mutations
  // so the new metadata flows in here automatically.
  if (!isEdit.value || !props.dataSource) {
    credentialsConfigured.value = false
    return
  }
  credentialsConfigured.value =
    props.dataSource.credentials?.credentials?.configured === true
}

// Single-click remove with toast feedback. Mirrors the CredentialResource
// component's UX: the secret is irrecoverable client-side either way, so a
// modal confirm just adds friction. The danger-themed button is the deterrent.
const pendingRemoveCredentials = ref(false)
const removingCredentials = ref(false)

function requestRemoveCredentials() {
  pendingRemoveCredentials.value = true
}

function cancelPendingRemoveCredentials() {
  pendingRemoveCredentials.value = false
}

async function confirmRemoveCredentials() {
  if (!props.dataSource?.id) return
  removingCredentials.value = true
  try {
    await deleteDataSourceCredentials(props.dataSource.id)
    credentialsConfigured.value = false
    replaceCredentialsMode.value = false
    pendingRemoveCredentials.value = false
    form.value.config.credentials = {}
    MessagePlugin.success(t('credential.removedToast'))
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('credential.removeFailed'))
  } finally {
    removingCredentials.value = false
  }
}

function cancelReplaceCredentials() {
  replaceCredentialsMode.value = false
  pendingRemoveCredentials.value = false
  form.value.config.credentials = {}
  rssAuthHeaders.value = []
  testResult.value = credentialsConfigured.value ? 'success' : ''
  testErrorMsg.value = ''
}

interface CustomHeaderItem {
  key: string
  value: string
}

const rssAuthHeaders = ref<CustomHeaderItem[]>([])

function serializeAuthHeaders(items: CustomHeaderItem[]): string {
  return items
    .filter(h => h.key.trim())
    .map(h => `${h.key.trim()}: ${h.value}`)
    .join('\n')
}

function syncRssAuthHeadersToCredentials() {
  if (form.value.type !== 'rss') return
  const serialized = serializeAuthHeaders(rssAuthHeaders.value)
  if (serialized) {
    form.value.config.credentials.auth_headers = serialized
  } else {
    delete form.value.config.credentials.auth_headers
  }
}

// Feed URLs may still live in credentials on older rows (not returned by the
// API). The backend copies them into settings on read; fall back to the
// selected feed resource IDs when settings are still empty.
function hydrateRssFeedUrlsFromConfig(config: { settings?: Record<string, any>; resource_ids?: string[] }) {
  const settings = config.settings || {}
  if (String(settings.feed_urls || '').trim()) {
    return { ...settings }
  }
  const ids = config.resource_ids || []
  if (ids.length === 0) {
    return { ...settings }
  }
  return { ...settings, feed_urls: ids.join('\n') }
}

function addRssAuthHeader() {
  rssAuthHeaders.value.push({ key: '', value: '' })
}

function removeRssAuthHeader(idx: number) {
  rssAuthHeaders.value.splice(idx, 1)
}

function needsConnectionTest(): boolean {
  if (usesSystemConfluence.value || usesSystemFeishu.value || feishuCredentialModeChanged.value) return true
  return !(isEdit.value && credentialsConfigured.value && !replaceCredentialsMode.value)
}

function hydrateConfluenceCredentialsFromSettings() {
  if (form.value.type !== 'confluence') return
  const settings = form.value.config.settings || {}
  const creds = form.value.config.credentials || {}
  form.value.config.credentials = {
    ...creds,
    edition: creds.edition || settings.edition || 'server',
    base_url: creds.base_url || settings.base_url || '',
    username: creds.username || settings.username || '',
  }
}

function syncConfluencePublicFieldsToSettings() {
  if (form.value.type !== 'confluence') return
  if (usesSystemConfluence.value) return
  const creds = form.value.config.credentials || {}
  form.value.config.settings = {
    ...(form.value.config.settings || {}),
    ...(creds.edition ? { edition: creds.edition } : {}),
    ...(creds.base_url ? { base_url: creds.base_url } : {}),
    ...(creds.username ? { username: creds.username } : {}),
  }
}

function enterReplaceCredentials() {
  pendingRemoveCredentials.value = false
  replaceCredentialsMode.value = true
  hydrateConfluenceCredentialsFromSettings()
  testResult.value = ''
  testErrorMsg.value = ''
}

// Form data
const form = ref({
  name: '',
  type: '',
  config: {
    credentials: {} as Record<string, any>,
    resource_ids: [] as string[],
    settings: {} as Record<string, any>,
  },
  sync_schedule: DEFAULT_DATA_SOURCE_SCHEDULE,
  sync_mode: DEFAULT_DATA_SOURCE_SYNC_MODE as 'incremental' | 'full',
  conflict_strategy: 'overwrite' as 'overwrite' | 'skip',
  sync_deletions: true,
})

// Yuque folder layout. The key lives in the raw settings bag, and a data source
// created before this control existed carries no folder_mode at all — the
// getter therefore reports the connector's own default (flat) rather than
// rendering the select blank. Writing back is a no-op until the user picks
// something, so opening an existing source can never change its behaviour.
const yuqueFolderMode = computed({
  get: () => (form.value.config.settings?.folder_mode === 'toc' ? 'toc' : 'none'),
  set: (mode: string) => {
    form.value.config.settings = { ...form.value.config.settings, folder_mode: mode }
  },
})

// toc_only is an admission filter, and the connector only reads the table of
// contents when folder_mode is 'toc' — under the flat layout the flag has no
// effect at all, which is why the control is disabled there.
const yuqueTOCOnly = computed({
  get: () => form.value.config.settings?.toc_only === true,
  set: (on: boolean) => {
    form.value.config.settings = { ...form.value.config.settings, toc_only: on }
  },
})

// Step 2: Resources
const resources = ref<Resource[]>([])
const loadingResources = ref(false)
const spaceSearch = ref('')
const activeSpaceSearch = ref('')
const spaceNextCursor = ref('')
const spaceRootIds = ref<Set<string>>(new Set())
const loadingSpacePage = ref(false)
const spacePageError = ref('')
const childNextCursors = ref(new Map<string, string>())
const childPageErrors = ref(new Map<string, string>())
const childFlights = new Map<string, Promise<boolean>>()
const locatingResource = ref('')
const changingSelection = ref(false)
const resourceScroller = ref<any>()
const selectedTagPage = ref(1)
let resourceSession = 0
let spaceRequest = 0
let expansionRun = 0

async function loadSpacePage(append = false) {
  if (!tempDsId.value || (append && (loadingSpacePage.value || !spaceNextCursor.value))) return
  const request = ++spaceRequest
  if (!append) expansionRun++
  const session = resourceSession
  const dsId = tempDsId.value
  const query = append ? activeSpaceSearch.value : spaceSearch.value.trim()
  loadingSpacePage.value = true
  spacePageError.value = ''
  try {
    const res = await listResourcePage(dsId, { q: query, cursor: append ? spaceNextCursor.value : undefined })
    if (session !== resourceSession || request !== spaceRequest || dsId !== tempDsId.value) return
    const page = res
    const items: Resource[] = page.items || []
    // Keep every loaded node so filtering never discards selections or children.
    const merged = new Map(resources.value.map(r => [r.external_id, r]))
    for (const item of items) {
      const previous = merged.get(item.external_id)
      merged.set(item.external_id, loadedChildrenIds.value.has(item.external_id) && previous
        ? { ...item, has_children: previous.has_children }
        : item)
    }
    resources.value = [...merged.values()]
    const roots = append ? new Set(spaceRootIds.value) : new Set<string>()
    for (const item of items) roots.add(item.external_id)
    spaceRootIds.value = roots
    activeSpaceSearch.value = query
    spaceNextCursor.value = page.next_cursor || ''
  } catch (e: any) {
    if (session === resourceSession && request === spaceRequest) {
      spacePageError.value = e?.message || e?.error || t('datasource.resourceLoadFailed')
    }
  } finally {
    if (session === resourceSession && request === spaceRequest) loadingSpacePage.value = false
  }
}

const selectedResourceLabels = computed(() => {
  const names = new Map(resources.value.map(r => [r.external_id, r.name]))
  return selectedResourceIds.value.map(id => ({ id, name: names.get(id) || id }))
})
const selectedTagLabels = computed(() => {
  const last = Math.max(1, Math.ceil(selectedResourceLabels.value.length / 50))
  const start = (Math.min(selectedTagPage.value, last) - 1) * 50
  return selectedResourceLabels.value.slice(start, start + 50)
})

function removeSelectedResource(id: string) {
  if (changingSelection.value) return
  selectedResourceIds.value = selectedResourceIds.value.filter(value => value !== id)
}

async function locateSelectedResource(id: string) {
  if (!tempDsId.value || locatingResource.value) return
  const session = resourceSession
  locatingResource.value = id
  try {
    const page = await listResourcePage(tempDsId.value, { revealId: id })
    if (session !== resourceSession) return
    const merged = new Map(resources.value.map(r => [r.external_id, r]))
    const expanded = new Set(expandedResourceIds.value)
    const roots = new Set(spaceRootIds.value)
    for (const r of page.items) {
      merged.set(r.external_id, r)
      if (!r.parent_id) roots.add(r.external_id)
      else expanded.add(r.parent_id)
    }
    resources.value = [...merged.values()]
    spaceRootIds.value = roots
    expandedResourceIds.value = expanded
    await nextTick()
    const index = visibleTree.value.findIndex(row => row.resource.external_id === id && !row.noticeAfter && !row.loadMoreAfter)
    if (index >= 0) resourceScroller.value?.scrollToItem(index)
  } catch (e: any) {
    if (session === resourceSession) MessagePlugin.error(e?.message || t('datasource.resourceLoadFailed'))
  } finally {
    if (session === resourceSession) locatingResource.value = ''
  }
}
const selectedResourceIds = ref<string[]>([])
watch(() => [JSON.stringify(selectedResourceIds.value), form.value.config.settings.credential_source, replaceCredentialsMode.value], () => {
  probeRun++
  resourceAccessReport.value = null
  probingResources.value = false
}, { flush: 'sync' })
watch(() => selectedResourceIds.value.length, count => {
  if (selectedTagPage.value > Math.max(1, Math.ceil(count / 50))) selectedTagPage.value = 1
})
const expandedResourceIds = ref(new Set<string>())
// Lazy loading: parents whose children have already been fetched, and parents
// currently being fetched. Used to load hierarchical sources (e.g. Feishu wiki)
// one level at a time instead of traversing the whole tree up front (#1672).
const loadedChildrenIds = ref(new Set<string>())
const loadingChildrenIds = ref(new Set<string>())
// True when the initial listing already returned the whole tree (connectors like
// Notion populate parent_id on the first call). In that case expanding a node
// never needs an extra request.
const treeFullyLoaded = ref(false)

// Drive (云盘) root input: the Drive connectors have no "list spaces" API, so
// the user must supply a root folder_token. We collect it here, write it into
// form.config.resource_ids as the single root, then loadResources lists its
// children. See 飞书云盘数据源设计.md §5.2 / ADR-0004.
const driveFolderToken = ref('')
// 必填校验的内联错误文案：非空时输入框显示 error 状态 + 下方 tips,
// 替代全局 MessagePlugin,与表单字段的就地校验风格一致。
const driveFolderTokenError = ref('')
const driveRootLoaded = ref(false)
const isDriveConnector = (type: string) => type === 'feishu_drive' || type === 'lark_drive'
const isGitLabConnector = (type: string) => type === 'gitlab'

interface GitLabProjectInput { project_id: string; ref: string; pathsText: string }
const gitlabProjects = ref<GitLabProjectInput[]>([])
function syncGitLabProjectsToSettings() {
  if (!isGitLabConnector(form.value.type)) return
  form.value.config.settings.projects = gitlabProjects.value
    .filter(project => project.project_id.trim())
    .map(project => ({
      project_id: project.project_id.trim(), ref: project.ref.trim(),
      paths: project.pathsText.split(/[\n,]/).map(path => path.trim()).filter(Boolean),
    }))
}
function addGitLabProject() { gitlabProjects.value.push({ project_id: '', ref: '', pathsText: '' }) }
function removeGitLabProject(index: number) { gitlabProjects.value.splice(index, 1); syncGitLabProjectsToSettings() }

// extractDriveFolderToken accepts either a bare folder_token or a Drive folder
// URL (https://xxx.feishu.cn/drive/folder/<token> or the Lark equivalent
// https://xxx.larksuite.com/drive/folder/<token>) and returns the token.
// Matching is path-based, host-agnostic. Trims surrounding whitespace.
// Returns "" when nothing usable is found.
function extractDriveFolderToken(input: string): string {
  const raw = (input || '').trim()
  if (!raw) return ''
  // Bare token: no scheme, no slash - use as-is.
  if (!raw.includes('://') && !raw.includes('/')) return raw
  // URL form: extract the segment after /drive/folder/.
  const match = raw.match(/\/drive\/folder\/([^/?#]+)/)
  if (match && match[1]) return match[1]
  // Fallback: last path segment of a URL, or the raw string.
  try {
    const u = new URL(raw)
    const segs = u.pathname.split('/').filter(Boolean)
    return segs[segs.length - 1] || raw
  } catch {
    return raw
  }
}

// loadDriveRoot writes the user-supplied folder_token (or the token extracted
// from a pasted URL) as the root resource_id, then lists the root's children
// so the lazy-load tree can populate. On failure it classifies the error so the
// user gets an actionable hint (e.g. share the folder with the app) instead of
// a raw Feishu error body.
async function loadDriveRoot() {
  const token = extractDriveFolderToken(driveFolderToken.value)
  if (!token) {
    driveFolderTokenError.value = t('datasource.drive.folderTokenRequired')
    return
  }
  driveFolderTokenError.value = ''
  // Normalize the input so the user sees the extracted token, not the full URL.
  driveFolderToken.value = token
  form.value.config.resource_ids = [token]
  driveRootLoaded.value = false
  loadingResources.value = true
  try {
    if (!tempDsId.value) {
      const res = await createDataSource({
        ...form.value,
        config: buildConfigPayload(),
        knowledge_base_id: props.kbId,
        status: 'paused',
      } as any)
      const created = res?.data || res
      tempDsId.value = created.id
    } else {
      // Edit mode OR a previously-created temp row: persist the new folder_token
      // so listResources sees the updated config. When editing and the user
      // queued a Feishu credential mode switch, preserve the original persisted
      // credential_source so temporary Drive browsing never mutates or rejects
      // before atomic mode switch on Save.
      const driveSettings = { ...form.value.config.settings }
      if (isEdit.value && feishuCredentialModeChanged.value) {
        if (originalFeishuSystemMode.value) {
          driveSettings.credential_source = 'system'
        } else {
          delete driveSettings.credential_source
        }
      }
      await updateDataSource(tempDsId.value, {
        ...form.value,
        config: {
          credentials: (isEdit.value || usesSystemFeishu.value) ? {} : { ...form.value.config.credentials },
          resource_ids: form.value.config.resource_ids,
          settings: driveSettings,
        },
        knowledge_base_id: props.kbId,
        ...(!isEdit.value ? { status: 'paused' } : {}),
      } as any)
    }

    const res = await listResources(tempDsId.value)
    resources.value = res?.data || res || []
    if (resources.value.length > 0) {
      // Mirror loadResources' tree initialization: index parents that already
      // arrived with children and auto-expand them.
      const parentsWithChildren = new Set<string>()
      for (const r of resources.value) {
        if (r.parent_id) parentsWithChildren.add(r.parent_id)
      }
      loadedChildrenIds.value = parentsWithChildren
      loadingChildrenIds.value = new Set<string>()
      treeFullyLoaded.value = parentsWithChildren.size > 0
      expandedResourceIds.value = new Set(
        resources.value
          .filter(r => !r.parent_id && r.has_children && parentsWithChildren.has(r.external_id))
          .map(r => r.external_id),
      )
      driveRootLoaded.value = true
      // In edit mode, reveal pre-existing selections that live below the
      // (not-yet-expanded) tree so they are visible and checked - mirrors
      // loadResources' behavior for non-Drive connectors.
      if (isEdit.value && !treeFullyLoaded.value) {
        const loaded = new Set(resources.value.map(r => r.external_id))
        const hidden = selectedResourceIds.value.filter(id => !loaded.has(id))
        if (hidden.length > 0) void revealExistingSelections(hidden)
      }
    }
  } catch (e: any) {
    MessagePlugin.error(classifyDriveLoadError(e))
  }
  loadingResources.value = false
}

// classifyDriveLoadError turns a raw Drive list error into an actionable i18n
// message. The Feishu list API returns 403 with code=1061004 when the app has
// not been shared the target folder; without this the user sees "forbidden"
// and has no idea what to do.
function classifyDriveLoadError(e: any): string {
  const raw = String(e?.message || e?.error || '')
  const lower = raw.toLowerCase()
  // 403 / forbidden / 1061004 -> the app lacks access to this specific folder;
  // the user must share it with the app's group in Feishu Drive.
  if (
    lower.includes('status=403') ||
    lower.includes('forbidden') ||
    lower.includes('"code":1061004') ||
    lower.includes('code=1061004')
  ) {
    return t('datasource.drive.loadForbiddenHint')
  }
  // 401 / auth -> app credentials wrong or app lacks the drive scopes.
  if (lower.includes('status=401') || lower.includes('auth') || lower.includes('1061005')) {
    return t('datasource.drive.loadAuthHint')
  }
  // Invalid / not-found folder_token.
  if (lower.includes('1061003') || lower.includes('not found')) {
    return t('datasource.drive.loadNotFoundHint')
  }
  return raw || t('datasource.resourceLoadFailed')
}

// --- Explicit wiki targets (platform-managed Feishu app) ---
//
// The platform app is a tenant-wide identity: listing its wiki spaces would
// disclose every team's space names to anyone who can open this picker. A
// `feishu` source bound to it therefore has no space tree at all — the user
// pastes one or more wiki space/node links (or bare tokens) and the backend
// resolves only those. The same refusal exists in the connector, so the HTTP
// API cannot be used to enumerate spaces either.
//
// Resolving a target proves the *application* can read it, not that the
// requesting user personally can: this picker is a scope selector, not a
// permission boundary.
const usesSystemFeishuWiki = computed(() =>
  form.value.type === 'feishu' && usesSystemFeishu.value,
)

interface FeishuTarget {
  /** Persisted resource ID: a space_id, or "spaceID:nodeToken". */
  resourceId: string
  name: string
  scopeType: 'space' | 'node'
  url: string
  /** Saved ID the platform app can no longer read; kept until the user removes it. */
  unavailable: boolean
}

const feishuTargetInput = ref('')
const feishuTargets = ref<FeishuTarget[]>([])
const feishuTargetError = ref('')
const loadingFeishuTargets = ref(false)
/** Edit mode: true until the saved resource_ids have been re-validated. */
const restoringFeishuTargets = ref(false)
/** Edit mode: set at open time, consumed once the platform app profile is known. */
const feishuRestorePending = ref(false)
/**
 * Edit mode only: an independent paused data source used to resolve newly added
 * targets while the persisted row is still in custom-app mode. It lets the same
 * edit add targets without mutating the original before Save.
 */
const targetPreviewDsId = ref('')

function syncFeishuSelection() {
  selectedResourceIds.value = feishuTargets.value.map(target => target.resourceId)
}

function feishuTargetFromResource(resource: Resource): FeishuTarget {
  return {
    resourceId: resource.external_id,
    name: resource.name || resource.external_id,
    scopeType: resource.scope_type === 'node' ? 'node' : 'space',
    url: resource.url || '',
    unavailable: false,
  }
}

function applyFeishuResolution(resources: Resource[], unresolved: UnresolvedResourceTarget[] = []) {
  const resolved = new Map(resources.map(resource => [resource.external_id, resource]))
  const unavailable = new Set(unresolved.map(item => item.resource_id))
  const next: FeishuTarget[] = []
  const seen = new Set<string>()
  // Keep the user's/saved order: resolved first, then unavailable placeholders.
  for (const resource of resources) {
    if (seen.has(resource.external_id)) continue
    seen.add(resource.external_id)
    next.push(feishuTargetFromResource(resource))
  }
  for (const item of unresolved) {
    if (seen.has(item.resource_id) || resolved.has(item.resource_id)) continue
    seen.add(item.resource_id)
    next.push({
      resourceId: item.resource_id,
      name: item.resource_id,
      scopeType: item.resource_id.includes(':') ? 'node' : 'space',
      url: '',
      unavailable: unavailable.has(item.resource_id),
    })
  }
  feishuTargets.value = next
  syncFeishuSelection()
}

// ensureTargetDataSource creates (or refreshes) the paused draft the resolve API
// runs against. Resolving requires the platform-app (system) credential mode to
// already be persisted, which is why create mode writes it before the first call.
async function ensureTargetDataSource(): Promise<string> {
  if (tempDsId.value) {
    if (!isEdit.value) {
      await updateDataSource(tempDsId.value, {
        ...form.value,
        config: buildConfigPayload(),
        knowledge_base_id: props.kbId,
        status: 'paused',
      } as any)
    }
    return tempDsId.value
  }
  const res = await createDataSource({
    ...form.value,
    config: buildConfigPayload(),
    knowledge_base_id: props.kbId,
    status: 'paused',
  } as any)
  const created = res?.data || res
  if (!created?.id) throw new Error(t('datasource.resourceLoadFailed'))
  tempDsId.value = created.id
  return created.id
}

// targetResolveDataSource returns a data source the resolve API can safely run
// against. In edit mode the persisted row may still be in custom-app mode (the
// credential switch only commits on Save), so resolving against it would fail
// with "mode unsupported" — and updating it would mutate the original before
// the user saves. Instead an independent paused preview source is created once
// and reused; the original is untouched, and the same edit can add targets.
async function targetResolveDataSource(): Promise<string> {
  if (!isEdit.value) return ensureTargetDataSource()
  if (!feishuCredentialModeChanged.value) return tempDsId.value
  if (targetPreviewDsId.value) return targetPreviewDsId.value
  const res = await createDataSource({
    ...form.value,
    config: buildConfigPayload(),
    knowledge_base_id: props.kbId,
    status: 'paused',
  } as any)
  const created = res?.data || res
  if (!created?.id) throw new Error(t('datasource.resourceLoadFailed'))
  targetPreviewDsId.value = created.id
  return created.id
}

// discardTargetPreviewDraft deletes the preview source, if one was created.
function discardTargetPreviewDraft() {
  const staleId = targetPreviewDsId.value
  targetPreviewDsId.value = ''
  if (staleId) void deleteDataSource(staleId).catch(() => {})
}

// loadFeishuTarget resolves the pasted link/token and appends it to the target
// list. Only the named target is read; no other space is ever listed.
async function loadFeishuTarget() {
  if (loadingFeishuTargets.value) return
  const input = feishuTargetInput.value.trim()
  if (!input) {
    feishuTargetError.value = t('datasource.feishuSystem.targetRequired')
    return
  }
  feishuTargetError.value = ''
  const session = resourceSession
  loadingFeishuTargets.value = true
  try {
    const dsId = await targetResolveDataSource()
    if (session !== resourceSession) return
    const resolution = await resolveResources(dsId, { input })
    if (session !== resourceSession) return
    const resources = resolution?.resources || []
    const unresolved = resolution?.unresolved || []
    if (resources.length === 0 && unresolved.length === 0) {
      feishuTargetError.value = t('datasource.feishuSystem.targetNotFound')
      return
    }
    if (resources.length === 0) {
      feishuTargetError.value = t('datasource.feishuSystem.targetForbidden')
      return
    }
    const known = new Set(feishuTargets.value.map(target => target.resourceId))
    const additions = resources.filter(resource => !known.has(resource.external_id))
    if (additions.length === 0) {
      MessagePlugin.warning(t('datasource.feishuSystem.targetDuplicate'))
      return
    }
    feishuTargets.value = [...feishuTargets.value, ...additions.map(feishuTargetFromResource)]
    syncFeishuSelection()
    feishuTargetInput.value = ''
  } catch (e: any) {
    if (session !== resourceSession) return
    feishuTargetError.value = classifyFeishuTargetError(e)
  } finally {
    if (session === resourceSession) loadingFeishuTargets.value = false
  }
}

// restoreFeishuTargets re-validates the saved resource_ids through the resolve
// API. It deliberately never calls listResources without parent_id: restoring a
// historical selection must not enumerate the platform app's other spaces.
async function restoreFeishuTargets() {
  feishuRestorePending.value = false
  const saved = form.value.config.resource_ids || []
  if (!tempDsId.value || saved.length === 0) {
    feishuTargets.value = []
    syncFeishuSelection()
    return
  }
  // Editing a source that is only now switching to the platform app: the
  // persisted row is still in custom mode, so the resolve API would reject it.
  // Keep the saved IDs verbatim (they are already wiki resource IDs) and let the
  // user re-specify or remove them; names resolve on the next edit.
  if (feishuCredentialModeChanged.value) {
    seedFeishuTargetsFromSaved()
    return
  }
  const session = resourceSession
  restoringFeishuTargets.value = true
  feishuTargetError.value = ''
  try {
    const resolution = await resolveResources(tempDsId.value, { resource_ids: [...saved] })
    if (session !== resourceSession) return
    applyFeishuResolution(resolution?.resources || [], resolution?.unresolved || [])
    // Anything the API neither resolved nor reported is unknown to us; keep the
    // saved ID so saving never silently drops a selection.
    const known = new Set(feishuTargets.value.map(target => target.resourceId))
    const missing = saved.filter(id => !known.has(id))
    if (missing.length > 0) {
      feishuTargets.value = [
        ...feishuTargets.value,
        ...missing.map(id => ({
          resourceId: id,
          name: id,
          scopeType: id.includes(':') ? 'node' as const : 'space' as const,
          url: '',
          unavailable: true,
        })),
      ]
      syncFeishuSelection()
    }
  } catch (e: any) {
    if (session !== resourceSession) return
    // Do not fall back to listing: show the saved IDs as unavailable instead.
    feishuTargets.value = saved.map(id => ({
      resourceId: id,
      name: id,
      scopeType: id.includes(':') ? 'node' as const : 'space' as const,
      url: '',
      unavailable: true,
    }))
    syncFeishuSelection()
    feishuTargetError.value = classifyFeishuTargetError(e)
  } finally {
    if (session === resourceSession) restoringFeishuTargets.value = false
  }
}

// classifyFeishuTargetError turns a resolve failure into the same actionable
// hints as the Drive picker, without echoing provider/credential detail.
function classifyFeishuTargetError(e: any): string {
  const status = Number(e?.status || 0)
  const reason = String(e?.reason || '')
  const raw = String(e?.message || e?.error || '')
  const lower = raw.toLowerCase()
  if (status === 503 || lower.includes('platform feishu application')) {
    return t('datasource.feishuSystem.platformAppUnavailable')
  }
  if (reason === 'invalid' || status === 400) {
    return t('datasource.feishuSystem.targetInvalid')
  }
  if (reason === 'forbidden' || reason === 'not_found' || status === 403) {
    return t('datasource.feishuSystem.targetForbidden')
  }
  return raw || t('datasource.feishuSystem.targetLoadFailed')
}

function removeFeishuTarget(resourceId: string) {
  feishuTargets.value = feishuTargets.value.filter(target => target.resourceId !== resourceId)
  syncFeishuSelection()
}

function feishuTargetScopeLabel(target: FeishuTarget): string {
  return target.scopeType === 'node'
    ? t('datasource.feishuSystem.scopeNode')
    : t('datasource.feishuSystem.scopeSpace')
}

// Shared children/parent indexes — used by tree rendering and selection logic
const childrenMap = computed(() => {
  const map = new Map<string, Resource[]>()
  for (const r of resources.value) {
    if (r.parent_id) {
      const siblings = map.get(r.parent_id)
      if (siblings) siblings.push(r)
      else map.set(r.parent_id, [r])
    }
  }
  return map
})

const parentMap = computed(() => {
  const map = new Map<string, string>()
  for (const r of resources.value) {
    if (r.parent_id) map.set(r.external_id, r.parent_id)
  }
  return map
})

// `selectedResourceIds` is a MINIMAL COVER SET: only the roots of fully-selected
// subtrees. Sending this to the backend gives "sync these IDs and all descendants"
// semantics — including any pages added later under a selected parent.
type CheckState = 'checked' | 'indeterminate' | 'unchecked'

const checkStates = computed(() => {
  const states = new Map<string, CheckState>()
  const cover = new Set(selectedResourceIds.value)
  const selectedConfluenceSpaces = new Set(form.value.type === 'confluence'
    ? selectedResourceIds.value.filter(id => id.startsWith('page:')).map(id => id.split(':')[1])
    : [])

  // Single post-order walk: a node is `checked` if itself or any ancestor is
  // in the cover set; otherwise `indeterminate` if any descendant is checked;
  // otherwise `unchecked`. Returns whether the subtree contains a checked node.
  function walk(node: Resource, ancestorChecked: boolean): boolean {
    const selfChecked = ancestorChecked || cover.has(node.external_id)
    let descendantChecked = false
    for (const c of childrenMap.value.get(node.external_id) || []) {
      if (walk(c, selfChecked)) descendantChecked = true
    }
    if (!node.parent_id && selectedConfluenceSpaces.has(node.external_id)) {
      descendantChecked = true
    }
    if (selfChecked) states.set(node.external_id, 'checked')
    else states.set(node.external_id, descendantChecked ? 'indeterminate' : 'unchecked')
    return selfChecked || descendantChecked
  }
  for (const r of resources.value) {
    if (!r.parent_id) walk(r, false)
  }
  return states
})

function toggleExpand(id: string) {
  const next = new Set(expandedResourceIds.value)
  if (next.has(id)) {
    next.delete(id)
    expandedResourceIds.value = next
    return
  }
  next.add(id)
  expandedResourceIds.value = next
  void ensureChildrenLoaded(id)
}

// ensureChildrenLoaded fetches the direct children of a node on demand. It is a
// no-op when the connector already delivered the whole tree in one call (e.g.
// Notion) or when this node's children have already been fetched.
function ensureChildrenLoaded(id: string, append = false): Promise<boolean> {
  const existing = childFlights.get(id)
  if (existing) return existing
  const flight = loadChildPage(id, append)
  childFlights.set(id, flight)
  void flight.finally(() => { if (childFlights.get(id) === flight) childFlights.delete(id) })
  return flight
}

async function loadChildPage(id: string, append: boolean): Promise<boolean> {
  if (!tempDsId.value) return false
  if (loadedChildrenIds.value.has(id) && (!append || !childNextCursors.value.has(id))) return true
  if (treeFullyLoaded.value) {
    loadedChildrenIds.value = new Set(loadedChildrenIds.value).add(id)
    return true
  }

  loadingChildrenIds.value = new Set(loadingChildrenIds.value).add(id)
  const session = resourceSession
  const dsId = tempDsId.value
  childPageErrors.value = new Map(childPageErrors.value)
  childPageErrors.value.delete(id)
  try {
    const rootId = getAncestorChain(id).at(-1)
    const root = resources.value.find(r => r.external_id === rootId)
    const paged = form.value.type === 'confluence' && !!root
    const res = paged
      ? await listResourcePage(dsId, { parentId: id, spaceKey: String(root?.metadata?.space_key || ''), cursor: append ? childNextCursors.value.get(id) : undefined })
      : await listResources(dsId, id)
    if (session !== resourceSession || dsId !== tempDsId.value) return false
    const children: Resource[] = paged ? res.items || [] : res?.data || res || []
    const cursors = new Map(childNextCursors.value)
    const nextCursor = paged ? res.next_cursor : undefined
    if (nextCursor) {
      if (append && nextCursor === cursors.get(id)) throw new Error(t('datasource.resourceLoadFailed'))
      cursors.set(id, nextCursor)
    } else cursors.delete(id)
    childNextCursors.value = cursors
    if (children.length > 0) {
      const existing = new Set(resources.value.map(r => r.external_id))
      const merged = resources.value.slice()
      for (const c of children) {
        if (!existing.has(c.external_id)) merged.push(c)
      }
      resources.value = merged
    } else if (!append && !nextCursor && !(childrenMap.value.get(id)?.length)) {
      // Connectors may conservatively advertise HasChildren to avoid an N+1
      // probe. Once lazy loading proves this is a leaf, collapse it and retain
      // that fact so another expand cannot trigger another empty request.
      resources.value = resources.value.map(r => r.external_id === id
        ? { ...r, has_children: false }
        : r)
      const expanded = new Set(expandedResourceIds.value)
      expanded.delete(id)
      expandedResourceIds.value = expanded
    }
    loadedChildrenIds.value = new Set(loadedChildrenIds.value).add(id)
    return true
  } catch (e: any) {
    if (session !== resourceSession) return false
    const message = e?.message || e?.error || t('datasource.resourceLoadFailed')
    childPageErrors.value = new Map(childPageErrors.value).set(id, message)
    MessagePlugin.error(message)
    // Collapse again so the user can retry the expand.
    const next = new Set(expandedResourceIds.value)
    if (!append) next.delete(id)
    expandedResourceIds.value = next
    return false
  } finally {
    if (session === resourceSession) {
      const s = new Set(loadingChildrenIds.value)
      s.delete(id)
      loadingChildrenIds.value = s
    }
  }
}

const visibleTree = computed(() => {
  const roots = resources.value.filter(r => !r.parent_id &&
    (form.value.type !== 'confluence' || spaceRootIds.value.has(r.external_id)))
  const result: { key: string; resource: Resource; depth: number; noticeAfter?: boolean; loadMoreAfter?: boolean }[] = []
  function walk(items: Resource[], depth: number) {
    for (const r of items) {
      result.push({ key: r.external_id, resource: r, depth })
      if (r.has_children && expandedResourceIds.value.has(r.external_id)) {
        walk(childrenMap.value.get(r.external_id) || [], depth + 1)
        if (childNextCursors.value.has(r.external_id)) result.push({ key: `${r.external_id}__more`, resource: r, depth: depth + 1, loadMoreAfter: true })
      }
      // Keep this visible after an empty root listing is recognized as a leaf.
      if (
        r.metadata?.hierarchy_limitation === 'cloud_top_level_containers' &&
        (expandedResourceIds.value.has(r.external_id) ||
          (!r.has_children && loadedChildrenIds.value.has(r.external_id)))
      ) {
        result.push({ key: `${r.external_id}__notice`, resource: r, depth: depth + 1, noticeAfter: true })
      }
    }
  }
  walk(roots, 0)
  return result
})

// Connection test
const testing = ref(false)
const testResult = ref<'success' | 'error' | ''>('')
const testErrorMsg = ref('')

// Collapsible prereq in Step 1
const prereqExpanded = ref(false)


// Temp data source for resource listing
const tempDsId = ref('')

// Schedule presets
const schedulePresets = computed(() => [
  { label: t('datasource.schedule30min'), value: '0 */30 * * * *' },
  { label: t('datasource.schedule1h'), value: '0 0 * * * *' },
  { label: t('datasource.schedule6h'), value: '0 0 */6 * * *' },
  { label: t('datasource.schedule12h'), value: '0 0 */12 * * *' },
  { label: t('datasource.schedule24h'), value: '0 0 2 * * *' },
])

// --- Connector definitions ---
interface ConnectorDef {
  type: string
  available: boolean
  docUrl: string
  permissionDocUrl: string
  permissionPageUrl: string
  requiredPermissions: string[]
  fields: {
    key: string
    labelKey: string
    placeholder: string
    secret?: boolean
    optional?: boolean
    hintKey?: string
    multiline?: boolean
    fieldType?: 'custom_headers'
  }[]
}

const connectorDefs = computed<ConnectorDef[]>(() => {
  const definitions: ConnectorDef[] = [
  {
    type: 'feishu',
    available: true,
    docUrl: 'https://open.feishu.cn/app',
    permissionDocUrl: 'https://open.feishu.cn/document/server-docs/docs/wiki-v2/wiki-overview',
    permissionPageUrl: 'https://open.feishu.cn/app',
    requiredPermissions: [
      'wiki:wiki:readonly',
      'drive:drive:readonly',
      'drive:export:readonly',
      'docx:document:readonly',
    ],
    fields: [
      { key: 'app_id', labelKey: 'datasource.field.appId', placeholder: 'cli_xxxx' },
      { key: 'app_secret', labelKey: 'datasource.field.appSecret', placeholder: '', secret: true },
      { key: 'base_url', labelKey: 'datasource.field.baseUrl', placeholder: 'https://open.feishu.cn', optional: true, hintKey: 'datasource.field.baseUrlHint' },
    ],
  },
  {
    // Lark is Feishu's international cloud. Same wiki/docx/drive APIs and the
    // same scope identifiers, but a separate console, tenant and app — an app
    // created on open.feishu.cn cannot read a Lark wiki.
    type: 'lark',
    available: true,
    docUrl: 'https://open.larksuite.com/app',
    permissionDocUrl: 'https://open.larksuite.com/document/server-docs/docs/wiki-v2/wiki-overview',
    permissionPageUrl: 'https://open.larksuite.com/app',
    requiredPermissions: [
      'wiki:wiki:readonly',
      'drive:drive:readonly',
      'drive:export:readonly',
      'docx:document:readonly',
    ],
    fields: [
      { key: 'app_id', labelKey: 'datasource.field.appId', placeholder: 'cli_xxxx' },
      { key: 'app_secret', labelKey: 'datasource.field.appSecret', placeholder: '', secret: true },
      { key: 'base_url', labelKey: 'datasource.field.baseUrl', placeholder: 'https://open.feishu.cn', optional: true, hintKey: 'datasource.field.baseUrlHint' },
    ],
  },
  {
    // Feishu Drive (云盘) mode: sync documents/files under a user-supplied Drive
    // folder_token. Same auth as the wiki connector but no wiki:wiki:readonly
    // scope - Drive only needs drive + export + docx.
    type: 'feishu_drive',
    available: true,
    docUrl: 'https://open.feishu.cn/app',
    permissionDocUrl: 'https://open.feishu.cn/document/server-docs/docs/drive-v1/file/list',
    permissionPageUrl: 'https://open.feishu.cn/app',
    requiredPermissions: [
      'drive:drive:readonly',
      'drive:export:readonly',
      'docx:document:readonly',
    ],
    fields: [
      { key: 'app_id', labelKey: 'datasource.field.appId', placeholder: 'cli_xxxx' },
      { key: 'app_secret', labelKey: 'datasource.field.appSecret', placeholder: '', secret: true },
      { key: 'base_url', labelKey: 'datasource.field.baseUrl', placeholder: 'https://open.feishu.cn', optional: true, hintKey: 'datasource.field.baseUrlHint' },
    ],
  },
  {
    // Lark Drive: international counterpart of feishu_drive.
    type: 'lark_drive',
    available: true,
    docUrl: 'https://open.larksuite.com/app',
    permissionDocUrl: 'https://open.larksuite.com/document/server-docs/docs/drive-v1/file/list',
    permissionPageUrl: 'https://open.larksuite.com/app',
    requiredPermissions: [
      'drive:drive:readonly',
      'drive:export:readonly',
      'docx:document:readonly',
    ],
    fields: [
      { key: 'app_id', labelKey: 'datasource.field.appId', placeholder: 'cli_xxxx' },
      { key: 'app_secret', labelKey: 'datasource.field.appSecret', placeholder: '', secret: true },
      { key: 'base_url', labelKey: 'datasource.field.baseUrl', placeholder: 'https://open.larksuite.com', optional: true, hintKey: 'datasource.field.baseUrlHint' },
    ],
  },
  {
    type: 'notion',
    available: true,
    docUrl: 'https://www.notion.so/my-integrations',
    permissionDocUrl: '',
    permissionPageUrl: '',
    requiredPermissions: [],
    fields: [
      { key: 'api_key', labelKey: 'datasource.field.integrationToken', placeholder: 'ntn_xxxx', secret: true },
    ],
  },
  {
    type: 'confluence',
    available: true,
    docUrl: 'https://developer.atlassian.com/cloud/confluence/rest/',
    permissionDocUrl: 'https://developer.atlassian.com/cloud/confluence/rest/',
    permissionPageUrl: 'https://id.atlassian.com/manage-profile/security/api-tokens',
    requiredPermissions: [],
    fields: [
      { key: 'base_url', labelKey: 'datasource.field.confluenceBaseUrl', placeholder: 'https://confluence.example.com or https://team.atlassian.net/wiki' },
      { key: 'username', labelKey: 'datasource.field.confluenceUsername', placeholder: 'name or email' },
      { key: 'password', labelKey: 'datasource.field.confluencePassword', placeholder: 'Server/DC password', secret: true },
      { key: 'api_token', labelKey: 'datasource.field.confluenceApiToken', placeholder: 'Cloud API token', secret: true },
    ],
  },
  {
    type: 'yuque',
    available: true,
    docUrl: 'https://www.yuque.com/yuque/developer/api',
    permissionDocUrl: 'https://www.yuque.com/yuque/developer/api',
    permissionPageUrl: 'https://www.yuque.com/settings/tokens',
    requiredPermissions: [
      'repo:read',
      'doc:read',
    ],
    fields: [
      { key: 'api_token', labelKey: 'datasource.field.apiToken', placeholder: '', secret: true },
      { key: 'base_url', labelKey: 'datasource.field.baseUrl', placeholder: 'https://www.yuque.com', optional: true, hintKey: 'datasource.field.baseUrlHint' },
    ],
  },
  {
    type: 'dingtalk',
    available: true,
    docUrl: 'https://open.dingtalk.com/document/development/knowledge-base-overview',
    permissionDocUrl: 'https://open.dingtalk.com/document/development/get-knowledge-base-list',
    permissionPageUrl: 'https://open-dev.dingtalk.com/',
    requiredPermissions: [
      'Wiki.Workspace.Read',
      'Wiki.Node.Read',
      'Storage.File.Read',
    ],
    fields: [
      { key: 'client_id', labelKey: 'datasource.field.clientId', placeholder: 'dingxxxxxxxx' },
      { key: 'client_secret', labelKey: 'datasource.field.clientSecret', placeholder: '', secret: true },
      { key: 'operator_id', labelKey: 'datasource.field.operatorId', placeholder: '', hintKey: 'datasource.field.operatorIdHint' },
    ],
  },
  {
    // Tencent IMA (ima.qq.com). Uses the OpenAPI at /openapi/wiki/v1 with two
    // static headers (ima-openapi-clientid + ima-openapi-apikey); no OAuth.
    type: 'ima',
    available: true,
    docUrl: 'https://ima.qq.com/agent-interface',
    permissionDocUrl: 'https://ima.qq.com/agent-interface',
    permissionPageUrl: 'https://ima.qq.com/agent-interface',
    requiredPermissions: [],
    fields: [
      { key: 'client_id', labelKey: 'datasource.field.imaClientId', placeholder: '', secret: true },
      { key: 'api_key', labelKey: 'datasource.field.imaApiKey', placeholder: '', secret: true },
      { key: 'base_url', labelKey: 'datasource.field.baseUrl', placeholder: 'https://ima.qq.com', optional: true, hintKey: 'datasource.field.baseUrlHint' },
    ],
  },
  {
    type: 'rss',
    available: true,
    docUrl: '',
    permissionDocUrl: '',
    permissionPageUrl: '',
    requiredPermissions: [],
    fields: [
      { key: 'auth_headers', labelKey: 'datasource.field.authHeaders', placeholder: '', optional: true, hintKey: 'datasource.field.authHeadersHint', fieldType: 'custom_headers' },
    ],
  },
  {
    type: 'gitlab', available: true, docUrl: '', permissionDocUrl: '', permissionPageUrl: '', requiredPermissions: [],
    fields: [
      { key: 'base_url', labelKey: 'datasource.gitlab.baseUrl', placeholder: 'https://gitlab.example.com' },
      { key: 'access_token', labelKey: 'datasource.gitlab.accessToken', placeholder: '', secret: true },
    ],
  },
  ]
  return definitions
})


const currentDef = computed(() => connectorDefs.value.find(d => d.type === form.value.type))

const displayedCredentialFields = computed(() => {
  if (usesSystemConfluence.value || usesSystemFeishu.value) return []
  const fields = currentDef.value?.fields || []
  if (form.value.type !== "confluence") return fields

  return fields.filter((field) => {
    if (field.key === "password") return form.value.config.credentials.edition !== "cloud"
    if (field.key === "api_token") return form.value.config.credentials.edition === "cloud"
    return true
  })
})

// --- Drawer lifecycle ---
watch(visible, async (v) => {
  resourceSession++
  spaceRequest++
  expansionRun++
  loadingSpacePage.value = false
  loadingResources.value = false
  spaceSearch.value = ''
  activeSpaceSearch.value = ''
  spaceNextCursor.value = ''
  spaceRootIds.value = new Set()
  spacePageError.value = ''
  childNextCursors.value = new Map()
  childPageErrors.value = new Map()
  childFlights.clear()
  locatingResource.value = ''
  changingSelection.value = false
  selectedTagPage.value = 1
  if (!v) {
    const abandonedId = !isEdit.value ? tempDsId.value : ''
    tempDsId.value = ''
    // An edit-mode target preview is always ours, whatever the mode.
    discardTargetPreviewDraft()
    if (abandonedId) {
      try {
        await deleteDataSource(abandonedId)
      } catch {
        // Ignore cleanup errors
      }
    }
    return
  }
  step.value = isEdit.value ? 1 : 0
  testResult.value = ''
  testErrorMsg.value = ''
  tempDsId.value = ''
  targetPreviewDsId.value = ''
  credentialModeCommitted.value = false
  prereqExpanded.value = false
  pendingRemoveCredentials.value = false
  resources.value = []
  selectedResourceIds.value = []
  expandedResourceIds.value = new Set()
  loadedChildrenIds.value = new Set()
  loadingChildrenIds.value = new Set()
  treeFullyLoaded.value = false
  driveFolderToken.value = ''
  driveFolderTokenError.value = ''
  driveRootLoaded.value = false
  feishuTargetInput.value = ''
  feishuTargets.value = []
  feishuTargetError.value = ''
  loadingFeishuTargets.value = false
  restoringFeishuTargets.value = false
  feishuRestorePending.value = false
  rssAuthHeaders.value = []
  gitlabProjects.value = []

  if (isEdit.value && props.dataSource) {
    // Reset edit/replace toggle every open so an aborted replace doesn't
    // carry over. credentialsConfigured will be refreshed from the
    // /credentials subresource (run separately below).
    replaceCredentialsMode.value = false
    credentialsConfigured.value = false
    refreshCredentialsStatus()
    testResult.value = credentialsConfigured.value ? 'success' : ''
    const editConfig = props.dataSource.config || {}
    const clonedSettings = props.dataSource.type === 'rss'
      ? hydrateRssFeedUrlsFromConfig(editConfig)
      : { ...(editConfig.settings || {}) }
    originalFeishuSystemMode.value =
      isSystemFeishuConnector(props.dataSource.type) && clonedSettings.credential_source === 'system'
    form.value = {
      name: props.dataSource.name,
      type: props.dataSource.type,
      config: {
        credentials: {},
        resource_ids: editConfig.resource_ids || [],
        settings: clonedSettings,
      },
      sync_schedule: props.dataSource.sync_schedule,
      sync_mode: props.dataSource.sync_mode,
      conflict_strategy: props.dataSource.conflict_strategy,
      sync_deletions: props.dataSource.sync_deletions,
    }
    selectedResourceIds.value = form.value.config?.resource_ids || []
    if (isGitLabConnector(form.value.type)) {
      const savedProjects = Array.isArray(form.value.config.settings.projects) ? form.value.config.settings.projects : []
      gitlabProjects.value = savedProjects.map((project: any) => ({
        project_id: String(project.project_id || ''), ref: String(project.ref || ''),
        pathsText: Array.isArray(project.paths) ? project.paths.join('\n') : '',
      }))
    }
    // Pre-fill the Drive root folder_token from the saved resource_ids so the
    // user sees what they previously entered. driveRootLoaded stays false: the
    // tree has not been listed yet, and clicking "load" triggers listResources
    // + revealExistingSelections so pre-existing selections are revealed.
    if (isDriveConnector(form.value.type)) {
      const rids = form.value.config?.resource_ids || []
      if (rids.length > 0) {
        // resource_id is "folderToken" or "folderToken:fileToken"; the root is
        // the first segment.
        driveFolderToken.value = rids[0].split(':')[0]
      }
    }
    tempDsId.value = props.dataSource.id
    // A platform-app wiki source has no space tree. Show the saved targets
    // immediately as pending, then re-validate them through the resolve API
    // (never through listResources without parent_id, which is refused).
    if (usesSystemFeishuWiki.value && (form.value.config.resource_ids || []).length > 0) {
      feishuTargets.value = form.value.config.resource_ids.map(id => ({
        resourceId: id,
        name: id,
        scopeType: id.includes(':') ? 'node' as const : 'space' as const,
        url: '',
        unavailable: false,
      }))
      feishuRestorePending.value = true
    }
  } else {
    replaceCredentialsMode.value = false
    credentialsConfigured.value = false
    originalFeishuSystemMode.value = false
    form.value = {
      name: '',
      type: '',
      config: { credentials: {}, resource_ids: [], settings: {} },
      sync_schedule: DEFAULT_DATA_SOURCE_SCHEDULE,
      sync_mode: DEFAULT_DATA_SOURCE_SYNC_MODE,
      conflict_strategy: 'overwrite',
      sync_deletions: true,
    }
  }
  const session = resourceSession
  loadingBuiltinConfluence.value = true
  loadingBuiltinFeishu.value = true
  try {
    const response = await getConnectorTypes()
    if (session !== resourceSession) return
    const connectors = response?.data || response || []
    const profile = Array.isArray(connectors) ? connectors.find((item: any) => item.type === 'confluence')?.system_account : undefined
    builtinConfluence.value = profile || { enabled: false }
    if (!isEdit.value && form.value.type === 'confluence' && profile?.enabled && !form.value.config.credentials.base_url) useSystemConfluence()

    const feishuConn = Array.isArray(connectors)
      ? connectors.find((item: any) => item.type === 'feishu' || item.type === 'feishu_drive')
      : undefined
    const feishuProfile = feishuConn?.system_account
    builtinFeishu.value = feishuProfile
      ? { enabled: Boolean(feishuProfile.enabled), display_name: feishuProfile.display_name }
      : { enabled: false }
    if (
      !isEdit.value &&
      isSystemFeishuConnector(form.value.type) &&
      builtinFeishu.value.enabled &&
      !form.value.config.credentials.app_id
    ) {
      useSystemFeishu()
    } else if (isEdit.value && usesSystemFeishu.value && !builtinFeishu.value.enabled) {
      testResult.value = 'error'
      testErrorMsg.value = t('datasource.feishuSystem.platformAppUnavailable')
    }
    // Saved wiki targets are re-validated only once the platform app profile is
    // known, so an unavailable platform app shows its own error instead of a
    // misleading "target forbidden".
    if (session === resourceSession && usesSystemFeishuWiki.value && feishuRestorePending.value) {
      void restoreFeishuTargets()
    }
  } catch {
    if (session === resourceSession) {
      builtinConfluence.value = { enabled: false }
      builtinFeishu.value = { enabled: false }
    }
  } finally {
    if (session === resourceSession) {
      loadingBuiltinConfluence.value = false
      loadingBuiltinFeishu.value = false
    }
  }
})

watch(
  () => form.value.config.credentials,
  () => {
    if (needsConnectionTest()) {
      testResult.value = ''
      testErrorMsg.value = ''
    }
  },
  { deep: true },
)

watch(
  rssAuthHeaders,
  () => {
    syncRssAuthHeadersToCredentials()
    if (needsConnectionTest()) {
      testResult.value = ''
      testErrorMsg.value = ''
    }
  },
  { deep: true },
)

watch(
  () => form.value.config.settings.feed_urls,
  () => {
    if (needsConnectionTest()) {
      testResult.value = ''
      testErrorMsg.value = ''
    }
  },
)

function selectType(def: ConnectorDef) {
  if (!def.available) return
  form.value.type = def.type
  form.value.name = t(`datasource.connector.${def.type}`)
  form.value.config.credentials = def.type === "confluence" ? { edition: "server" } : {}
  form.value.config.settings = {}
  if (def.type === 'confluence') {
    form.value.config.settings = { edition: 'server' }
    if (builtinConfluence.value.enabled) useSystemConfluence()
  }
  if (isSystemFeishuConnector(def.type) && builtinFeishu.value.enabled) {
    useSystemFeishu()
  }
  // A new Yuque source opts into the book's folder hierarchy. Only on create:
  // an existing source keeps what it was built with, so the "folder layout is
  // owned by the connector" caveat never applies to sources that predate it.
  if (def.type === 'yuque' && !isEdit.value) {
    form.value.config.settings = { ...form.value.config.settings, folder_mode: 'toc' }
  }
  if (isGitLabConnector(def.type)) addGitLabProject()
  rssAuthHeaders.value = []
  step.value = 1
}

// --- Test connection ---
async function testConnection() {
  if (loadingBuiltinConfluence.value && form.value.type === 'confluence') return
  if (loadingBuiltinFeishu.value && isSystemFeishuConnector(form.value.type)) return
  if (usesSystemFeishu.value && !builtinFeishu.value.enabled) {
    testResult.value = 'error'
    testErrorMsg.value = t('datasource.feishuSystem.platformAppUnavailable')
    MessagePlugin.warning(t('datasource.feishuSystem.platformAppUnavailable'))
    return
  }
  syncRssAuthHeadersToCredentials()
  syncConfluencePublicFieldsToSettings()
  if (!validateRssFeedUrls()) return
  if (!isEdit.value || !credentialsConfigured.value || replaceCredentialsMode.value || feishuCredentialModeChanged.value) {
    const fields = displayedCredentialFields.value
    for (const f of fields) {
      if (f.optional || f.fieldType === 'custom_headers') continue
      if (!form.value.config.credentials[f.key]) {
        MessagePlugin.warning(`${t(f.labelKey)} ${t('datasource.isRequired')}`)
        return
      }
    }
  }

  testing.value = true
  testResult.value = ''
  testErrorMsg.value = ''
  try {
    // The main update endpoint ignores credentials. Only use the saved
    // connection when keeping its credentials; test replacements directly
    // without persisting them until the user saves the data source.
    if (isEdit.value && tempDsId.value && !needsConnectionTest()) {
      await updateDataSource(tempDsId.value, {
        ...form.value,
        knowledge_base_id: props.kbId,
      } as any)
      await validateConnection(tempDsId.value)
    } else {
      const creds: Record<string, any> = (usesSystemConfluence.value || usesSystemFeishu.value)
        ? { credential_source: 'system' }
        : { ...form.value.config.credentials }
      if (form.value.type === 'rss') {
        // validate-credentials is credentials-only; feed URLs live in settings.
        creds.feed_urls = form.value.config.settings.feed_urls
      }
      await validateCredentials(form.value.type, creds)
    }
    testResult.value = 'success'
    MessagePlugin.success(t('datasource.testSuccess'))
  } catch (e: any) {
    testResult.value = 'error'
    testErrorMsg.value = e?.message || e?.error || ''
    MessagePlugin.error(t('datasource.testFailed'))
  }
  testing.value = false
}

// --- Load resources ---
async function loadResources() {
  if (loadingResources.value) return
  const session = resourceSession
  loadingResources.value = true
  try {
    syncConfluencePublicFieldsToSettings()
    if (!tempDsId.value) {
      const res = await createDataSource({
        ...form.value,
        config: buildConfigPayload(),
        knowledge_base_id: props.kbId,
        status: 'paused',
      } as any)
      const created = res?.data || res
      if (session !== resourceSession) {
        if (created?.id) await deleteDataSource(created.id)
        return
      }
      if (!created?.id) throw new Error(t('datasource.resourceLoadFailed'))
      tempDsId.value = created.id
    } else if (!isEdit.value) {
      await updateDataSource(tempDsId.value, {
        ...form.value,
        config: buildConfigPayload(),
        knowledge_base_id: props.kbId,
        status: 'paused',
      } as any)
    }

    if (session !== resourceSession) return
    if (form.value.type === 'confluence') {
      await loadSpacePage()
      // Existing selections stay visible as removable tags, including spaces
      // outside the current result page. Browsing does not enumerate them all.
      return
    }
    const res = await listResources(tempDsId.value)
    if (session !== resourceSession) return
    resources.value = res?.data || res || []
    // Any parent that already arrived with children (connectors returning the
    // full tree, e.g. Notion) needs no further lazy fetch.
    const parentsWithChildren = new Set<string>()
    for (const r of resources.value) {
      if (r.parent_id) parentsWithChildren.add(r.parent_id)
    }
    loadedChildrenIds.value = parentsWithChildren
    loadingChildrenIds.value = new Set<string>()
    // If any resource already has a parent, the connector returned the whole tree
    // up front, so per-node lazy fetching is unnecessary.
    treeFullyLoaded.value = parentsWithChildren.size > 0
    // Auto-expand top-level nodes whose children are already loaded; lazy nodes
    // (children not yet fetched) stay collapsed until the user expands them.
    expandedResourceIds.value = new Set(
      resources.value
        .filter(r => !r.parent_id && r.has_children && parentsWithChildren.has(r.external_id))
        .map(r => r.external_id),
    )
    // When editing a lazily-loaded source, reveal pre-existing selections that
    // live below the (not-yet-loaded) tree so they are visible and checked.
    if (isEdit.value && !treeFullyLoaded.value) {
      const loaded = new Set(resources.value.map(r => r.external_id))
      const hidden = selectedResourceIds.value.filter(id => !loaded.has(id))
      if (hidden.length > 0) void revealExistingSelections(hidden)
    }
  } catch (e: any) {
    if (session !== resourceSession) return
    MessagePlugin.error(e?.message || e?.error || t('datasource.resourceLoadFailed'))
  } finally {
    if (session === resourceSession) loadingResources.value = false
  }
}

// revealExistingSelections asks the backend which ancestors must be expanded to
// surface the current (possibly deeply nested) selection, then loads each level
// so the saved selection becomes visible and correctly checked in the tree.
async function revealExistingSelections(hiddenIds: string[]) {
  if (!tempDsId.value || hiddenIds.length === 0) return
  try {
    const res = await resolveResourceAncestors(tempDsId.value, hiddenIds)
    const ancestors: string[] = res?.data?.ancestors || res?.ancestors || []
    if (ancestors.length === 0) return
    const expanded = new Set(expandedResourceIds.value)
    for (const id of ancestors) expanded.add(id)
    expandedResourceIds.value = expanded
    // Load each ancestor level (children include the next ancestor / the
    // selection itself); calls are independent and dedup on merge.
    await Promise.all(ancestors.map(id => ensureChildrenLoaded(id)))
  } catch (e: any) {
    MessagePlugin.error(e?.message || e?.error || t('datasource.resourceLoadFailed'))
  }
}

function getDescendantIds(id: string): string[] {
  const ids: string[] = []
  const children = childrenMap.value.get(id) || []
  for (const c of children) {
    ids.push(c.external_id)
    ids.push(...getDescendantIds(c.external_id))
  }
  return ids
}

function getAncestorChain(id: string): string[] {
  const chain = [id]
  for (let p = parentMap.value.get(id); p; p = parentMap.value.get(p)) {
    chain.push(p)
  }
  return chain
}

function isCovered(id: string, cover: Set<string>): boolean {
  for (let cur: string | undefined = id; cur; cur = parentMap.value.get(cur)) {
    if (cover.has(cur)) return true
  }
  return false
}

function checkResource(id: string, cover: Set<string>) {
  if (isCovered(id, cover)) return
  const descendants = new Set(getDescendantIds(id))
  for (const d of [...cover]) {
    if (descendants.has(d) || (form.value.type === 'confluence' && !id.startsWith('page:') && d.startsWith(`page:${id}:`))) cover.delete(d)
  }
  cover.add(id)
}

// Removes id from the cover set. If id is covered transitively (an ancestor is
// in the cover set), the ancestor is replaced with explicit entries for each
// sibling along the path so the rest of the subtree stays selected.
function uncheckResource(id: string, cover: Set<string>) {
  const chain = getAncestorChain(id) // [id, parent, ..., root]
  let highestIdx = -1
  for (let i = chain.length - 1; i >= 0; i--) {
    if (cover.has(chain[i])) { highestIdx = i; break }
  }
  if (highestIdx > 0) {
    cover.delete(chain[highestIdx])
    for (let i = highestIdx; i > 0; i--) {
      const parent = chain[i]
      const next = chain[i - 1]
      for (const sib of childrenMap.value.get(parent) || []) {
        if (sib.external_id !== next) cover.add(sib.external_id)
      }
    }
  }
  cover.delete(id)
  const descendants = new Set(getDescendantIds(id))
  for (const d of [...cover]) {
    if (descendants.has(d) || (form.value.type === 'confluence' && !id.startsWith('page:') && d.startsWith(`page:${id}:`))) cover.delete(d)
  }
}

async function toggleResource(id: string) {
  if (changingSelection.value) return
  const cover = new Set(selectedResourceIds.value)
  if ((checkStates.value.get(id) || 'unchecked') === 'unchecked') {
    checkResource(id, cover)
  } else {
    const chain = getAncestorChain(id)
    let coveringAncestor = -1
    chain.forEach((value, index) => { if (cover.has(value)) coveringAncestor = index })
    if (form.value.type === 'confluence' && coveringAncestor > 0) {
      const session = resourceSession
      changingSelection.value = true
      try {
        // Splitting an inherited selection requires every sibling, including
        // later pages. Commit only after the complete split can be represented.
        for (const parent of chain.slice(1, coveringAncestor + 1)) {
          if (!(await ensureChildrenLoaded(parent))) return
          const seen = new Set<string>()
          while (childNextCursors.value.has(parent)) {
            const cursor = childNextCursors.value.get(parent)!
            if (seen.has(cursor) || seen.size >= 10000) throw new Error(t('datasource.resourceLoadFailed'))
            seen.add(cursor)
            if (!(await ensureChildrenLoaded(parent, true))) return
          }
          if (session !== resourceSession) return
        }
      } catch (e: any) {
        if (session === resourceSession) MessagePlugin.error(e?.message || t('datasource.resourceLoadFailed'))
        return
      } finally {
        if (session === resourceSession) changingSelection.value = false
      }
      if (session !== resourceSession) return
    }
    uncheckResource(id, cover)
  }
  selectedResourceIds.value = [...cover]
}

function validateRssFeedUrls(): boolean {
  if (form.value.type !== 'rss') return true
  if (!String(form.value.config.settings.feed_urls || '').trim()) {
    MessagePlugin.warning(`${t('datasource.field.feedUrls')} ${t('datasource.isRequired')}`)
    return false
  }
  return true
}

function validateStep1Fields(): boolean {
  if (form.value.type === 'confluence' && loadingBuiltinConfluence.value) return false
  if (isSystemFeishuConnector(form.value.type) && loadingBuiltinFeishu.value) return false
  if (usesSystemConfluence.value) return true
  if (usesSystemFeishu.value) {
    if (!builtinFeishu.value.enabled) {
      testResult.value = 'error'
      testErrorMsg.value = t('datasource.feishuSystem.platformAppUnavailable')
      MessagePlugin.warning(t('datasource.feishuSystem.platformAppUnavailable'))
      return false
    }
    return true
  }
  syncRssAuthHeadersToCredentials()
  if (!validateRssFeedUrls()) return false
  if (isEdit.value && credentialsConfigured.value && !replaceCredentialsMode.value && !feishuCredentialModeChanged.value) {
    return true
  }

  const fields = displayedCredentialFields.value
  for (const f of fields) {
    if (f.optional || f.fieldType === 'custom_headers') continue
    if (!form.value.config.credentials[f.key]) {
      MessagePlugin.warning(`${t(f.labelKey)} ${t('datasource.isRequired')}`)
      return false
    }
  }
  return true
}

async function nextStep() {
  if (changingSelection.value) return
  if (step.value === 1) {
    if (!validateStep1Fields()) return
    if (needsConnectionTest() && testResult.value !== 'success') {
      await testConnection()
      if ((testResult.value as string) !== 'success') return
    }
  }
  if (step.value === 2 && isDriveConnector(form.value.type)) {
    // folder_token 是 Drive 连接器的必填项：为空就地标错并留在本步,
    // 不允许带着空 token 进入同步策略。
    if (!driveFolderToken.value.trim()) {
      driveFolderTokenError.value = t('datasource.drive.folderTokenRequired')
      return
    }
    driveFolderTokenError.value = ''
  }
  if (step.value === 2 && isGitLabConnector(form.value.type)) {
    syncGitLabProjectsToSettings()
    if (!gitlabProjects.value.some(project => project.project_id.trim())) {
      MessagePlugin.warning(t('datasource.gitlab.projectRequired'))
      return
    }
  }
  if (step.value === 2 && usesSystemFeishuWiki.value && feishuTargets.value.length === 0) {
    MessagePlugin.warning(t('datasource.feishuSystem.targetRequired'))
    return
  }
  step.value++
  if (step.value === 2) {
    // Drive connectors need a user-supplied folder_token before listing.
    // In edit mode with a saved folder_token, auto-load so the saved tree
    // (and any pre-existing selections) are revealed without an extra click.
    // In create mode (no folder_token yet), just show the placeholder.
    if (isDriveConnector(form.value.type)) {
      if (!driveRootLoaded.value && driveFolderToken.value.trim()) {
        void loadDriveRoot()
      }
      return
    }
    if (isGitLabConnector(form.value.type)) return
    // A platform-app wiki source has no space tree to list: the user resolves
    // explicitly named targets instead. Listing here would enumerate every
    // space the platform app can reach (refused by the connector anyway).
    if (usesSystemFeishuWiki.value) return
    loadResources()
  }
}

function prevStep() {
  if (changingSelection.value) return
  step.value--
}

// Build the config payload for Create / Update requests.
//
// Create mode: credentials flow inline so the initial data source row
// already carries them.
//
// Edit mode: credentials NEVER flow through the main PUT — they go via the
// /credentials subresource, committed before the main submit (see
// commitCredentialsIfNeeded). Sending an empty map keeps the backend
// validator happy.
function buildConfigPayload(): Record<string, unknown> {
  syncGitLabProjectsToSettings()
  syncConfluencePublicFieldsToSettings()
  return {
    credentials: (isEdit.value || usesSystemFeishu.value) ? {} : { ...form.value.config.credentials },
    resource_ids: form.value.config.resource_ids,
    settings: form.value.config.settings,
  }
}

async function switchFeishuCredentialModeIfNeeded(dsId: string): Promise<boolean> {
  if (!feishuCredentialModeChanged.value) return true
  const targetMode = usesSystemFeishu.value ? 'system' : 'custom'
  let credentialsPayload: Record<string, any> | undefined
  if (targetMode === 'custom') {
    const filled = Object.entries(form.value.config.credentials).filter(
      ([, v]) => typeof v === 'string' ? v !== '' : v != null,
    )
    credentialsPayload = Object.fromEntries(filled)
  }
  try {
    await switchDataSourceCredentialMode(dsId, targetMode, credentialsPayload)
    credentialModeCommitted.value = true
    originalFeishuSystemMode.value = usesSystemFeishu.value
    credentialsConfigured.value = true
    replaceCredentialsMode.value = false
    form.value.config.credentials = {}
    return true
  } catch (e: any) {
    MessagePlugin.error(e?.message || e?.error || t('credential.saveFailed'))
    return false
  }
}

// When the credential-mode switch is already persisted but the subsequent data
// source update fails, the dialog must not pretend nothing was saved: the mode
// change is irreversible in both directions (custom -> system erases the old
// secret; system -> custom erases what the user just typed). The row itself
// stays consistent because the switch never touches resource_ids — it keeps the
// pre-edit scope — so the failure is surfaced and a retry only re-runs the PUT.

// In edit mode, when the user opted in to Replace credentials and typed at
// least one value, commit it to /credentials before the main PUT. Aborts
// the whole submit on failure so we don't leave the row partially saved.
async function commitCredentialsIfNeeded(dsId: string): Promise<boolean> {
  if (usesSystemConfluence.value || usesSystemFeishu.value) return true
  if (!isEdit.value || !replaceCredentialsMode.value) return true
  syncRssAuthHeadersToCredentials()
  syncConfluencePublicFieldsToSettings()
  const filled = Object.entries(form.value.config.credentials).filter(
    ([, v]) => typeof v === 'string' ? v !== '' : v != null,
  )
  if (filled.length === 0) return true
  try {
    await putDataSourceCredentials(dsId, Object.fromEntries(filled))
    credentialsConfigured.value = true
    replaceCredentialsMode.value = false
    form.value.config.credentials = {}
    rssAuthHeaders.value = []
    return true
  } catch (e: any) {
    MessagePlugin.error(e?.message || e?.error || t('credential.saveFailed'))
    return false
  }
}

// --- Final submit ---
async function handleSubmit() {
  if (changingSelection.value) return
  form.value.config.resource_ids = selectedResourceIds.value
  submitting.value = true
  try {
    let dataSourceId = tempDsId.value

    if (tempDsId.value) {
      // Execute atomic credential mode transition first (if the user changed
      // between platform default app and custom app in edit mode), before
      // updating datasource fields or resource scope.
      const modeSwitched = await switchFeishuCredentialModeIfNeeded(tempDsId.value)
      if (!modeSwitched) {
        submitting.value = false
        return
      }
      // Commit credential replacement BEFORE the main PUT so a validation
      // failure on credentials doesn't leave us with an updated row that
      // still points at the old broken token.
      const credsOk = await commitCredentialsIfNeeded(tempDsId.value)
      if (!credsOk) {
        submitting.value = false
        return
      }
      await updateDataSource(tempDsId.value, {
        ...form.value,
        config: buildConfigPayload(),
        knowledge_base_id: props.kbId,
        status: 'active',
      } as any)
    } else {
      const res = await createDataSource({
        ...form.value,
        config: buildConfigPayload(),
        knowledge_base_id: props.kbId,
        status: 'active',
      } as any)
      const created = res?.data || res
      dataSourceId = created.id
      tempDsId.value = created.id
    }

    if (isEdit.value) {
      MessagePlugin.warning(t('datasource.updateSuccessSyncHint'))
    } else {
      try {
        await triggerSync(dataSourceId)
        MessagePlugin.success(t('datasource.createAndSyncSuccess'))
      } catch (e: any) {
        MessagePlugin.warning(e?.message || e?.error || t('datasource.createButSyncFailed'))
      }
    }

    emit('saved')
    // The preview source only existed to resolve targets during editing; the
    // original row now carries the final selection, so drop the preview.
    discardTargetPreviewDraft()
    // Clear before close — otherwise the visible watcher treats the just-saved
    // row as an abandoned temp draft and DELETEs it (loadResources creates the
    // row early at step 2 with tempDsId).
    tempDsId.value = ''
    credentialModeCommitted.value = false
    visible.value = false
  } catch (e: any) {
    if (credentialModeCommitted.value) {
      // The mode switch already landed; only the data source update failed.
      // Say so plainly: re-opening the editor shows the new mode and the old
      // (unchanged) resource scope, and saving again applies the new selection.
      MessagePlugin.error(t('datasource.feishuSystem.modeSavedScopePending'))
    } else {
      MessagePlugin.error(e?.message || e?.error || t('datasource.saveFailed'))
    }
  }
  submitting.value = false
}

function handleClose() {
  visible.value = false
}

async function handleDrawerConfirm() {
  if (step.value === 1 || step.value === 2) {
    await nextStep()
  } else if (step.value === 3) {
    handleSubmit()
  }
}

const selectedResourceCount = computed(() => {
  let count = 0
  for (const state of checkStates.value.values()) {
    if (state === 'checked') count++
  }
  return count
})

const hasExpandableNodes = computed(() => resources.value.some(r => r.has_children))

function resourceIconName(r: Resource): string {
  if (r.has_children) return 'folder'
  switch (r.type) {
    case 'wiki_space':
      return 'root-list'
    case 'book':
      return 'book'
    case 'doc_category':
      return 'folder-open'
    default:
      return 'file'
  }
}

async function expandAllNodes() {
  const run = ++expansionRun
  const session = resourceSession
  const expandable = resources.value.filter(r => r.has_children &&
    (form.value.type !== 'confluence' || spaceRootIds.value.has(getAncestorChain(r.external_id).at(-1)!)))
  expandedResourceIds.value = new Set(expandable.map(r => r.external_id))
  let nextIndex = 0
  async function worker() {
    while (run === expansionRun && session === resourceSession && nextIndex < expandable.length) {
      const r = expandable[nextIndex++]
      if (expandedResourceIds.value.has(r.external_id)) await ensureChildrenLoaded(r.external_id)
    }
  }
  await Promise.all(Array.from({ length: Math.min(4, expandable.length) }, () => worker()))
}

function collapseAllNodes() {
  expansionRun++
  expandedResourceIds.value = new Set()
}

const resourceTypeLabelMap: Record<string, string> = {
  wiki_space: 'datasource.resourceType.wikiSpace',
  doc_category: 'datasource.resourceType.docCategory',
  book: 'datasource.resourceType.book',
}

function resourceTypeLabel(type: string): string {
  const key = resourceTypeLabelMap[type]
  if (key) return t(key)
  return ''
}

function shouldShowResourceType(type: string): boolean {
  return !!resourceTypeLabelMap[type]
}

function resourceRowState(id: string): CheckState {
  return checkStates.value.get(id) || 'unchecked'
}

const stepTitles = computed(() => [
  t('datasource.step.selectType'),
  t('datasource.step.credentials'),
  t('datasource.step.resources'),
  t('datasource.step.strategy'),
])

const drawerTitle = computed(() =>
  isEdit.value ? t('datasource.editTitle') : t('datasource.createTitle'),
)

const drawerDescription = computed(() => stepTitles.value[step.value] ?? '')

const drawerConfirmText = computed(() => {
  if (step.value === 3) {
    return isEdit.value ? t('datasource.save') : t('datasource.createAndSync')
  }
  if (step.value >= 1) return t('datasource.next')
  return t('common.save')
})
</script>

<template>
  <SettingDrawer
    v-model:visible="visible"
    :title="drawerTitle"
    :description="drawerDescription"
    :class="[form.type ? `datasource-editor-drawer datasource-editor-drawer--${form.type}` : 'datasource-editor-drawer', { 'ds-fixed-step': step === 2 && !isGitLabConnector(form.type) }]"
    :hide-footer="step === 0"
    :confirm-text="drawerConfirmText"
    :confirm-loading="submitting || changingSelection || (step === 1 && (testing || (form.type === 'confluence' && loadingBuiltinConfluence) || (isSystemFeishuConnector(form.type) && loadingBuiltinFeishu)))"
    storage-key="setting-drawer:width:datasource-editor"
    width="640px"
    @confirm="handleDrawerConfirm"
    @cancel="handleClose"
  >
    <template v-if="form.type && getDatasourceIconUrl(form.type)" #headerIcon>
      <img
        :src="getDatasourceIconUrl(form.type)"
        :alt="form.type"
        class="datasource-header-icon__img"
      >
    </template>

    <template v-if="step === 1" #footer-left>
      <t-button v-if="!isEdit" variant="outline" @click="step = 0">
        {{ t('datasource.back') }}
      </t-button>
      <t-button variant="outline" :loading="testing" @click="testConnection">
        <template #icon>
          <t-icon
            v-if="!testing && testResult === 'success'"
            name="check-circle-filled"
            class="status-icon available"
          />
          <t-icon
            v-else-if="!testing && testResult === 'error'"
            name="close-circle-filled"
            class="status-icon unavailable"
          />
        </template>
        {{ testing ? t('model.editor.testing') : t('datasource.testConnection') }}
      </t-button>
      <span
        v-if="testResult"
        :class="['footer-test-message', testResult === 'success' ? 'success' : 'error']"
        :title="testResult === 'error' ? testErrorMsg : t('datasource.connected')"
      >
        {{
          testResult === 'success'
            ? t('datasource.connected')
            : (testErrorMsg || t('datasource.connectionFailed'))
        }}
      </span>
    </template>

    <template v-else-if="step === 2 || step === 3" #footer-left>
      <t-button variant="outline" @click="prevStep">
        {{ t('datasource.back') }}
      </t-button>
      <t-button
        v-if="isSystemFeishuConnector(form.type) || form.type === 'lark' || form.type === 'lark_drive'"
        variant="outline"
        :loading="probingResources"
        :disabled="!tempDsId || !selectedResourceIds.length || selectedResourceIds.length > 20 || replaceCredentialsMode || feishuCredentialModeChanged"
        @click="checkSelectedResourceAccess"
      >{{ t('datasource.resourceAccess.check') }}</t-button>
    </template>

    <t-alert v-if="resourceAccessReport" :theme="resourceAccessReport.all_metadata_verified ? 'success' : 'warning'" class="mb-3">
      <p>{{ t(resourceAccessReport.all_metadata_verified ? 'datasource.resourceAccess.verified' : 'datasource.resourceAccess.failed') }}</p>
      <p>{{ t('datasource.resourceAccess.boundary') }}</p>
      <p v-for="check in resourceAccessReport.checks.filter(item => !item.metadata_verified)" :key="check.index">
        {{ t('datasource.resourceAccess.resourceNumber', { index: check.index + 1 }) }}: {{ check.message }}
      </p>
    </t-alert>

    <!-- Step indicator -->
    <div class="ds-steps">
      <div
        v-for="(title, i) in stepTitles"
        :key="i"
        :class="['ds-step', { active: step === i, done: step > i }]"
      >
        <span class="ds-step-num">
          <t-icon v-if="step > i" name="check" class="ds-step-check" />
          <template v-else>{{ i + 1 }}</template>
        </span>
        <span class="ds-step-title">{{ title }}</span>
      </div>
    </div>

    <!-- Step 0: Select connector type -->
    <section v-if="step === 0" class="setting-drawer__section">
      <h4 class="setting-drawer__section-title">{{ t('datasource.step.selectType') }}</h4>
      <div class="ds-type-grid">
        <button
          v-for="def in connectorDefs"
          :key="def.type"
          type="button"
          :class="['ds-type-card', { disabled: !def.available }]"
          :disabled="!def.available"
          @click="selectType(def)"
        >
          <div class="ds-type-header">
            <DataSourceTypeIcon :type="def.type" :size="20" />
            <span class="ds-type-name">{{ t(`datasource.connector.${def.type}`) }}</span>
            <span v-if="!def.available" class="ds-type-soon">{{ t('datasource.comingSoon') }}</span>
          </div>
          <div class="ds-type-desc">{{ t(`datasource.connectorDesc.${def.type}`) }}</div>
        </button>
      </div>
    </section>

    <!-- Step 1: Credentials -->
    <template v-if="step === 1">
      <div
        v-if="currentDef && currentDef.requiredPermissions.length > 0 && !usesSystemFeishu"
        class="ds-setup-guide ds-setup-guide--standalone"
      >
        <button
          type="button"
          class="ds-setup-guide__toggle"
          :aria-expanded="prereqExpanded"
          @click="prereqExpanded = !prereqExpanded"
        >
          <t-icon name="info-circle-filled" size="15px" class="ds-setup-guide__icon" />
          <span class="ds-setup-guide__summary">
            {{ t(`datasource.prereqBarText_${form.type}`, t('datasource.prereqBarText')) }}
          </span>
          <t-icon
            :name="prereqExpanded ? 'chevron-up' : 'chevron-down'"
            size="14px"
            class="ds-setup-guide__chevron"
          />
        </button>
        <div v-if="prereqExpanded" class="ds-setup-guide__body">
          <ol class="ds-setup-steps">
            <li class="ds-setup-step">
              <span class="ds-setup-step__title">{{ t(`datasource.prereqStep1Brief_${form.type}`,
                t('datasource.prereqBotBrief')) }}</span>
              <span class="ds-setup-step__desc">{{ t(`datasource.prereqStep1Desc_${form.type}`,
                t('datasource.prereqBotDesc')) }}</span>
            </li>
            <li class="ds-setup-step">
              <span class="ds-setup-step__title">{{ t(`datasource.prereqStep2Brief_${form.type}`,
                t('datasource.prereqPermBrief')) }}</span>
              <span class="ds-setup-step__desc">
                <template v-if="!t(`datasource.prereqStep2Desc_${form.type}`)">
                  <code
                    v-for="perm in currentDef.requiredPermissions"
                    :key="perm"
                    class="ds-perm-tag"
                  >{{ perm }}</code>
                </template>
                <template v-else>{{ t(`datasource.prereqStep2Desc_${form.type}`) }}</template>
              </span>
            </li>
            <li class="ds-setup-step">
              <span class="ds-setup-step__title">{{ t(`datasource.prereqStep3Brief_${form.type}`,
                t('datasource.prereqMemberBrief')) }}</span>
              <span class="ds-setup-step__desc">{{ t(`datasource.prereqStep3Desc_${form.type}`,
                t('datasource.prereqMemberDesc')) }}</span>
            </li>
          </ol>
          <a
            v-if="currentDef.permissionPageUrl"
            :href="currentDef.permissionPageUrl"
            target="_blank"
            rel="noopener"
            class="doc-link ds-setup-guide__link"
          >
            {{ t(`datasource.prereqOpenConsole_${form.type}`, t('datasource.prereqOpenConsole')) }}
            <t-icon name="link" class="link-icon" />
          </a>
        </div>
      </div>

      <section class="setting-drawer__section">
        <h4 class="setting-drawer__section-title">{{ t('datasource.sectionBasic') }}</h4>

        <div v-if="currentDef?.docUrl" class="inline-alert">
          <t-icon name="info-circle-filled" class="inline-alert__icon" />
          <span class="inline-alert__text">{{ t('datasource.docHint') }}</span>
          <a
            :href="currentDef.docUrl"
            target="_blank"
            rel="noopener"
            class="inline-alert__action doc-link"
          >
            {{ t('datasource.openDoc') }}
            <t-icon name="link" class="link-icon" />
          </a>
        </div>

        <div class="form-item">
          <label class="form-label required">{{ t('datasource.nameLabel') }}</label>
          <t-input v-model="form.name" :placeholder="t('datasource.namePlaceholder')" />
        </div>
      </section>

      <section v-if="form.type === 'rss'" class="setting-drawer__section">
        <h4 class="setting-drawer__section-title">{{ t('datasource.field.feedUrls') }}</h4>
        <div class="form-item">
          <label class="form-label required">{{ t('datasource.field.feedUrls') }}</label>
          <t-textarea
            v-model="form.config.settings.feed_urls"
            placeholder="https://example.com/feed.xml"
            :autosize="{ minRows: 2, maxRows: 6 }"
            autocomplete="off"
            spellcheck="false"
          />
          <p class="form-desc">{{ t('datasource.field.feedUrlsHint') }}</p>
        </div>
      </section>

      <section class="setting-drawer__section">
        <h4 class="setting-drawer__section-title">{{ t('datasource.credentialsLabel') }}</h4>

        <div v-if="(form.type === 'confluence' && loadingBuiltinConfluence) || (isSystemFeishuConnector(form.type) && loadingBuiltinFeishu)" class="form-item"><t-loading /></div>
        <div v-else-if="usesSystemConfluence" class="form-item">
          <p class="form-desc">{{ t('datasource.confluence.systemAccountHint') }}</p>
          <p v-if="builtinConfluence.base_url" class="form-desc">{{ builtinConfluence.base_url }}</p>
          <p v-if="!builtinConfluence.enabled" class="form-desc">{{ t('datasource.confluence.systemAccountUnavailable') }}</p>
        </div>
        <div v-else-if="usesSystemFeishu" class="form-item">
          <div class="feishu-system-card" :class="{ 'is-unavailable': !builtinFeishu.enabled }">
            <div class="feishu-system-card__header">
              <span class="feishu-system-card__badge">{{ t('datasource.feishuSystem.platformAppBadge') }}</span>
              <strong class="feishu-system-card__name">{{ feishuPlatformAppDisplayName }}</strong>
              <span
                class="feishu-system-card__status"
                :class="builtinFeishu.enabled ? 'is-ready' : 'is-disabled'"
              >
                {{
                  builtinFeishu.enabled
                    ? t('datasource.feishuSystem.platformAppConfigured')
                    : t('datasource.feishuSystem.platformAppUnavailable')
                }}
              </span>
            </div>
            <p class="form-desc feishu-system-card__desc">
              {{
                builtinFeishu.enabled
                  ? t('datasource.feishuSystem.platformAppHint', { name: feishuPlatformAppDisplayName })
                  : t('datasource.feishuSystem.platformAppUnavailable')
              }}
            </p>
            <div class="feishu-system-card__auth">
              <div class="feishu-system-card__auth-title">
                <t-icon name="info-circle-filled" size="14px" />
                <span>{{ t('datasource.feishuSystem.authGuideTitle') }}</span>
              </div>
              <p class="form-desc feishu-system-card__auth-text">
                {{
                  form.type === 'feishu_drive'
                    ? t('datasource.feishuSystem.driveAuthHint', { name: feishuPlatformAppDisplayName })
                    : t('datasource.feishuSystem.wikiAuthHint', { name: feishuPlatformAppDisplayName })
                }}
              </p>
            </div>
            <p v-if="feishuCredentialModeChanged" class="form-desc feishu-system-card__notice">
              {{ t('datasource.feishuSystem.modeSwitchNotice') }}
            </p>
            <div class="feishu-system-card__actions">
              <t-button size="small" variant="text" class="feishu-mode-switch-btn" @click="useCustomFeishu">
                {{ t('datasource.feishuSystem.useCustomApp') }}
              </t-button>
            </div>
          </div>
        </div>
        <template v-else>
          <div v-if="isSystemFeishuConnector(form.type)" class="form-item feishu-custom-banner">
            <div
              class="feishu-custom-banner__box"
              :class="{ 'is-warning': !builtinFeishu.enabled }"
            >
              <p class="form-desc">
                {{
                  builtinFeishu.enabled
                    ? t('datasource.feishuSystem.customModeHint')
                    : t('datasource.feishuSystem.platformAppUnavailable')
                }}
              </p>
              <p v-if="feishuCredentialModeChanged" class="form-desc feishu-system-card__notice">
                {{ t('datasource.feishuSystem.modeSwitchNotice') }}
              </p>
              <t-button
                v-if="builtinFeishu.enabled"
                size="small"
                variant="text"
                class="feishu-mode-switch-btn"
                @click="useSystemFeishu"
              >
                {{ t('datasource.feishuSystem.useSystemApp', { name: feishuPlatformAppDisplayName }) }}
              </t-button>
            </div>
          </div>
          <div v-if="isEdit && credentialsConfigured && !replaceCredentialsMode && !feishuCredentialModeChanged" class="form-item">
          <div
            class="credential-faux-input"
            :class="{ 'is-confirm-remove': pendingRemoveCredentials }"
            :title="pendingRemoveCredentials ? '' : t('credential.configured')"
          >
            <template v-if="pendingRemoveCredentials">
              <t-icon name="error-circle-filled" class="credential-status-icon warn" />
              <span class="credential-faux-text danger">{{ t('credential.confirmRemovePrompt') }}</span>
              <div class="credential-actions">
                <t-button size="small" variant="text" @click="cancelPendingRemoveCredentials">
                  {{ t('common.cancel') }}
                </t-button>
                <span class="action-divider" />
                <t-button
                  size="small"
                  variant="text"
                  theme="danger"
                  :loading="removingCredentials"
                  @click="confirmRemoveCredentials"
                >
                  {{ t('credential.confirmRemove') }}
                </t-button>
              </div>
            </template>
            <template v-else>
              <t-icon name="check-circle-filled" class="credential-status-icon success" />
              <span class="credential-faux-text">{{ t('credential.configured') }}</span>
              <div class="credential-actions">
                <t-button size="small" variant="text" @click="enterReplaceCredentials">
                  {{ t('credential.update') }}
                </t-button>
                <span class="action-divider" />
                <t-button size="small" variant="text" theme="danger" @click="requestRemoveCredentials">
                  {{ t('credential.remove') }}
                </t-button>
              </div>
            </template>
          </div>
        </div>

        <div
          v-else-if="isEdit && !credentialsConfigured && !replaceCredentialsMode && !feishuCredentialModeChanged"
          class="form-item"
        >
          <div
            class="credential-faux-input is-empty"
            @click="enterReplaceCredentials"
          >
            <t-icon name="lock-on" class="credential-status-icon muted" />
            <span class="credential-faux-text muted">{{ t('credential.unconfigured') }}</span>
            <div class="credential-actions">
              <t-button size="small" variant="text" theme="primary" @click.stop="enterReplaceCredentials">
                {{ t('credential.configure') }}
              </t-button>
            </div>
          </div>
        </div>

        <template v-else-if="credentialsInputVisible">
          <div v-if="form.type === 'confluence'" class="form-item">
            <label class="form-label">{{ t('datasource.field.confluenceEdition') }}</label>
            <t-select v-model="form.config.credentials.edition">
              <t-option value="server" :label="t('datasource.field.confluenceEditionServer')" />
              <t-option value="cloud" :label="t('datasource.field.confluenceEditionCloud')" />
            </t-select>
          </div>
          <div
            v-for="field in displayedCredentialFields"
            :key="field.key"
            class="form-item"
          >
            <template v-if="field.fieldType === 'custom_headers'">
              <div class="custom-headers-header">
                <label class="form-label" style="margin-bottom: 0;">{{ t(field.labelKey) }}</label>
                <t-button variant="text" size="small" theme="primary" @click="addRssAuthHeader">
                  <template #icon><t-icon name="add" /></template>
                  {{ t('model.editor.customHeadersAdd') }}
                </t-button>
              </div>
              <p v-if="field.hintKey" class="form-desc custom-headers-desc">{{ t(field.hintKey) }}</p>
              <div v-if="rssAuthHeaders.length > 0" class="custom-headers-list">
                <div v-for="(item, idx) in rssAuthHeaders" :key="idx" class="custom-header-row">
                  <t-input
                    v-model="item.key"
                    :placeholder="t('model.editor.customHeadersKeyPlaceholder')"
                    class="custom-header-key"
                    autocomplete="off"
                    spellcheck="false"
                  />
                  <t-input
                    v-model="item.value"
                    :placeholder="t('model.editor.customHeadersValuePlaceholder')"
                    class="custom-header-value"
                    autocomplete="off"
                    spellcheck="false"
                  />
                  <t-button
                    variant="text"
                    shape="square"
                    size="small"
                    class="custom-header-remove"
                    :aria-label="t('common.delete')"
                    @click="removeRssAuthHeader(idx)"
                  >
                    <t-icon name="close" />
                  </t-button>
                </div>
              </div>
            </template>
            <template v-else>
              <label class="form-label" :class="{ required: !field.optional }">
                {{ t(field.labelKey) }}
              </label>
              <t-textarea
                v-if="field.multiline"
                v-model="form.config.credentials[field.key]"
                :placeholder="field.placeholder || t('credential.inputPlaceholder')"
                :autosize="{ minRows: 2, maxRows: 6 }"
                autocomplete="off"
                spellcheck="false"
              />
              <t-input
                v-else
                v-model="form.config.credentials[field.key]"
                :placeholder="field.placeholder || t('credential.inputPlaceholder')"
                :type="field.secret ? 'password' : 'text'"
                autocomplete="off"
                spellcheck="false"
              >
                <template v-if="field.secret" #prefix-icon><t-icon name="lock-on" /></template>
              </t-input>
              <p v-if="field.hintKey" class="form-desc">{{ t(field.hintKey) }}</p>
            </template>
          </div>
          <div v-if="isEdit && replaceCredentialsMode" class="credential-edit-actions">
            <t-button size="small" variant="text" @click="cancelReplaceCredentials">
              {{ t('common.cancel') }}
            </t-button>
          </div>
        </template>
        </template>
        <t-button v-if="form.type === 'confluence' && builtinConfluence.enabled && !usesSystemConfluence && !loadingBuiltinConfluence" variant="text" @click="useSystemConfluence">{{ t('datasource.confluence.useSystemAccount') }}</t-button>
      </section>
    </template>

    <!-- Step 2: Select resources -->
    <section v-if="step === 2" class="setting-drawer__section ds-resource-section">
      <template v-if="isGitLabConnector(form.type)">
        <h4 class="setting-drawer__section-title">{{ t('datasource.gitlab.projects') }}</h4>
        <p class="ds-resource-hint">{{ t('datasource.gitlab.projectsHint') }}</p>
        <div class="gitlab-project-list">
          <div v-for="(project, index) in gitlabProjects" :key="index" class="gitlab-project-row">
            <div class="gitlab-project-row__header">
              <strong>{{ t('datasource.gitlab.project') }} {{ index + 1 }}</strong>
              <t-button variant="text" size="small" theme="danger" @click="removeGitLabProject(index)"><t-icon name="delete" /></t-button>
            </div>
            <label class="form-label required">{{ t('datasource.gitlab.projectId') }}</label>
            <t-input v-model="project.project_id" :placeholder="t('datasource.gitlab.projectIdPlaceholder')" />
            <label class="form-label">{{ t('datasource.gitlab.ref') }}</label>
            <t-input v-model="project.ref" :placeholder="t('datasource.gitlab.refPlaceholder')" />
            <label class="form-label">{{ t('datasource.gitlab.paths') }}</label>
            <t-textarea v-model="project.pathsText" :placeholder="t('datasource.gitlab.pathsPlaceholder')" :autosize="{ minRows: 2, maxRows: 5 }" />
          </div>
          <t-button variant="outline" @click="addGitLabProject"><template #icon><t-icon name="add" /></template>{{ t('datasource.gitlab.addProject') }}</t-button>
        </div>
      </template>
      <template v-else>
      <h4 class="setting-drawer__section-title">{{ t('datasource.step.resources') }}</h4>
      <p class="ds-resource-hint">
        {{ usesSystemFeishuWiki ? t('datasource.feishuSystem.targetHint') : t('datasource.resourceHint') }}
      </p>

      <!-- Explicit wiki targets: the platform-managed Feishu app is a
           tenant-wide identity, so this picker never lists spaces. The user
           names each target (link or token); only those are resolved. -->
      <div v-if="usesSystemFeishuWiki" class="feishu-target-picker">
        <label class="drive-folder-input__label required">{{ t('datasource.feishuSystem.targetLabel') }}</label>
        <div class="drive-folder-input__row">
          <t-input
            v-model="feishuTargetInput"
            :placeholder="t('datasource.feishuSystem.targetPlaceholder')"
            :status="feishuTargetError ? 'error' : 'default'"
            :tips="feishuTargetError || t('datasource.feishuSystem.targetTips')"
            clearable
            @enter="loadFeishuTarget"
            @input="feishuTargetError = ''"
          />
          <t-button theme="primary" :loading="loadingFeishuTargets" @click="loadFeishuTarget">
            {{ t('datasource.feishuSystem.targetAdd') }}
          </t-button>
        </div>

        <div v-if="restoringFeishuTargets" class="ds-loading-center"><t-loading /></div>
        <ul v-else-if="feishuTargets.length" class="feishu-target-list" role="list">
          <li
            v-for="target in feishuTargets"
            :key="target.resourceId"
            class="feishu-target-item"
            :class="{ 'is-unavailable': target.unavailable }"
            role="listitem"
          >
            <t-icon :name="target.scopeType === 'space' ? 'root-list' : 'file'" size="16px" />
            <span class="feishu-target-item__name" :title="target.name">{{ target.name }}</span>
            <t-tag size="small" variant="light">{{ feishuTargetScopeLabel(target) }}</t-tag>
            <t-tag v-if="target.unavailable" size="small" theme="warning" variant="light">
              {{ t('datasource.feishuSystem.targetUnavailable') }}
            </t-tag>
            <code v-if="target.unavailable" class="feishu-target-item__id">{{ target.resourceId }}</code>
            <a
              v-if="target.url && !target.unavailable"
              :href="target.url"
              target="_blank"
              rel="noopener noreferrer"
              class="feishu-target-item__link"
              :aria-label="t('datasource.feishuSystem.targetOpen')"
            >
              <t-icon name="link" size="14px" />
            </a>
            <button
              type="button"
              class="feishu-target-item__remove"
              :aria-label="t('datasource.feishuSystem.targetRemove')"
              :disabled="loadingFeishuTargets"
              @click="removeFeishuTarget(target.resourceId)"
            >
              <t-icon name="close" size="14px" />
            </button>
          </li>
        </ul>
        <p v-else-if="!restoringFeishuTargets" class="ds-resource-hint">
          {{ t('datasource.feishuSystem.targetEmpty') }}
        </p>
        <p class="ds-resource-hint">{{ t('datasource.feishuSystem.targetScopeHint') }}</p>
      </div>

      <template v-if="!usesSystemFeishuWiki">
      <!-- Drive (云盘) root input: shown alongside the tree (not as a switch).
           The user supplies a folder_token (or a Drive folder URL) and clicks
           "load"; the tree below stays as a placeholder until load succeeds.
           Other connectors skip this and go straight to the tree. -->
      <div v-if="isDriveConnector(form.type)" class="drive-folder-input">
        <label class="drive-folder-input__label required">
          {{ t('datasource.drive.folderTokenLabel') }}
          <t-tooltip :content="t('datasource.drive.rootNotSupportedHint')" placement="top">
            <t-icon name="help-circle" class="drive-folder-input__help" />
          </t-tooltip>
        </label>
        <div class="drive-folder-input__row">
          <t-input
            v-model="driveFolderToken"
            :placeholder="t('datasource.drive.folderTokenPlaceholder')"
            :status="driveFolderTokenError ? 'error' : 'default'"
            :tips="driveFolderTokenError ? driveFolderTokenError : t('datasource.drive.shareHint')"
            clearable
            @enter="loadDriveRoot"
            @input="driveFolderTokenError = ''"
          />
          <t-button theme="primary" :loading="loadingResources" @click="loadDriveRoot">
            {{ t('datasource.drive.load') }}
          </t-button>
        </div>
      </div>

      <!-- Drive placeholder before the first load: the tree cannot render until
           a folder_token is supplied and loaded. Non-Drive connectors never hit
           this branch. -->
      <div
        v-if="isDriveConnector(form.type) && !driveRootLoaded && !loadingResources"
        class="ds-resource-empty ds-drive-placeholder"
      >
        <p class="ds-empty-title">{{ t('datasource.drive.placeholderTitle') }}</p>
        <p class="ds-empty-desc">{{ t('datasource.drive.placeholderDesc') }}</p>
      </div>

      <div v-else-if="loadingResources" class="ds-loading-center"><t-loading /></div>
      <div v-else-if="resources.length > 0 || form.type === 'confluence'" class="resource-picker">
        <form v-if="form.type === 'confluence'" class="resource-picker__search" @submit.prevent="loadSpacePage()">
          <t-input v-model="spaceSearch" :placeholder="t('datasource.picker.searchPlaceholder')" :aria-label="t('datasource.picker.searchPlaceholder')" clearable />
          <t-button type="submit" :loading="loadingSpacePage">{{ t('datasource.picker.search') }}</t-button>
          <t-button v-if="spaceSearch || activeSpaceSearch" variant="text" @click="spaceSearch = ''; loadSpacePage()">{{ t('datasource.picker.clear') }}</t-button>
        </form>
        <div v-if="form.type === 'confluence' && selectedResourceLabels.length" class="resource-picker__selected">
          <t-tag v-for="item in selectedTagLabels" :key="item.id" :closable="!changingSelection" @close="removeSelectedResource(item.id)">
            <button type="button" class="resource-picker__locate" :title="t('datasource.picker.locate')" :disabled="!!locatingResource" @click="locateSelectedResource(item.id)">
              <t-loading v-if="locatingResource === item.id" size="small" />{{ item.name }}
            </button>
          </t-tag>
          <t-pagination v-if="selectedResourceLabels.length > 50" v-model:current="selectedTagPage" :total="selectedResourceLabels.length" :page-size="50" size="small" simple />
        </div>
        <div class="resource-picker__toolbar">
          <span class="resource-picker__count">
            {{ t('knowledgeBase.selectedCount', { count: selectedResourceCount }) }}
          </span>
          <div v-if="hasExpandableNodes" class="resource-picker__actions">
            <button type="button" class="resource-picker__action" @click="expandAllNodes">
              {{ t('knowledgeStages.expandBranch') }}
            </button>
            <span class="resource-picker__action-sep" aria-hidden="true">·</span>
            <button type="button" class="resource-picker__action" @click="collapseAllNodes">
              {{ t('knowledgeStages.collapseBranch') }}
            </button>
          </div>
        </div>
        <p v-if="changingSelection" role="status">{{ t('datasource.picker.updatingSelection') }}</p>
        <DynamicScroller ref="resourceScroller" class="resource-picker__list" role="tree" :items="visibleTree" :min-item-size="36" key-field="key" :buffer="240">
          <template #before>
            <p v-if="form.type === 'confluence' && !visibleTree.length && !loadingSpacePage" class="resource-picker__notice">{{ t('datasource.picker.noMatches') }}</p>
          </template>
          <template #default="{ item, index, active }">
          <DynamicScrollerItem :item="item" :active="active" :data-index="index" :size-dependencies="[item.resource.name, item.noticeAfter, item.loadMoreAfter, childPageErrors.get(item.resource.external_id)]">
          <template v-for="{ resource: r, depth, noticeAfter, loadMoreAfter } in [item]" :key="item.key">
          <div v-if="loadMoreAfter" class="resource-picker__more" :style="{ '--depth': depth }">
            <t-button variant="text" :loading="loadingChildrenIds.has(r.external_id)" @click="ensureChildrenLoaded(r.external_id, true)">
              {{ childPageErrors.has(r.external_id) ? t('datasource.retryLoadResources') : t('datasource.picker.loadMore') }}
            </t-button>
            <p v-if="childPageErrors.has(r.external_id)" class="resource-picker__error" role="alert">{{ childPageErrors.get(r.external_id) }}</p>
          </div>
          <div
            v-else-if="!noticeAfter"
            class="resource-picker__row"
            :class="{
              'is-checked': resourceRowState(r.external_id) === 'checked',
              'is-indeterminate': resourceRowState(r.external_id) === 'indeterminate',
            }"
            :style="{ '--depth': depth }"
            role="treeitem"
            :aria-disabled="changingSelection"
            :aria-expanded="r.has_children ? expandedResourceIds.has(r.external_id) : undefined"
            @click="toggleResource(r.external_id)"
          >
            <button
              v-if="r.has_children"
              type="button"
              class="resource-picker__expand"
              :aria-label="expandedResourceIds.has(r.external_id)
                ? t('knowledgeStages.collapseBranch')
                : t('knowledgeStages.expandBranch')"
              @click.stop="toggleExpand(r.external_id)"
            >
              <t-loading v-if="loadingChildrenIds.has(r.external_id)" size="12px" />
              <t-icon
                v-else
                :name="expandedResourceIds.has(r.external_id) ? 'chevron-down' : 'chevron-right'"
                size="12px"
              />
            </button>
            <span v-else class="resource-picker__expand-spacer" aria-hidden="true" />
            <span
              class="resource-picker__check"
              :class="{
                'is-checked': resourceRowState(r.external_id) === 'checked',
                'is-indeterminate': resourceRowState(r.external_id) === 'indeterminate',
              }"
              aria-hidden="true"
            >
              <svg
                v-if="resourceRowState(r.external_id) === 'checked'"
                width="10"
                height="10"
                viewBox="0 0 12 12"
                fill="none"
              >
                <path
                  d="M10 3L4.5 8.5L2 6"
                  stroke="#fff"
                  stroke-width="2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
            </span>
            <span class="resource-picker__icon" aria-hidden="true">
              <t-icon :name="resourceIconName(r)" size="16px" />
            </span>
            <span class="resource-picker__label">
              <span class="resource-picker__name" :title="r.name || t('datasource.untitled')">
                {{ r.name || t('datasource.untitled') }}
              </span>
              <span
                v-if="shouldShowResourceType(r.type)"
                class="resource-picker__type"
              >{{ resourceTypeLabel(r.type) }}</span>
            </span>
          </div>
          <p
            v-else
            class="resource-picker__notice"
            :style="{ '--depth': depth }"
          >
            {{ t('datasource.confluence.cloudFolderLimitation') }}
          </p>
          </template>
          </DynamicScrollerItem>
          </template>
        </DynamicScroller>
        <template v-if="form.type === 'confluence'">
          <p v-if="spacePageError" class="resource-picker__error" role="alert">{{ spacePageError }}</p>
          <div class="resource-picker__pagination">
            <span>{{ t('datasource.picker.loaded', { count: spaceRootIds.size }) }}</span>
            <t-button v-if="spaceNextCursor" variant="outline" :loading="loadingSpacePage" @click="loadSpacePage(true)">{{ t('datasource.picker.loadMore') }}</t-button>
            <t-button v-else-if="spacePageError" variant="outline" :loading="loadingSpacePage" @click="loadSpacePage()">{{ t('datasource.retryLoadResources') }}</t-button>
            <t-loading v-else-if="loadingSpacePage" size="small" />
          </div>
        </template>
      </div>
      <div v-else class="ds-resource-empty">
        <t-icon name="info-circle" size="32px" style="color: var(--td-warning-color); margin-bottom: 8px;" />
        <p class="ds-empty-title">{{ t('datasource.noResources') }}</p>
        <p class="ds-empty-desc">{{ t(`datasource.noResourcesDesc_${form.type}`, t('datasource.noResourcesDesc')) }}</p>
        <div class="ds-guide-steps">
          <div class="ds-guide-step">
            <span class="ds-guide-num">1</span>
            <span>{{ t(`datasource.guideStep1_${form.type}`, t('datasource.guideStep1')) }}</span>
          </div>
          <div class="ds-guide-step">
            <span class="ds-guide-num">2</span>
            <span>{{ t(`datasource.guideStep2_${form.type}`, t('datasource.guideStep2')) }}</span>
          </div>
          <div class="ds-guide-step">
            <span class="ds-guide-num">3</span>
            <span>{{ t(`datasource.guideStep3_${form.type}`, t('datasource.guideStep3')) }}</span>
          </div>
        </div>
        <div class="ds-empty-actions">
          <button type="button" class="ds-empty-retry" @click="loadResources">
            {{ t('datasource.retryLoadResources') }}
          </button>
          <a
            v-if="currentDef?.permissionDocUrl"
            :href="currentDef.permissionDocUrl"
            target="_blank"
            rel="noopener"
            class="doc-link"
          >
            {{ t('datasource.permissionDocLink') }}
            <t-icon name="link" class="link-icon" />
          </a>
        </div>
      </div>
      </template>
      </template>
    </section>

    <!-- Step 3: Sync strategy -->
    <template v-if="step === 3">
      <section class="setting-drawer__section">
        <h4 class="setting-drawer__section-title">{{ t('datasource.syncScheduleLabel') }}</h4>
        <t-select v-model="form.sync_schedule">
          <t-option v-for="p in schedulePresets" :key="p.value" :value="p.value" :label="p.label" />
        </t-select>
      </section>

      <section class="setting-drawer__section">
        <h4 class="setting-drawer__section-title">{{ t('datasource.syncModeLabel') }}</h4>
        <div class="form-item form-item--flat">
          <div class="option-group" role="radiogroup" :aria-label="t('datasource.syncModeLabel')">
            <button
              type="button"
              class="option-pill"
              :class="{ 'is-active': form.sync_mode === 'incremental' }"
              role="radio"
              :aria-checked="form.sync_mode === 'incremental'"
              @click="form.sync_mode = 'incremental'"
            >
              {{ t('datasource.syncMode.incremental') }}
            </button>
            <button
              type="button"
              class="option-pill"
              :class="{ 'is-active': form.sync_mode === 'full' }"
              role="radio"
              :aria-checked="form.sync_mode === 'full'"
              @click="form.sync_mode = 'full'"
            >
              {{ t('datasource.syncMode.full') }}
            </button>
          </div>
        </div>

        <div class="form-item form-item--flat">
          <label class="form-label">{{ t('datasource.conflictLabel') }}</label>
          <div class="option-group" role="radiogroup" :aria-label="t('datasource.conflictLabel')">
            <button
              type="button"
              class="option-pill"
              :class="{ 'is-active': form.conflict_strategy === 'overwrite' }"
              role="radio"
              :aria-checked="form.conflict_strategy === 'overwrite'"
              @click="form.conflict_strategy = 'overwrite'"
            >
              {{ t('datasource.conflict.overwrite') }}
            </button>
            <button
              type="button"
              class="option-pill"
              :class="{ 'is-active': form.conflict_strategy === 'skip' }"
              role="radio"
              :aria-checked="form.conflict_strategy === 'skip'"
              @click="form.conflict_strategy = 'skip'"
            >
              {{ t('datasource.conflict.skip') }}
            </button>
          </div>
        </div>

        <div class="form-item form-item--flat">
          <t-checkbox v-model="form.sync_deletions">{{ t('datasource.syncDeletions') }}</t-checkbox>
        </div>
      </section>

      <!-- Yuque only: how synced documents are laid out, and what may be admitted. -->
      <section v-if="form.type === 'yuque'" class="setting-drawer__section">
        <h4 class="setting-drawer__section-title">{{ t('datasource.yuqueFolderModeLabel') }}</h4>
        <div class="form-item form-item--flat">
          <div
            class="option-group"
            role="radiogroup"
            :aria-label="t('datasource.yuqueFolderModeLabel')"
          >
            <button
              type="button"
              class="option-pill"
              :class="{ 'is-active': yuqueFolderMode === 'toc' }"
              role="radio"
              :aria-checked="yuqueFolderMode === 'toc'"
              @click="yuqueFolderMode = 'toc'"
            >
              {{ t('datasource.yuqueFolderModeToc') }}
            </button>
            <button
              type="button"
              class="option-pill"
              :class="{ 'is-active': yuqueFolderMode === 'none' }"
              role="radio"
              :aria-checked="yuqueFolderMode === 'none'"
              @click="yuqueFolderMode = 'none'"
            >
              {{ t('datasource.yuqueFolderModeNone') }}
            </button>
          </div>
        </div>
        <p class="form-desc">{{ t('datasource.yuqueFolderModeHint') }}</p>

        <div class="form-item form-item--flat">
          <t-checkbox v-model="yuqueTOCOnly" :disabled="yuqueFolderMode !== 'toc'">
            {{ t('datasource.yuqueTOCOnly') }}
          </t-checkbox>
        </div>
        <p class="form-desc">{{ t('datasource.yuqueTOCOnlyHint') }}</p>
      </section>
    </template>
  </SettingDrawer>
</template>

<style scoped lang="less">
@import './datasource-surface.less';
.ds-steps {
  display: flex;
  gap: 8px;
  margin-bottom: 20px;
  border-bottom: 1px solid var(--td-component-stroke);
  padding-bottom: 14px;
}

.ds-step {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1;
  min-width: 0;
  font-size: var(--app-text-md);
  color: var(--td-text-color-placeholder);
}

.ds-step-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ds-step.active {
  color: var(--td-brand-color);
  font-weight: 500;
}

.ds-step.done {
  color: var(--td-text-color-secondary);
  font-weight: 500;
}

.ds-step-num {
  flex-shrink: 0;
  width: 22px;
  height: 22px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: var(--app-text-sm);
  font-weight: 600;
  border: 1px solid var(--td-component-stroke);
  color: var(--td-text-color-placeholder);
  background: transparent;
}

.ds-step.active .ds-step-num {
  background: var(--td-brand-color);
  color: #fff;
  border-color: var(--td-brand-color);
}

.ds-step.done .ds-step-num {
  background: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
  color: var(--td-brand-color);
  border-color: transparent;
}

.ds-step-check {
  font-size: var(--app-text-base);
}

.ds-loading-center {
  text-align: center;
  padding: 24px;
}

/* --- Step 0: type cards --- */
.ds-type-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
  gap: 10px;
}

.ds-type-card {
  .ds-surface-card--interactive();
  padding: 14px;
  cursor: pointer;
  text-align: left;
  font: inherit;
  color: inherit;
}

.ds-type-card.disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.ds-type-header {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}

.ds-type-name {
  font-size: var(--app-text-md);
  font-weight: 600;
}

.ds-type-soon {
  font-size: var(--app-text-2xs);
  color: var(--td-text-color-placeholder);
  background: var(--td-bg-color-component);
  padding: 1px 6px;
  border-radius: 3px;
}

.ds-type-desc {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

/* --- Step 1: setup guide + credentials (align with ModelEditor / CredentialResource) --- */
.inline-alert {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--app-text-md);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
  flex-wrap: wrap;
}

.inline-alert__icon {
  font-size: var(--app-text-lg);
  flex-shrink: 0;
  color: var(--td-text-color-placeholder);
}

.inline-alert__text {
  flex: 1 1 auto;
  min-width: 0;
}

.inline-alert__action {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  font-size: var(--app-text-md);
  font-weight: 500;
  color: var(--td-brand-color);
  white-space: nowrap;
  transition: color var(--app-motion-fast) ease;
}

.inline-alert__action:hover {
  color: var(--td-brand-color-active);
}

.ds-setup-guide {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.ds-setup-guide--standalone {
  margin-bottom: 4px;
}

.ds-setup-guide__toggle {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 0;
  border: none;
  background: transparent;
  font: inherit;
  font-size: var(--app-text-md);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
  text-align: left;
  cursor: pointer;
  transition: color var(--app-motion-instant) ease;
}

.ds-setup-guide__toggle:hover,
.ds-setup-guide__toggle:focus-visible {
  color: var(--td-text-color-primary);
  outline: none;
}

.ds-setup-guide__icon {
  flex-shrink: 0;
  color: var(--td-text-color-placeholder);
}

.ds-setup-guide__summary {
  flex: 1;
  min-width: 0;
}

.ds-setup-guide__chevron {
  flex-shrink: 0;
  color: var(--td-text-color-placeholder);
}

.ds-setup-guide__body {
  padding: 0 0 0 23px;
}

.ds-setup-steps {
  margin: 10px 0 0;
  padding: 0 0 0 18px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.ds-setup-step {
  font-size: var(--app-text-md);
  line-height: 1.5;
  color: var(--td-text-color-primary);
}

.ds-setup-step__title {
  display: block;
  font-weight: 500;
  margin-bottom: 2px;
}

.ds-setup-step__desc {
  display: block;
  color: var(--td-text-color-secondary);
}

.ds-perm-tag {
  display: inline-block;
  font-size: var(--app-text-xs);
  padding: 1px 5px;
  margin: 2px 4px 2px 0;
  border-radius: 3px;
  background: var(--td-bg-color-container);
  color: var(--td-text-color-secondary);
  font-family: var(--app-font-family-mono, ui-monospace, monospace);
}

.ds-setup-guide__link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-top: 10px;
  font-size: var(--app-text-md);
}

.credential-faux-input {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 32px;
  padding: 0 4px 0 12px;
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-md);
  transition: border-color var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease;
}

.credential-faux-input:hover {
  border-color: var(--td-brand-color-hover);
}

.credential-faux-input.is-empty {
  cursor: pointer;
}

.credential-faux-input.is-empty:hover {
  background: var(--td-bg-color-container-hover);
}

.credential-faux-input.is-confirm-remove {
  background: var(--td-error-color-light);
  border-color: var(--td-error-color-focus);
}

.credential-faux-text {
  flex: 1;
  min-width: 0;
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.credential-faux-text.muted {
  color: var(--td-text-color-placeholder);
}

.credential-faux-text.danger {
  color: var(--td-error-color);
  font-weight: 500;
}

.credential-status-icon {
  flex-shrink: 0;
  font-size: var(--app-text-xl);
}

.credential-status-icon.success {
  color: var(--td-success-color);
}

.credential-status-icon.muted {
  color: var(--td-text-color-placeholder);
}

.credential-status-icon.warn {
  color: var(--td-error-color);
}

.credential-actions {
  display: flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
}

.credential-actions :deep(.t-button--variant-text) {
  height: 24px;
  padding: 0 8px;
  font-size: var(--app-text-sm);
  border-radius: var(--app-radius-xs);
}

.action-divider {
  width: 1px;
  height: 14px;
  background: var(--td-component-stroke);
  margin: 0 2px;
}

.credential-edit-actions {
  display: flex;
  justify-content: flex-end;
}

.credential-edit-actions :deep(.t-button) {
  height: 28px;
  padding: 0 12px;
  font-size: var(--app-text-sm);
}

.form-item {
  margin-bottom: 0;
}

.form-item--flat {
  margin-bottom: 0;
}

.form-item--flat :deep(.t-checkbox__label) {
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
}

.form-label {
  display: block;
  font-size: var(--app-text-md);
  font-weight: 500;
  margin-bottom: 6px;
  color: var(--td-text-color-primary);
  line-height: 1.4;

  &.required::before {
    content: '*';
    color: var(--td-error-color);
    margin-right: 4px;
    font-weight: 500;
    line-height: 1;
  }
}

.form-desc {
  margin: 4px 0 0;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-placeholder);
}

.status-icon {
  font-size: var(--app-text-xl);
  flex-shrink: 0;
}

.status-icon.available {
  color: var(--td-brand-color);
}

.status-icon.unavailable {
  color: var(--td-error-color);
}

.footer-test-message {
  font-size: var(--app-text-sm);
  line-height: 1.4;
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.footer-test-message.success {
  color: var(--td-brand-color-active);
}

.footer-test-message.error {
  color: var(--td-error-color);
}

/* --- Step 2: resource picker (compact flat tree, matches KB selector) --- */
.ds-resource-section {
  gap: 10px !important;
}

.ds-resource-hint {
  margin: -8px 0 0;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-placeholder);
}

/* Drive (云盘) root folder_token input - shown before the lazy-load tree. */
.drive-folder-input {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--td-border-level-1-color);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.drive-folder-input__label {
  display: flex;
  align-items: center;
  gap: 4px;
  font-size: var(--app-text-md);
  font-weight: 500;
  color: var(--td-text-color-primary);

  /* 与 .form-label.required 一致的红星必填标记 */
  &.required::before {
    content: '*';
    color: var(--td-error-color);
    font-weight: 500;
    line-height: 1;
  }
}

.drive-folder-input__help {
  font-size: var(--app-text-lg);
  color: var(--td-text-color-placeholder);
  cursor: help;

  &:hover {
    color: var(--td-text-color-secondary);
  }
}

.drive-folder-input__row {
  display: flex;
  gap: 8px;
  align-items: center;
  padding-bottom: 20px
}

/* Drive tree placeholder: shown before the first successful load. */
.ds-drive-placeholder {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-height: 120px;
  padding: 24px 12px;
  border: 1px dashed var(--td-border-level-2-color);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-page);
  text-align: center;
}

.ds-drive-placeholder .ds-empty-title {
  margin: 0;
  font-size: var(--app-text-md);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.ds-drive-placeholder .ds-empty-desc {
  margin: 0;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-placeholder);
}

/* Explicit wiki targets: the platform-app picker never lists spaces, so the
   resolved targets are shown as a removable list instead of a tree. */
.feishu-target-picker {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--td-border-level-1-color);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.feishu-target-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.feishu-target-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-page);
  font-size: var(--app-text-sm);

  &.is-unavailable {
    opacity: 0.85;
    border: 1px dashed var(--td-warning-color);
  }
}

.feishu-target-item__name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--td-text-color-primary);
}

.feishu-target-item__id {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 180px;
}

.feishu-target-item__link,
.feishu-target-item__remove {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 2px;
  border: 0;
  background: none;
  color: var(--td-text-color-placeholder);
  cursor: pointer;

  &:hover {
    color: var(--td-text-color-primary);
  }
}

.feishu-target-item__remove:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.resource-picker {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.resource-picker__search, .resource-picker__pagination {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}
.resource-picker__search :deep(.t-input__wrap) { flex: 1; min-width: 0; }
.resource-picker__pagination { justify-content: space-between; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
.resource-picker__selected { display: flex; flex-wrap: wrap; gap: 4px; max-height: 80px; overflow-y: auto; flex-shrink: 0; }
.resource-picker__locate { background: none; border: 0; color: inherit; font: inherit; cursor: pointer; display: inline-flex; align-items: center; gap: 4px; }
.resource-picker__more { padding-left: calc(8px + var(--depth) * 14px); }
.resource-picker__error { color: var(--td-error-color); margin: 0; font-size: var(--app-text-sm); }

.resource-picker__toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 0;
  background: transparent;
}

.resource-picker__count {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.resource-picker__actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.resource-picker__action {
  padding: 0;
  border: none;
  background: transparent;
  font: inherit;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
  cursor: pointer;
  transition: color var(--app-motion-instant) ease;
}

.resource-picker__action:hover,
.resource-picker__action:focus-visible {
  color: var(--td-text-color-secondary);
  outline: none;
}

.resource-picker__action-sep {
  color: var(--td-text-color-disabled);
  font-size: var(--app-text-sm);
  user-select: none;
}

.resource-picker__list {
  .ds-inset-panel();
  min-height: 360px;
  max-height: min(calc(100vh - 260px), 600px);
  overflow-y: auto;
  padding: 4px 6px;
  overscroll-behavior: contain;
}

.resource-picker__row {
  --depth: 0;
  position: relative;
  display: grid;
  grid-template-columns: 16px 16px 16px 1fr;
  align-items: center;
  column-gap: 8px;
  min-height: 34px;
  margin-bottom: 2px;
  padding: 5px 8px 5px calc(8px + var(--depth) * 14px);
  border-radius: var(--app-radius-sm);
  cursor: pointer;
  transition: background var(--app-motion-instant) ease;
}

.resource-picker__row:last-child {
  margin-bottom: 0;
}

.resource-picker__row:hover,
.resource-picker__row.is-checked,
.resource-picker__row.is-indeterminate {
  background: var(--td-bg-color-secondarycontainer);
}

.resource-picker__expand,
.resource-picker__expand-spacer {
  width: 16px;
  height: 16px;
  flex-shrink: 0;
}

.resource-picker__expand {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  border: none;
  border-radius: var(--app-radius-xs);
  background: transparent;
  color: var(--td-text-color-placeholder);
  cursor: pointer;
  transition: background var(--app-motion-instant) ease, color var(--app-motion-instant) ease;
}

.resource-picker__expand:hover,
.resource-picker__expand:focus-visible {
  background: color-mix(in srgb, var(--td-text-color-placeholder) 12%, transparent);
  color: var(--td-text-color-secondary);
  outline: none;
}

.resource-picker__check {
  width: 16px;
  height: 16px;
  border-radius: 3px;
  border: 1.5px solid var(--td-component-border);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  box-sizing: border-box;
  transition: background var(--app-motion-instant) ease, border-color var(--app-motion-instant) ease;
}

.resource-picker__check.is-checked,
.resource-picker__check.is-indeterminate {
  background: var(--td-brand-color);
  border-color: var(--td-brand-color);
}

.resource-picker__check.is-indeterminate::after {
  content: '';
  width: 8px;
  height: 2px;
  border-radius: 1px;
  background: #fff;
}

.resource-picker__icon {
  width: 16px;
  height: 16px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--td-text-color-secondary);
  flex-shrink: 0;
}

.resource-picker__label {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.resource-picker__name {
  min-width: 0;
  font-size: var(--app-text-md);
  line-height: 1.4;
  color: var(--td-text-color-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.resource-picker__type {
  flex-shrink: 0;
  font-size: var(--app-text-2xs);
  line-height: 1;
  padding: 2px 5px;
  border-radius: var(--app-radius-xs);
  color: var(--td-text-color-placeholder);
  background: color-mix(in srgb, var(--td-text-color-placeholder) 8%, transparent);
}

.resource-picker__notice {
  --depth: 0;
  margin: 0 0 2px;
  padding: 4px 8px 4px calc(8px + var(--depth) * 14px);
  font-size: var(--app-text-xs);
  line-height: 1.5;
  color: var(--td-text-color-placeholder);
}

.resource-picker__notice:last-child {
  margin-bottom: 0;
}

/* --- Step 2: empty state --- */
.ds-resource-empty {
  text-align: center;
  padding: 24px 0;
}

.ds-empty-title {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
  margin: 0 0 4px;
}

.ds-empty-desc {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  margin: 0 0 16px;
}

.ds-guide-steps {
  display: flex;
  flex-direction: column;
  gap: 8px;
  text-align: left;
  max-width: 440px;
  margin: 0 auto 16px;
}

.ds-guide-step {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  line-height: 1.5;
}

.ds-guide-num {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  font-weight: 600;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  margin-top: 1px;
}

.ds-empty-actions {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 16px;
}

.custom-headers-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 6px;
}

.custom-headers-desc {
  margin: 0 0 10px 0;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-placeholder);
}

.custom-headers-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.custom-header-row {
  display: flex;
  align-items: center;
  gap: 8px;

  .custom-header-key {
    flex: 0 0 38%;
  }

  .custom-header-value {
    flex: 1;
  }

  .custom-header-remove {
    flex-shrink: 0;
    width: 32px;
    height: 32px;
    padding: 0;
    color: var(--td-text-color-placeholder);
    border-radius: var(--app-radius-sm);
    transition: all 0.18s ease;

    &:hover {
      background: var(--td-error-color-light);
      color: var(--td-error-color);
    }
  }
}

.ds-empty-retry {
  padding: 0;
  border: none;
  background: transparent;
  font: inherit;
  font-size: var(--app-text-md);
  font-weight: 500;
  color: var(--td-brand-color);
  cursor: pointer;
  transition: color var(--app-motion-instant) ease;
}

.ds-empty-retry:hover,
.ds-empty-retry:focus-visible {
  color: var(--td-brand-color-active);
  outline: none;
}

/* --- Step 3: sync strategy option pills --- */
.option-group {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px;
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  width: fit-content;
  max-width: 100%;
}

.option-pill {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 4px 10px;
  min-height: 28px;
  border: 1px solid transparent;
  border-radius: var(--app-radius-sm);
  background: transparent;
  font: inherit;
  font-size: var(--app-text-sm);
  line-height: 1.3;
  color: var(--td-text-color-secondary);
  cursor: pointer;
  white-space: nowrap;
  transition: background var(--app-motion-fast) ease, color var(--app-motion-fast) ease, border-color var(--app-motion-fast) ease;
}

.option-pill:hover {
  color: var(--td-text-color-primary);
}

.option-pill:focus-visible {
  outline: 2px solid var(--td-brand-color);
  outline-offset: 1px;
}

.option-pill.is-active {
  background: var(--td-bg-color-container);
  border-color: var(--td-component-stroke);
  color: var(--td-text-color-primary);
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.05);
}

.gitlab-project-list {
  display: grid;
  gap: 12px;
  margin-bottom: 20px;
}

.gitlab-project-row {
  display: grid;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.gitlab-project-row__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.feishu-system-card {
  padding: 12px 14px;
  border-radius: var(--app-radius-md);
  border: 1px solid var(--td-component-border);
  background: color-mix(in srgb, var(--td-brand-color) 4%, var(--td-bg-color-container));
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.feishu-system-card.is-unavailable {
  border-color: var(--td-warning-color);
  background: color-mix(in srgb, var(--td-warning-color) 6%, var(--td-bg-color-container));
}

.feishu-system-card__header {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.feishu-system-card__badge {
  font-size: var(--app-text-2xs);
  padding: 2px 6px;
  border-radius: var(--app-radius-xs);
  background: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
  color: var(--td-brand-color);
  font-weight: 500;
}

.feishu-system-card__name {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
}

.feishu-system-card__status {
  margin-left: auto;
  font-size: var(--app-text-xs);
  font-weight: 500;
}

.feishu-system-card__status.is-ready {
  color: var(--td-success-color);
}

.feishu-system-card__status.is-disabled {
  color: var(--td-warning-color);
}

.feishu-system-card__desc {
  margin: 0;
}

.feishu-system-card__auth {
  padding: 8px 10px;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.feishu-system-card__auth-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.feishu-system-card__auth-text {
  margin: 0;
}

.feishu-system-card__notice {
  margin: 0;
  color: var(--td-warning-color);
}

.feishu-system-card__actions {
  display: flex;
  justify-content: flex-end;
}

.feishu-custom-banner__box {
  padding: 10px 12px;
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-component-border);
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 6px;
}

.feishu-custom-banner__box.is-warning {
  border-color: var(--td-warning-color);
  background: color-mix(in srgb, var(--td-warning-color) 8%, var(--td-bg-color-container));
}
</style>

<!--
  Drawer header logo — same white badge as the data-source list cards.
-->
<style lang="less">
.datasource-editor-drawer .setting-drawer__header-icon:has(.datasource-header-icon__img) {
  background: var(--td-bg-color-container);
  box-shadow: inset 0 0 0 1px var(--td-component-stroke);
}

.datasource-header-icon__img {
  display: block;
  width: 24px;
  height: 24px;
  object-fit: contain;
}

/* Step 2「选择范围」:整步不滚动 —— token 输入区固定,下方资源区域
   (占位 / 加载 / 空态 / 目录树)撑满抽屉剩余高度,树列表内部滚动。 */
.ds-fixed-step {
  .t-drawer__body {
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .setting-drawer__body {
    flex: 1;
    min-height: 0;
  }

  .ds-resource-section {
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }

  .resource-picker,
  .ds-drive-placeholder,
  .ds-loading-center,
  .ds-resource-empty {
    flex: 1;
    min-height: 0;
  }

  .ds-loading-center {
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .resource-picker__list {
    flex: 1;
    min-height: 0;
    max-height: none;
  }
}
</style>
