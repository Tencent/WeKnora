<script setup lang="ts">
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import {
  createDataSource,
  getDataSource,
  updateDataSource,
  triggerSync,
  validateConnection,
  validateCredentials,
  listResources,
  listResourcePage,
  resolveResourceAncestors,
  resolveDataSourceResources,
  listReusableCredentialSources,
  type ResolvedResourceItem,
  type ReusableCredentialSource,
  deleteDataSource,
  putDataSourceCredentials,
  deleteDataSourceCredentials,
  type DataSource,
  type Resource,
} from '@/api/datasource'
import SettingDrawer from '@/components/settings/SettingDrawer.vue'
import DataSourceTypeIcon from './DataSourceTypeIcon.vue'
import { getDatasourceIconUrl } from './datasourceIcons'

const props = defineProps<{
  kbId: string
  dataSource: DataSource | null
  existingDataSources?: DataSource[]
}>()

const visible = defineModel<boolean>('visible', { default: false })
const emit = defineEmits<{ saved: []; refresh: [] }>()
const { t } = useI18n()

const isEdit = computed(() => !!props.dataSource)
const step = ref(0)
const submitting = ref(false)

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

// Whether the credential input section is interactive right now. In create
// mode it's always shown; in edit mode only when the user opted in to
// Replace, OR when nothing is configured yet (degenerate case where the
// data source row exists with no credentials stored).
const credentialsInputVisible = computed(() => {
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
    if (form.value.type === 'wecom_drive') emit('refresh')
    MessagePlugin.success(t('credential.removedToast'))
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('credential.removeFailed'))
  } finally {
    removingCredentials.value = false
  }
}

function cancelReplaceCredentials() {
  if (form.value.type === 'wecom_drive') {
    resetWecomPicker(wecomBeforeReplace)
  }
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
  if (form.value.type === 'wecom_drive') {
    // Props can still describe the previous bot after a successful credential
    // replacement followed by a failed scope PUT. Restore only this bot's picks.
    wecomBeforeReplace = { ids: selectedResourceIds.value, names: wecomNames.value }
    resetWecomPicker()
  }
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
  sync_schedule: '0 0 */6 * * *',
  sync_mode: 'incremental' as 'incremental' | 'full',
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

// DingTalk ingestion of uploaded Office/PDF files. Like the Yuque switches the
// key lives in the raw settings bag, and a data source created before this
// control existed carries no key at all — the getter therefore reports the
// connector default (off) instead of rendering the checkbox blank, and nothing
// is written back until the user toggles it, so merely opening an existing
// source never changes what it syncs.
const dingtalkIncludeUploadedFiles = computed({
  get: () => form.value.config.settings?.include_uploaded_files === true,
  set: (on: boolean) => {
    form.value.config.settings = { ...form.value.config.settings, include_uploaded_files: on }
  },
})

// Step 2: Resources
const resources = ref<Resource[]>([])
const loadingResources = ref(false)
const selectedResourceIds = ref<string[]>([])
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
// Saved resource_ids absent from the source tree once initial load + ancestor
// reveal settles without error; kept for the drawer session so users can see
// deleted selections and uncheck them before saving.
const unavailableResourceIds = ref<string[]>([])
const refreshedSyncDeletedItems = ref<any[]>([])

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
// Feishu/Lark wiki connectors accept document links: any node authorised to
// the app directly (as a document collaborator) can be synced without adding
// the app to the node's wiki space. See 节点授权接入设计.
const isWikiConnector = (type: string) => type === 'feishu' || type === 'lark'
const MAX_RESOLVE_REFS_PER_REQUEST = 20
// Feishu/Lark wiki sources can be reached in two ways:
//   - link:  paste a wiki node link after granting the app access to that
//            document as a collaborator (no wiki space membership required)
//   - space: browse the wiki spaces the app has joined and pick nodes
// The user picks one first so the picker never opens by listing spaces (which
// would immediately show a "no wiki space" warning for link-only setups).
type WikiAccessMode = 'link' | 'space'
const wikiAccessMode = ref<WikiAccessMode | ''>('')
// Whether the initial space listing has run in this drawer session. Link-mode
// never triggers it on its own; space-mode does once.
const resourcesLoadedOnce = ref(false)
const resolveLinkInput = ref('')
const resolvingLinks = ref(false)
const linkResolveErrors = ref<{ ref: string; message: string }[]>([])

function setWikiAccessMode(mode: WikiAccessMode) {
  if (wikiAccessMode.value === mode) return
  wikiAccessMode.value = mode
  if (mode === 'space' && !resourcesLoadedOnce.value && !loadingResources.value) {
    void loadResources()
  }
}
const isGitLabConnector = (type: string) => type === 'gitlab'
// Feishu/Lark wiki + Drive connectors share the docx parse-mode setting.
const isFeishuFamilyConnector = (type: string) =>
  type === 'feishu' || type === 'lark' || type === 'feishu_drive' || type === 'lark_drive'
// An unset legacy setting can inherit export from the server. Display that
// state without materializing a client-side default on unrelated edits.
const feishuParseMode = computed({
  get: () => form.value.config.settings.parse_mode || '',
  set: (mode: string) => {
    const settings = { ...form.value.config.settings }
    if (mode) settings.parse_mode = mode
    else delete settings.parse_mode
    form.value.config.settings = settings
  },
})
// Seafile resource IDs are "<repo_id>:<path>"; one data source syncs one
// library, so the picker refuses a selection that spans two libraries.
const isSeafileConnector = (type: string) => type === 'seafile'
const seafileLibraryOf = (id: string) => id.split(':')[0]
// Seafile IDs encode the hierarchy, so a saved selection whose node has
// vanished from the tree can still be recognised as living under `parent`.
function seafileWithin(id: string, parent: string): boolean {
  const [repo, path] = [seafileLibraryOf(id), id.slice(id.indexOf(':') + 1)]
  const parentPath = parent.slice(parent.indexOf(':') + 1)
  return repo === seafileLibraryOf(parent) &&
    (parentPath === '/' || path === parentPath || path.startsWith(parentPath + '/'))
}

function dingtalkWithin(sel: string, ancestorId: string): boolean {
  if (!sel.startsWith('dingtalk:v1?')) return false
  try {
    const selParams = new URL('https://weknora.local/?' + sel.slice('dingtalk:v1?'.length)).searchParams
    const selWs = selParams.get('workspace')
    if (!selWs) return false
    if (!ancestorId.startsWith('dingtalk:v1?')) return selWs === ancestorId
    const ancParams = new URL('https://weknora.local/?' + ancestorId.slice('dingtalk:v1?'.length)).searchParams
    const ancNode = ancParams.get('node')
    return selWs === ancParams.get('workspace') && !!ancNode && selParams.getAll('ancestor').includes(ancNode)
  } catch {
    return false
  }
}

function isSelectionWithin(type: string, sel: string, ancestorId: string): boolean {
  if (isSeafileConnector(type)) return seafileWithin(sel, ancestorId)
  if (type === 'nextcloud') return ancestorId === '/' || sel === ancestorId || sel.startsWith(ancestorId + '/')
  if (isFeishuFamilyConnector(type)) return !ancestorId.includes(':') && sel.startsWith(`${ancestorId}:`)
  if (type === 'confluence') return !ancestorId.includes(':') && sel.startsWith(`page:${ancestorId}:`)
  if (type === 'dingtalk') return dingtalkWithin(sel, ancestorId)
  return false
}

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
  if (selectedResourceIds.value.some(id => id.split(':')[0] !== token)) {
    selectedResourceIds.value = selectedResourceIds.value.filter(id => id.split(':')[0] === token)
  }
  const savedRids = props.dataSource?.config?.resource_ids || []
  const savedRoot = savedRids.length > 0 ? String(savedRids[0] || '').split(':')[0] : ''
  const rootUnchangedInEdit = isEdit.value && savedRoot === token
  if (!rootUnchangedInEdit) {
    form.value.config.resource_ids =
      selectedResourceIds.value.length > 0 ? [...selectedResourceIds.value] : [token]
  }
  driveRootLoaded.value = false
  loadingResources.value = true
  try {
    // The Drive root lists through the very same single draft as the generic
    // picker, obtained through the same guard: an answer without an id is a
    // reported failure instead of a listing against an empty id, and two quick
    // Enter presses share one create instead of leaving a second paused row
    // behind. Drive only flushes in edit mode when the user changed folder_token
    // (otherwise the saved row already carries the root prefix and opening
    // Step 2 + cancelling must not clobber saved sub-resource selections).
    const dsId = await ensureTempDataSource(!rootUnchangedInEdit)
    if (!dsId) return

    const res = await listResources(dsId)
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
      unavailableResourceIds.value = []
      // In edit mode, reveal pre-existing selections that live below the
      // (not-yet-expanded) tree so they are visible and checked - mirrors
      // loadResources' behavior for non-Drive connectors.
      if (isEdit.value) {
        if (!treeFullyLoaded.value) {
          const loaded = new Set(resources.value.map(r => r.external_id))
          const hidden = selectedResourceIds.value.filter(id => !loaded.has(id))
          if (hidden.length > 0) void revealExistingSelections(hidden)
          else await syncUnavailableSelections()
        } else {
          await syncUnavailableSelections()
        }
      }
    }
  } catch (e: any) {
    MessagePlugin.error(classifyDriveLoadError(e))
  } finally {
    // A skipped load returns from the try block, so the spinner is cleared here
    // rather than after the block.
    loadingResources.value = false
  }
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

// resolveDocumentLinks parses pasted Feishu/Lark document links (or tokens)
// into selectable root resources and selects them. This is how a node
// authorised to the app directly (as a document collaborator) is reached
// without the app being a member of its wiki space. Refs are sent in chunks of
// at most 20 because get_node is paced on the shared Feishu request budget.
async function resolveDocumentLinks() {
  const refs = resolveLinkInput.value.split(/\s+/).map(s => s.trim()).filter(Boolean)
  if (refs.length === 0 || resolvingLinks.value) return
  const dsId = await ensureTempDataSource()
  if (!dsId) return
  resolvingLinks.value = true
  const errors: { ref: string; message: string }[] = []
  try {
    for (let i = 0; i < refs.length; i += MAX_RESOLVE_REFS_PER_REQUEST) {
      const chunk = refs.slice(i, i + MAX_RESOLVE_REFS_PER_REQUEST)
      const res: any = await resolveDataSourceResources(dsId, chunk)
      const items: ResolvedResourceItem[] = res?.items || res?.data?.items || []
      for (const item of items) {
        if (item?.resource) {
          const r = item.resource
          if (!resources.value.some(x => x.external_id === r.external_id)) {
            resources.value = [...resources.value, r]
          }
          const cover = new Set(selectedResourceIds.value)
          checkResource(r.external_id, cover)
          selectedResourceIds.value = [...cover]
        } else if (item?.error) {
          errors.push({ ref: item.ref || '', message: localizeResolveError(item.error) })
        }
      }
    }
    if (errors.length === 0) resolveLinkInput.value = ''
  } catch (e: any) {
    MessagePlugin.error(e?.message || e?.error || t('datasource.resolveLinks.failed'))
  } finally {
    resolvingLinks.value = false
    linkResolveErrors.value = errors
  }
}

function localizeResolveError(err: { code?: string; message?: string }): string {
  const fallback = err?.message || t('datasource.resolveLinks.err_feishu_resolve_failed')
  return err?.code ? t(`datasource.resolveLinks.err_${err.code}`, fallback) : fallback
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

  // Single post-order walk: a node is `checked` if itself or any ancestor is
  // in the cover set; otherwise `indeterminate` if any descendant is checked;
  // otherwise `unchecked`. Returns whether the subtree contains a checked node.
  function walk(node: Resource, ancestorChecked: boolean): boolean {
    const selfChecked = ancestorChecked || cover.has(node.external_id)
    let descendantChecked = false
    for (const c of childrenMap.value.get(node.external_id) || []) {
      if (walk(c, selfChecked)) descendantChecked = true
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
async function ensureChildrenLoaded(id: string): Promise<boolean> {
  if (!tempDsId.value) return false
  if (loadedChildrenIds.value.has(id)) return true
  if (loadingChildrenIds.value.has(id)) return false
  if (treeFullyLoaded.value) {
    loadedChildrenIds.value = new Set(loadedChildrenIds.value).add(id)
    return true
  }

  loadingChildrenIds.value = new Set(loadingChildrenIds.value).add(id)
  try {
    const res = await listResources(tempDsId.value, id)
    const children: Resource[] = res?.data || res || []
    if (children.length > 0) {
      const existing = new Set(resources.value.map(r => r.external_id))
      const merged = resources.value.slice()
      for (const c of children) {
        if (!existing.has(c.external_id)) merged.push(c)
      }
      resources.value = merged
    } else {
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
    MessagePlugin.error(e?.message || e?.error || t('datasource.resourceLoadFailed'))
    // Collapse again so the user can retry the expand.
    const next = new Set(expandedResourceIds.value)
    next.delete(id)
    expandedResourceIds.value = next
    return false
  } finally {
    const s = new Set(loadingChildrenIds.value)
    s.delete(id)
    loadingChildrenIds.value = s
  }
}

const visibleTree = computed(() => {
  const roots = resources.value.filter(r => !r.parent_id)
  const result: { resource: Resource; depth: number; noticeAfter?: boolean }[] = []
  function walk(items: Resource[], depth: number) {
    for (const r of items) {
      result.push({ resource: r, depth })
      if (r.has_children && expandedResourceIds.value.has(r.external_id)) {
        walk(childrenMap.value.get(r.external_id) || [], depth + 1)
      }
      // Keep this visible after an empty root listing is recognized as a leaf.
      if (
        r.metadata?.hierarchy_limitation === 'cloud_top_level_containers' &&
        (expandedResourceIds.value.has(r.external_id) ||
          (!r.has_children && loadedChildrenIds.value.has(r.external_id)))
      ) {
        result.push({ resource: r, depth: depth + 1, noticeAfter: true })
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

// A replacement must be searchable before save without changing the live bot.
// Keep its paused preview separate from the ID used for the final update.
const wecomPreviewId = ref('')
const wecomKeyword = ref('')
const wecomRoot = ref('spaces')
const wecomFolders = ref<Resource[]>([])
const wecomLoadError = ref('')
const wecomNextCursor = ref<string>()
const wecomListedIds = new Set<string>()
let wecomRequest: AbortController | undefined
const wecomNames = ref<Record<string, { name: string; path?: string }>>({})
let wecomBeforeReplace: { ids: string[]; names: typeof wecomNames.value } | undefined
const savingWecom = computed(() => form.value.type === 'wecom_drive' && submitting.value)

function dataSourceError(error: { $httpStatus?: number; message?: string; error?: string }, fallback = '') {
  if (form.value.type === 'wecom_drive' && error?.$httpStatus === 429) {
    return t('datasource.wecomDrive.rateLimited')
  }
  return error?.message || error?.error || fallback
}

function discardDraft(draft: typeof tempDsId) {
  const id = draft.value
  draft.value = ''
  if (id) return deleteDataSource(id).catch(() => { /* best-effort cleanup */ })
}

function cancelWecomRequest() {
  if (!wecomRequest) return
  wecomRequest.abort()
  wecomRequest = undefined
  loadingResources.value = false
}

function resetWecomPicker(saved?: typeof wecomBeforeReplace) {
  invalidateDrawerSession()
  discardDraft(isEdit.value ? wecomPreviewId : tempDsId)
  loadingResources.value = false
  resources.value = []
  wecomKeyword.value = ''
  wecomRoot.value = 'spaces'
  wecomFolders.value = []
  wecomLoadError.value = ''
  wecomNextCursor.value = undefined
  wecomListedIds.clear()
  selectedResourceIds.value = saved?.ids || []
  wecomNames.value = saved?.names || {}
}

function loadWecom(root = wecomRoot.value, folders = wecomFolders.value) {
  if (root === 'spaces' && !folders.length) wecomKeyword.value = ''
  if (wecomRequest && root === wecomRoot.value &&
    folders.at(-1)?.external_id === wecomFolders.value.at(-1)?.external_id) return
  cancelWecomRequest()
  resources.value = []
  wecomListedIds.clear()
  wecomNextCursor.value = undefined
  wecomRoot.value = root
  wecomFolders.value = folders
  return loadWecomPage()
}

async function loadWecomPage() {
  if (wecomRequest) return
  wecomRequest = new AbortController()
  const { signal } = wecomRequest
  loadingResources.value = true
  wecomLoadError.value = ''
  const parent = wecomFolders.value.at(-1)?.external_id || wecomRoot.value
  try {
    const dsId = await ensureTempDataSource()
    if (!dsId || signal.aborted) return
    const page = await listResourcePage(dsId, parent, wecomNextCursor.value, signal)
    if (signal.aborted) return
    for (const item of page.resources) {
      if (wecomListedIds.has(item.external_id)) continue
      wecomListedIds.add(item.external_id)
      resources.value.push(item)
    }
    // A filtered page may have no visible items. Only the cursor indicates completion.
    wecomNextCursor.value = page.next_cursor
  } catch (e: any) {
    if (!signal.aborted) {
      wecomLoadError.value = dataSourceError(e, t('datasource.resourceLoadFailed'))
    }
  } finally {
    if (!signal.aborted) {
      wecomRequest = undefined
      loadingResources.value = false
    }
  }
}

function searchWecom() {
  const keyword = wecomKeyword.value.trim()
  return loadWecom(keyword ? `search:${keyword}` : 'spaces', [])
}

function toggleWecomResource(id: string, resource?: Resource) {
  if (selectedResourceIds.value.includes(id)) {
    selectedResourceIds.value = selectedResourceIds.value.filter(item => item !== id)
    delete wecomNames.value[id]
  } else if (resource) {
    selectedResourceIds.value = [...selectedResourceIds.value, id]
    wecomNames.value[id] = { name: resource.name, path: resource.metadata?.path }
  }
}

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

const connectorDefs = computed<ConnectorDef[]>(() => [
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
      { key: 'token', labelKey: 'datasource.field.confluencePat', placeholder: 'Server/DC PAT', secret: true, optional: true, hintKey: 'datasource.field.confluencePatHint' },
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
  {
    type: 'seafile', available: true, docUrl: 'https://help.seafile.com/',
    permissionDocUrl: '', permissionPageUrl: '', requiredPermissions: [],
    fields: [
      { key: 'base_url', labelKey: 'datasource.seafile.baseUrl', placeholder: 'https://seafile.example.com' },
      { key: 'api_token', labelKey: 'datasource.seafile.apiToken', placeholder: '', secret: true, hintKey: 'datasource.seafile.apiTokenHint' },
    ],
  },
  {
    type: 'wecom_drive', available: true,
    docUrl: 'https://open.work.weixin.qq.com/help2/pc/cat?doc_id=21677',
    permissionDocUrl: 'https://open.work.weixin.qq.com/help2/pc/21676',
    permissionPageUrl: '', requiredPermissions: [],
    fields: [
      { key: 'bot_id', labelKey: 'datasource.wecomDrive.botId', placeholder: '' },
      { key: 'bot_secret', labelKey: 'datasource.wecomDrive.botSecret', placeholder: '', secret: true },
    ],
  },
  {
    type: 'nextcloud', available: true,
    docUrl: 'https://docs.nextcloud.com/server/stable/user_manual/en/files/access_webdav.html',
    permissionDocUrl: '', permissionPageUrl: '', requiredPermissions: [],
    fields: [
      { key: 'base_url', labelKey: 'datasource.nextcloud.baseUrl', placeholder: 'https://nextcloud.example.com', hintKey: 'datasource.nextcloud.baseUrlHint' },
      { key: 'username', labelKey: 'datasource.nextcloud.username', placeholder: 'alice' },
      { key: 'app_password', labelKey: 'datasource.nextcloud.appPassword', placeholder: '', secret: true, hintKey: 'datasource.nextcloud.appPasswordHint' },
    ],
  },
])


const currentDef = computed(() => connectorDefs.value.find(d => d.type === form.value.type))

const displayedCredentialFields = computed(() => {
  const fields = currentDef.value?.fields || []
  if (form.value.type !== "confluence") return fields

  return fields.filter((field) => {
    if (field.key === "password" || field.key === "token") return form.value.config.credentials.edition !== "cloud"
    if (field.key === "api_token") return form.value.config.credentials.edition === "cloud"
    return true
  }).map((field) => {
    const hasPAT = form.value.config.credentials.edition !== "cloud" &&
      !!String(form.value.config.credentials.token || "").trim()
    if (field.key === "username" || field.key === "password") {
      return { ...field, optional: hasPAT }
    }
    return field
  })
})

// --- Saved credential reuse (create mode) ---
// Secrets are never returned to the browser. Instead, when the workspace
// already has a data source of this connector type with saved credentials,
// creation can reference its id (`credentials_source_id`): the backend copies
// the decrypted credential map server-side after verifying ownership and type.
// This removes the need to retype Feishu App ID/Secret for every new source.
interface CredentialSourceOption {
  id: string
  name?: string
  type?: string
  knowledge_base_name?: string
  updated_at?: string
  created_at?: string
  credentials?: DataSource['credentials']
}

const reusedCredentialSourceId = ref('')
const credentialSourceTouched = ref(false)
const remoteCredentialSources = ref<ReusableCredentialSource[]>([])
let credentialSourcesRequest = 0

function credentialSourceLabel(ds?: CredentialSourceOption | null): string {
  if (!ds) return ''
  const name = (ds.name || ds.type || '').trim() || ds.id
  const kbName = (ds.knowledge_base_name || '').trim()
  return kbName ? `${name} · ${kbName}` : name
}

function credentialReuseCandidates(type: string): CredentialSourceOption[] {
  if (!type || isEdit.value) return []
  const byId = new Map<string, CredentialSourceOption>()
  for (const ds of props.existingDataSources || []) {
    if (ds.id && ds.type === type && ds.credentials?.credentials?.configured === true) {
      byId.set(ds.id, ds)
    }
  }
  for (const ds of remoteCredentialSources.value) {
    if (ds.id && ds.type === type) {
      byId.set(ds.id, { ...byId.get(ds.id), ...ds })
    }
  }
  return [...byId.values()].sort((a, b) =>
    String(b.updated_at || b.created_at || '').localeCompare(String(a.updated_at || a.created_at || '')),
  )
}

async function loadReusableCredentialSources(type: string) {
  const request = ++credentialSourcesRequest
  if (isEdit.value || !type || typeof listReusableCredentialSources !== 'function') {
    remoteCredentialSources.value = []
    return
  }
  try {
    const res: any = await listReusableCredentialSources(type)
    if (request !== credentialSourcesRequest || form.value.type !== type) return
    const items = Array.isArray(res) ? res : Array.isArray(res?.data) ? res.data : []
    remoteCredentialSources.value = items
    // If the local KB had no candidates and the user has not touched the
    // credential inputs yet, default to the newest saved source.
    if (!credentialSourceTouched.value && !reusedCredentialSourceId.value) {
      const wasClean = !hasUnsavedChanges()
      const newest = credentialReuseCandidates(type)[0]?.id || ''
      if (newest) {
        reusedCredentialSourceId.value = newest
        if (wasClean) markEditorClean()
      }
    }
  } catch {
    if (request === credentialSourcesRequest) remoteCredentialSources.value = []
  }
}

const reusableCredentialSources = computed(() => credentialReuseCandidates(form.value.type))
const selectedReusableCredential = computed(() =>
  reusableCredentialSources.value.find(ds => ds.id === reusedCredentialSourceId.value),
)
const usingReusedCredentials = computed(() =>
  !isEdit.value && !!selectedReusableCredential.value,
)

function defaultReusableCredentialSourceId(type: string): string {
  return credentialReuseCandidates(type)[0]?.id || ''
}

function credentialReusePayload(): { credentials_source_id?: string } {
  return usingReusedCredentials.value
    ? { credentials_source_id: reusedCredentialSourceId.value }
    : {}
}

// --- Unsaved changes guard ---
// Clicking the drawer mask or pressing Esc must not silently discard a
// half-configured source (e.g. a list of Feishu links); those gestures are
// disabled on the drawer. An explicit cancel still warns when anything changed.
let cleanEditorSnapshot = ''
let closeConfirmOpen = false

function editorSnapshot(): string {
  return JSON.stringify({
    form: form.value,
    selectedResourceIds: selectedResourceIds.value,
    resolveLinkInput: resolveLinkInput.value,
    driveFolderToken: driveFolderToken.value,
    rssAuthHeaders: rssAuthHeaders.value,
    gitlabProjects: gitlabProjects.value,
    wikiAccessMode: wikiAccessMode.value,
    reusedCredentialSourceId: reusedCredentialSourceId.value,
  })
}

function markEditorClean() {
  cleanEditorSnapshot = editorSnapshot()
}

function hasUnsavedChanges(): boolean {
  return editorSnapshot() !== cleanEditorSnapshot
}

watch(reusedCredentialSourceId, (next, prev) => {
  if (needsConnectionTest()) {
    testResult.value = ''
    testErrorMsg.value = ''
  }
  if (isEdit.value || !tempDsId.value || !prev) return
  // The draft stores the previously chosen credentials server-side. Drop it
  // (and the listing loaded with them) so the next step recreates the draft
  // with the newly selected credential source.
  discardDraft(tempDsId)
  resources.value = []
  selectedResourceIds.value = []
  expandedResourceIds.value = new Set()
  loadedChildrenIds.value = new Set()
  loadingChildrenIds.value = new Set()
  treeFullyLoaded.value = false
  wikiAccessMode.value = ''
  resourcesLoadedOnce.value = false
  linkResolveErrors.value = []
  resolveLinkInput.value = ''
})

watch(reusableCredentialSources, (list) => {
  if (reusedCredentialSourceId.value && !list.some(ds => ds.id === reusedCredentialSourceId.value)) {
    reusedCredentialSourceId.value = ''
  }
})

// --- Drawer lifecycle ---

// The draft the picker lists through is per-session state: one open drawer, one
// draft. `drawerSession` counts opens and closes; a create that was sent in an
// earlier session is recognized by the mismatch and cleans its own row up (see
// ensureTempDataSource), instead of writing its id into a drawer that may by
// then be closed — or reopened with a different form.
let drawerSession = 0
let tempDsPromise: Promise<string> | null = null
let keepWecomPaused = false

function invalidateDrawerSession() {
  cancelWecomRequest()
  drawerSession++
  testing.value = false
  // A create from the session that was just left is not something a session
  // starting now may join, so the shared slot is emptied on both edges.
  tempDsPromise = null
}

function closeDrawerSession() {
  invalidateDrawerSession()
  if (!isEdit.value && !savingWecom.value) discardDraft(tempDsId)
  discardDraft(wecomPreviewId)
}

onBeforeUnmount(() => {
  if (form.value.type === 'wecom_drive') closeDrawerSession()
})

watch(visible, (v) => {
  if (!v) return closeDrawerSession()
  invalidateDrawerSession()
  // Replacing a bot may temporarily pause an active source while its scope is reset.
  keepWecomPaused = props.dataSource?.type === 'wecom_drive' && props.dataSource.status === 'paused'
  step.value = isEdit.value ? 1 : 0
  testResult.value = ''
  testErrorMsg.value = ''
  tempDsId.value = ''
  prereqExpanded.value = false
  pendingRemoveCredentials.value = false
  resources.value = []
  selectedResourceIds.value = []
  expandedResourceIds.value = new Set()
  loadedChildrenIds.value = new Set()
  loadingChildrenIds.value = new Set()
  treeFullyLoaded.value = false
  wikiAccessMode.value = ''
  resourcesLoadedOnce.value = false
  unavailableResourceIds.value = []
  refreshedSyncDeletedItems.value = []
  wecomBeforeReplace = undefined
  driveFolderToken.value = ''
  driveFolderTokenError.value = ''
  driveRootLoaded.value = false
  rssAuthHeaders.value = []
  gitlabProjects.value = []
  reusedCredentialSourceId.value = ''
  credentialSourceTouched.value = false
  remoteCredentialSources.value = []
  credentialSourcesRequest++
  closeConfirmOpen = false

  if (isEdit.value && props.dataSource) {
    // Reset edit/replace toggle every open so an aborted replace doesn't
    // carry over. credentialsConfigured will be refreshed from the
    // /credentials subresource (run separately below).
    replaceCredentialsMode.value = false
    credentialsConfigured.value = false
    refreshCredentialsStatus()
    testResult.value = credentialsConfigured.value ? 'success' : ''
    const editConfig = props.dataSource.config || {}
    form.value = {
      name: props.dataSource.name,
      type: props.dataSource.type,
      config: {
        credentials: {},
        resource_ids: editConfig.resource_ids || [],
        settings: props.dataSource.type === 'rss'
          ? hydrateRssFeedUrlsFromConfig(editConfig)
          : { ...(editConfig.settings || {}) },
      },
      sync_schedule: props.dataSource.sync_schedule,
      sync_mode: props.dataSource.sync_mode,
      conflict_strategy: props.dataSource.conflict_strategy,
      sync_deletions: props.dataSource.sync_deletions,
    }
    selectedResourceIds.value = form.value.config?.resource_ids || []
    if (form.value.type === 'wecom_drive') {
      form.value.sync_deletions = false
      resetWecomPicker({ ids: [...selectedResourceIds.value], names: { ...editConfig.settings?.wecom_names } })
    }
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
  } else {
    replaceCredentialsMode.value = false
    credentialsConfigured.value = false
    form.value = {
      name: '',
      type: '',
      config: { credentials: {}, resource_ids: [], settings: {} },
      sync_schedule: '0 0 */6 * * *',
      sync_mode: 'incremental',
      conflict_strategy: 'overwrite',
      sync_deletions: true,
    }
  }
  markEditorClean()
})

watch(
  () => form.value.config.credentials,
  () => {
    if (needsConnectionTest()) {
      if (form.value.type === 'wecom_drive' && step.value === 1 && (!isEdit.value || replaceCredentialsMode.value)) {
        resetWecomPicker()
      }
      testResult.value = ''
      testErrorMsg.value = ''
    }
  },
  // Invalidate old credentials before a validation can start for the new ones.
  { deep: true, flush: 'sync' },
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
  if (def.type === 'wecom_drive' || form.value.type === 'wecom_drive') {
    resetWecomPicker()
    driveFolderToken.value = ''
    driveFolderTokenError.value = ''
    driveRootLoaded.value = false
    form.value.config.settings = {}
    form.value.config.resource_ids = []
    form.value.sync_deletions = def.type !== 'wecom_drive'
  }
  form.value.type = def.type
  form.value.name = t(`datasource.connector.${def.type}`)
  form.value.config.credentials = def.type === "confluence" ? { edition: "server" } : {}
  if (isFeishuFamilyConnector(def.type)) {
    form.value.config.settings.parse_mode = form.value.config.settings.parse_mode || 'blocks'
  } else {
    // Backtracking from a Feishu/Lark type must not leak parse_mode into
    // other connectors' settings.
    delete form.value.config.settings.parse_mode
  }
  if (def.type === 'confluence') {
    form.value.config.settings = { ...form.value.config.settings, edition: 'server' }
  }
  // A new Yuque source opts into the book's folder hierarchy. Only on create:
  // an existing source keeps what it was built with, so the "folder layout is
  // owned by the connector" caveat never applies to sources that predate it.
  if (def.type === 'yuque' && !isEdit.value) {
    form.value.config.settings = { ...form.value.config.settings, folder_mode: 'toc' }
  }
  if (isGitLabConnector(def.type)) addGitLabProject()
  rssAuthHeaders.value = []
  credentialSourceTouched.value = false
  reusedCredentialSourceId.value = defaultReusableCredentialSourceId(def.type)
  remoteCredentialSources.value = []
  void loadReusableCredentialSources(def.type)
  step.value = 1
  markEditorClean()
}

// --- Test connection ---
async function testConnection() {
  syncRssAuthHeadersToCredentials()
  syncConfluencePublicFieldsToSettings()
  if (!validateRssFeedUrls()) return
  if (!usingReusedCredentials.value && (!isEdit.value || !credentialsConfigured.value || replaceCredentialsMode.value)) {
    const fields = displayedCredentialFields.value
    for (const f of fields) {
      if (f.optional || f.fieldType === 'custom_headers') continue
      if (!form.value.config.credentials[f.key]) {
        MessagePlugin.warning(`${t(f.labelKey)} ${t('datasource.isRequired')}`)
        return
      }
    }
  }

  const ownSession = drawerSession
  const current = () => ownSession === drawerSession && (form.value.type !== 'wecom_drive' || step.value === 1)
  testing.value = true
  testResult.value = ''
  testErrorMsg.value = ''
  try {
    // The main update endpoint ignores credentials. Only use the saved
    // connection when keeping its credentials; test replacements directly
    // without persisting them until the user saves the data source.
    if (usingReusedCredentials.value) {
      // Verify the saved source's stored credentials without ever receiving
      // them in the browser.
      await validateConnection(selectedReusableCredential.value?.id || '', form.value.type)
    } else if (isEdit.value && tempDsId.value && !needsConnectionTest()) {
      if (form.value.type !== 'wecom_drive') {
        await updateDataSource(tempDsId.value, {
          ...form.value,
          knowledge_base_id: props.kbId,
        } as any)
      }
      await validateConnection(tempDsId.value, form.value.type)
    } else {
      const creds = { ...form.value.config.credentials }
      if (form.value.type === 'rss') {
        // validate-credentials is credentials-only; feed URLs live in settings.
        creds.feed_urls = form.value.config.settings.feed_urls
      }
      await validateCredentials(form.value.type, creds)
    }
    if (!current()) return false
    testResult.value = 'success'
    MessagePlugin.success(t('datasource.testSuccess'))
    return true
  } catch (e: any) {
    if (!current()) return false
    testResult.value = 'error'
    testErrorMsg.value = dataSourceError(e)
    MessagePlugin.error(t('datasource.testFailed'))
  } finally {
    if (ownSession === drawerSession) testing.value = false
  }
}

// --- Load resources ---

// canCreateTempDataSource reports whether the create endpoint could accept a
// request built from the form as it stands. The endpoint rejects a request
// without a knowledge base (ErrKnowledgeBaseNotFound) and one whose type is not
// a registered connector (ErrConnectorNotFound) before the connector is ever
// reached, so a request missing either is certain to fail and must not be sent.
// The one thing left that the endpoint checks — the credentials a connector
// validates against the remote service — can only be answered by making the
// call, so it is deliberately not pre-empted here.
function canCreateTempDataSource(): boolean {
  return (props.kbId || '').trim() !== '' && String(form.value.type || '').trim() !== ''
}

// ensureTempDataSource returns the data source the picker lists through,
// creating the paused draft on first use (a data source must exist before the
// resource endpoint can be called) and keeping it in step with the form while
// the dialog is still a draft.
//
// This is not a side-effect-free lookup: with a draft already in hand it PUTs
// the current form to it (create mode), which is what keeps the row equal to
// the form the user sees. `persist` extends that flush to edit mode, where the
// row is otherwise left alone until submit — the Drive root loader needs it,
// because the listing it is about to make reads the folder token from the row.
//
// A single in-flight creation is shared, so two callers cannot create two rows
// for one dialog. The shared attempt is scoped to the drawer session that
// started it (see the visible watcher above): if the drawer was closed or
// reopened while the create was in flight, the row it produced is deleted and
// no id is handed back, so a late answer can neither be adopted by a new
// session nor be left behind as an orphan.
async function ensureTempDataSource(persist = false): Promise<string> {
  const wecom = form.value.type === 'wecom_drive'
  const draft = wecom && isEdit.value && replaceCredentialsMode.value ? wecomPreviewId : tempDsId
  if (draft.value) {
    // WeCom searches use only the bot credentials. A normal PUT cannot rotate them.
    if (wecom) return draft.value
    if (persist || !isEdit.value) {
      await updateDataSource(tempDsId.value, {
        ...form.value,
        knowledge_base_id: props.kbId,
      } as any)
    }
    return tempDsId.value
  }
  // A form that cannot produce a data source yet has nothing to list through,
  // so the create is skipped rather than sent: no request, no error, and — this
  // is the point of returning early — no cached promise, so a later attempt
  // with a real type creates the draft normally.
  if (!canCreateTempDataSource()) {
    // The drawer cannot reach this state through its own UI (a connector type
    // is always picked before step 2, and the parent only renders the dialog
    // once it has a knowledge base), so there is no form field the user could
    // be pointed at. A console line is what makes a "I pressed load and nothing
    // happened" report diagnosable.
    console.warn(
      '[DataSourceEditorDialog] skipped creating a temporary data source: ' +
      `connector type ${JSON.stringify(form.value.type)} or knowledge base id ${JSON.stringify(props.kbId)} is empty`,
    )
    return ''
  }
  if (!tempDsPromise) {
    const ownSession = drawerSession
    let pending: Promise<string>
    pending = (async () => {
      const reuse = credentialReusePayload()
      let createConfig: Record<string, any> | undefined
      if (usingReusedCredentials.value) {
        createConfig = {
          ...form.value.config,
          ...(wecom ? { resource_ids: [], settings: {} } : {}),
          credentials: {},
        }
      } else if (wecom) {
        createConfig = { credentials: { ...form.value.config.credentials }, resource_ids: [], settings: {} }
      }
      const res = await createDataSource({
        ...form.value,
        ...(createConfig ? { config: createConfig } : {}),
        ...reuse,
        knowledge_base_id: props.kbId,
        status: 'paused',
      } as any)
      const created = res?.data || res
      const createdId = typeof created?.id === 'string' ? created.id.trim() : ''
      if (drawerSession !== ownSession) {
        // The drawer was closed (or closed and reopened) while the create was
        // in flight. Nobody will ever list through — or clean up — this row, so
        // it is removed here, and '' tells the stale caller to stop rather than
        // report an error about a drawer the user already dismissed.
        if (createdId) {
          try {
            await deleteDataSource(createdId)
          } catch {
            // Ignore cleanup errors
          }
        }
        return ''
      }
      if (!createdId) {
        // A create that answered without an id cannot be listed through, and
        // /datasource//resources is certain to fail. Failing here instead keeps
        // tempDsId unset, so the next attempt can create a usable draft.
        throw new Error(t('datasource.saveFailed'))
      }
      draft.value = createdId
      return createdId
    })().finally(() => {
      // A settled attempt is never cached — a failed create must stay
      // retryable — but it must not clear a create a later session started.
      if (tempDsPromise === pending) tempDsPromise = null
    })
    tempDsPromise = pending
  }
  return tempDsPromise
}

async function loadResources() {
  loadingResources.value = true
  unavailableResourceIds.value = []
  try {
    syncConfluencePublicFieldsToSettings()
    // No id means the form cannot be created yet (a blank connector type, or a
    // missing knowledge base): the tree simply does not load, and nothing is
    // reported — the request that would have produced that error is not sent.
    const dsId = await ensureTempDataSource()
    if (!dsId) return

    const res = await listResources(dsId)
    const fetchedResources: Resource[] = res?.data || res || []
    if (isWikiConnector(form.value.type)) {
      // Keep roots parsed from pasted links when the space listing (re)loads,
      // so switching from 链接方式 to 空间方式 never drops a fresh selection
      // that the server does not know about yet.
      const fetchedIds = new Set(fetchedResources.map(r => r.external_id))
      const linkRoots = resources.value.filter(
        r => !r.parent_id && r.type !== 'wiki_space' && !fetchedIds.has(r.external_id),
      )
      resources.value = [...fetchedResources, ...linkRoots]
    } else {
      resources.value = fetchedResources
    }
    resourcesLoadedOnce.value = true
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
    if (isEdit.value) {
      if (!treeFullyLoaded.value) {
        const loaded = new Set(resources.value.map(r => r.external_id))
        const hidden = selectedResourceIds.value.filter(id => !loaded.has(id))
        if (hidden.length > 0) void revealExistingSelections(hidden)
        else await syncUnavailableSelections()
      } else {
        await syncUnavailableSelections()
      }
    }
  } catch (e: any) {
    MessagePlugin.error(e?.message || e?.error || t('datasource.resourceLoadFailed'))
  } finally {
    // A skipped load returns from the try block, so the spinner is cleared here
    // rather than after the block.
    loadingResources.value = false
  }
}

function lookupKnownDeletedTitle(id: string): string {
  const byExt = knownDeletedTitles.value.byExternalId.get(id)
  if (byExt) return byExt
  if (isFeishuFamilyConnector(form.value.type) && id.includes(':')) {
    const token = id.slice(id.indexOf(':') + 1)
    const byToken = knownDeletedTitles.value.byExternalId.get(token)
    if (byToken) return byToken
  }
  return knownDeletedTitles.value.uniqueBySourceResourceId.get(id) || ''
}

function hasKnownDeletedTitle(id: string): boolean {
  return lookupKnownDeletedTitle(id) !== ''
}

function isHiddenUnderLimitedContainer(id: string): boolean {
  if (form.value.type !== 'confluence' || !id.startsWith('page:')) return false
  const parts = id.split(':')
  if (parts.length < 3) return false
  const spaceId = parts[1]
  return resources.value.some(
    r => r.external_id === spaceId && r.metadata?.hierarchy_limitation === 'cloud_top_level_containers',
  )
}

async function syncUnavailableSelections() {
  if (!isEdit.value || isGitLabConnector(form.value.type) || form.value.type === 'rss') {
    unavailableResourceIds.value = []
    return
  }
  const loaded = new Set(resources.value.map(r => r.external_id))
  const rawMissing = selectedResourceIds.value.filter(id => !loaded.has(id))
  if (
    rawMissing.length > 0 &&
    tempDsId.value &&
    typeof getDataSource === 'function' &&
    !rawMissing.every(hasKnownDeletedTitle)
  ) {
    const ownSession = drawerSession
    try {
      const res = await getDataSource(tempDsId.value)
      if (drawerSession !== ownSession) return
      const fresh = res?.data || res
      const items = fresh?.last_sync_result?.deleted_items
      if (Array.isArray(items)) {
        refreshedSyncDeletedItems.value = items
      }
    } catch {
      // Fall back to resource token/id if fetching latest sync summary fails.
    }
  }
  unavailableResourceIds.value = rawMissing.filter(
    id => !isHiddenUnderLimitedContainer(id) || hasKnownDeletedTitle(id),
  )
}

// revealExistingSelections asks the backend which ancestors must be expanded to
// surface the current (possibly deeply nested) selection, then loads each level
// so the saved selection becomes visible and correctly checked in the tree.
async function revealExistingSelections(hiddenIds: string[]) {
  if (!tempDsId.value || hiddenIds.length === 0) return
  try {
    const res = await resolveResourceAncestors(tempDsId.value, hiddenIds)
    const ancestors: string[] = res?.data?.ancestors || res?.ancestors || []
    if (ancestors.length > 0) {
      const expanded = new Set(expandedResourceIds.value)
      for (const id of ancestors) expanded.add(id)
      expandedResourceIds.value = expanded
      // Load each ancestor level (children include the next ancestor / the
      // selection itself); calls are independent and dedup on merge.
      const results = await Promise.all(ancestors.map(id => ensureChildrenLoaded(id)))
      if (results.some(ok => !ok)) return
    }
    await syncUnavailableSelections()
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
  for (const sel of cover) {
    if (sel === id || isSelectionWithin(form.value.type, id, sel)) return true
  }
  return false
}

function checkResource(id: string, cover: Set<string>) {
  if (isCovered(id, cover)) return
  const descendants = new Set(getDescendantIds(id))
  for (const d of [...cover]) {
    if (descendants.has(d) || (d !== id && isSelectionWithin(form.value.type, d, id))) {
      cover.delete(d)
    }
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
    if (descendants.has(d)) cover.delete(d)
  }
}

function toggleResource(id: string) {
  const cover = new Set(selectedResourceIds.value)
  const seafile = isSeafileConnector(form.value.type)
  if (resourceRowState(id) === 'unchecked') {
    checkResource(id, cover)
  } else {
    uncheckResource(id, cover)
    // Unchecking also drops saved selections below this node that
    // the tree no longer lists; otherwise they could never be cleared.
    for (const sel of [...cover]) {
      if (isSelectionWithin(form.value.type, sel, id)) cover.delete(sel)
    }
  }
  if (seafile && new Set([...cover].map(seafileLibraryOf)).size > 1) {
    MessagePlugin.warning(t('datasource.seafile.singleLibraryOnly'))
    return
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
  syncRssAuthHeadersToCredentials()
  if (!validateRssFeedUrls()) return false
  if (usingReusedCredentials.value || (isEdit.value && credentialsConfigured.value && !replaceCredentialsMode.value)) {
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
  if (step.value === 1) {
    if (!validateStep1Fields()) return
    if (needsConnectionTest() && testResult.value !== 'success') {
      if (!await testConnection()) return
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
  // Seafile has no "whole account" scope: the backend rejects an empty selection.
  if (step.value === 2 && isSeafileConnector(form.value.type) && selectedResourceIds.value.length === 0) {
    MessagePlugin.warning(t('datasource.seafile.selectionRequired'))
    return
  }
  if (step.value === 2 && isWikiConnector(form.value.type)) {
    if (!wikiAccessMode.value) {
      MessagePlugin.warning(t('datasource.wikiAccessMode.required'))
      return
    }
    // A Feishu/Lark wiki sync always needs at least one root id (space or
    // node); submitting with none only fails later at sync time with a
    // backend error. If the user pasted a link and pressed Next without
    // clicking "Parse and add", parse it now instead of rejecting.
    if (
      wikiAccessMode.value === 'link' &&
      selectedResourceIds.value.length === 0 &&
      resolveLinkInput.value.trim()
    ) {
      await resolveDocumentLinks()
    }
    if (selectedResourceIds.value.length === 0) {
      MessagePlugin.warning(t(
        wikiAccessMode.value === 'link'
          ? 'datasource.resolveLinks.selectionRequired'
          : 'datasource.wikiAccessMode.spaceSelectionRequired',
      ))
      return
    }
  }
  if (step.value === 2 && form.value.type === 'nextcloud' && selectedResourceIds.value.length === 0) {
    MessagePlugin.warning(t('datasource.nextcloud.selectionRequired'))
    return
  }
  if (step.value === 2 && form.value.type === 'wecom_drive' && selectedResourceIds.value.length === 0) {
    MessagePlugin.warning(t('datasource.wecomDrive.selectionRequired'))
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
    if (form.value.type === 'wecom_drive') {
      void loadWecom()
      return
    }
    if (isWikiConnector(form.value.type)) {
      // Do not list wiki spaces before the user picks an access mode: an app
      // that only holds document-collaborator grants would otherwise land on
      // a "no wiki space" warning right away.
      if (isEdit.value) {
        if (!resourcesLoadedOnce.value && !loadingResources.value) {
          void loadResources().then(() => {
            if (!wikiAccessMode.value && resourcesLoadedOnce.value) {
              wikiAccessMode.value = resources.value.some(r => r.type === 'wiki_space') ? 'space' : 'link'
            }
          })
        }
      } else if (wikiAccessMode.value === 'space' && !resourcesLoadedOnce.value) {
        void loadResources()
      }
      return
    }
    loadResources()
  }
}

function prevStep() {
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
  if (form.value.type === 'wecom_drive') {
    return {
      credentials: tempDsId.value ? {} : { ...form.value.config.credentials },
      resource_ids: selectedResourceIds.value,
      settings: {
        ...form.value.config.settings,
        wecom_names: Object.fromEntries(selectedResourceIds.value
          .filter(id => wecomNames.value[id])
          .map(id => [id, wecomNames.value[id]])),
      },
    }
  }
  return {
    credentials: isEdit.value ? {} : { ...form.value.config.credentials },
    resource_ids: form.value.config.resource_ids,
    settings: form.value.config.settings,
  }
}

// In edit mode, when the user opted in to Replace credentials and typed at
// least one value, commit it to /credentials before the main PUT. Aborts
// the whole submit on failure so we don't leave the row partially saved.
async function commitCredentialsIfNeeded(dsId: string): Promise<boolean> {
  if (!isEdit.value || !replaceCredentialsMode.value) return true
  syncRssAuthHeadersToCredentials()
  syncConfluencePublicFieldsToSettings()
  const filled = Object.entries(form.value.config.credentials).filter(
    ([, v]) => typeof v === 'string' ? v !== '' : v != null,
  )
  if (filled.length === 0) return true
  try {
    await putDataSourceCredentials(dsId, Object.fromEntries(filled), form.value.type)
    credentialsConfigured.value = true
    replaceCredentialsMode.value = false
    form.value.config.credentials = {}
    rssAuthHeaders.value = []
    return true
  } catch (e: any) {
    MessagePlugin.error(dataSourceError(e, t('credential.saveFailed')))
    return false
  }
}

// --- Final submit ---
async function handleSubmit() {
  form.value.config.resource_ids = selectedResourceIds.value
  submitting.value = true
  try {
    let dataSourceId = tempDsId.value

    if (tempDsId.value) {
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
        status: keepWecomPaused ? 'paused' : 'active',
      } as any)
    } else {
      const res = await createDataSource({
        ...form.value,
        ...credentialReusePayload(),
        config: buildConfigPayload(),
        knowledge_base_id: props.kbId,
        status: 'active',
      } as any)
      const created = res?.data || res
      dataSourceId = created.id
    }

    // The row has been saved. Closing during the first sync must not discard it.
    tempDsId.value = ''
    if (isEdit.value) {
      // The parent reloads the source list as soon as it receives "saved".
      if (wecomPreviewId.value) await discardDraft(wecomPreviewId)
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
    visible.value = false
  } catch (e: any) {
    if (wecomPreviewId.value && !replaceCredentialsMode.value) {
      // /credentials succeeded, so a changed bot is already paused on the
      // server with an empty scope. Keep the editor's new selection for retry.
      await discardDraft(wecomPreviewId)
      emit('refresh')
    }
    MessagePlugin.error(dataSourceError(e, t('datasource.saveFailed')))
  }
  submitting.value = false
}

function handleClose() {
  if (savingWecom.value) return
  if (!hasUnsavedChanges()) {
    visible.value = false
    return
  }
  if (closeConfirmOpen) return
  closeConfirmOpen = true
  const dialog = DialogPlugin.confirm({
    header: t('common.unsavedChanges.title'),
    body: t('common.unsavedChanges.body'),
    theme: 'warning',
    confirmBtn: { content: t('common.unsavedChanges.discard'), theme: 'danger' },
    cancelBtn: { content: t('common.unsavedChanges.keepEditing') },
    onConfirm: () => {
      closeConfirmOpen = false
      dialog.destroy()
      visible.value = false
    },
    onClose: () => {
      closeConfirmOpen = false
      dialog.destroy()
    },
  })
}

async function handleDrawerConfirm() {
  if (step.value === 1 || step.value === 2) {
    await nextStep()
  } else if (step.value === 3) {
    handleSubmit()
  }
}

const loadedResourceIdSet = computed(() => new Set(resources.value.map(r => r.external_id)))

const knownDeletedTitles = computed(() => {
  const byExternalId = new Map<string, string>()
  const uniqueBySourceResourceId = new Map<string, string>()
  const ambiguousSourceResourceIds = new Set<string>()
  const lists = [
    refreshedSyncDeletedItems.value,
    props.dataSource?.latest_sync_log?.result?.deleted_items,
    props.dataSource?.last_sync_result?.deleted_items,
  ]
  for (const list of lists) {
    if (!Array.isArray(list)) continue
    for (const item of list) {
      const title = String(item?.title || '').trim()
      if (!title) continue
      if (item?.external_id && !byExternalId.has(item.external_id)) {
        byExternalId.set(item.external_id, title)
      }
      const srcId = item?.source_resource_id
      if (srcId && !ambiguousSourceResourceIds.has(srcId)) {
        const existing = uniqueBySourceResourceId.get(srcId)
        if (!existing) {
          uniqueBySourceResourceId.set(srcId, title)
        } else if (existing !== title) {
          uniqueBySourceResourceId.delete(srcId)
          ambiguousSourceResourceIds.add(srcId)
        }
      }
    }
  }
  return { byExternalId, uniqueBySourceResourceId }
})

function formatUnavailableResourceLabel(id: string): string {
  const known = lookupKnownDeletedTitle(id)
  if (known) return known
  if (isFeishuFamilyConnector(form.value.type) && id.includes(':')) {
    return id.slice(id.indexOf(':') + 1)
  }
  return id
}

const unavailableResources = computed(() =>
  unavailableResourceIds.value
    .filter(id => !loadedResourceIdSet.value.has(id))
    .map(id => ({
      external_id: id,
      label: formatUnavailableResourceLabel(id),
    })),
)

const selectedResourceCount = computed(() => {
  let count = 0
  for (const state of checkStates.value.values()) {
    if (state === 'checked') count++
  }
  for (const id of selectedResourceIds.value) {
    if (!loadedResourceIdSet.value.has(id)) count++
  }
  return count
})

const hasExpandableNodes = computed(() => resources.value.some(r => r.has_children))

function resourceIconName(r: Resource): string {
  // Seafile libraries expand like folders but are the top-level unit a data
  // source binds to, so they keep the root icon.
  if (r.type === 'library') return 'root-list'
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

function expandAllNodes() {
  const expandable = resources.value.filter(r => r.has_children)
  expandedResourceIds.value = new Set(expandable.map(r => r.external_id))
  // Lazily load children of any expanded node that hasn't been fetched yet.
  for (const r of expandable) {
    void ensureChildrenLoaded(r.external_id)
  }
}

function collapseAllNodes() {
  expandedResourceIds.value = new Set()
}

const resourceTypeLabelMap: Record<string, string> = {
  wiki_space: 'datasource.resourceType.wikiSpace',
  doc_category: 'datasource.resourceType.docCategory',
  book: 'datasource.resourceType.book',
  library: 'datasource.resourceType.library',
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
  const state = checkStates.value.get(id)
  if (state) return state
  return selectedResourceIds.value.includes(id) ? 'checked' : 'unchecked'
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
    :visible="visible"
    :title="drawerTitle"
    :description="drawerDescription"
    :class="[form.type ? `datasource-editor-drawer datasource-editor-drawer--${form.type}` : 'datasource-editor-drawer', { 'ds-fixed-step': step === 2 && !isGitLabConnector(form.type) }]"
    :hide-footer="step === 0"
    :confirm-text="drawerConfirmText"
    :confirm-loading="submitting || (step === 1 && testing)"
    :cancel-disabled="savingWecom"
    :close-on-overlay-click="false"
    :close-on-esc-keydown="false"
    storage-key="setting-drawer:width:datasource-editor"
    width="640px"
    @confirm="handleDrawerConfirm"
    @update:visible="!$event && handleClose()"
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
      <t-button variant="outline" :disabled="savingWecom" @click="prevStep">
        {{ t('datasource.back') }}
      </t-button>
    </template>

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
        v-if="currentDef && currentDef.requiredPermissions.length > 0"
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
          <span class="inline-alert__text">
            {{ form.type === 'wecom_drive' ? t('datasource.wecomDrive.setup') : t('datasource.docHint') }}
          </span>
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

        <div v-if="form.type === 'wecom_drive'" class="form-item">
          <p class="form-desc">{{ t('datasource.wecomDrive.authorization') }}</p>
          <a :href="currentDef?.permissionDocUrl" target="_blank" rel="noopener" class="doc-link">
            {{ t('datasource.wecomDrive.permissionsGuide') }}
            <t-icon name="link" class="link-icon" />
          </a>
          <p v-if="replaceCredentialsMode" class="form-desc">{{ t('datasource.wecomDrive.replaceHint') }}</p>
        </div>

        <div v-if="isEdit && credentialsConfigured && !replaceCredentialsMode" class="form-item">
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
          v-else-if="isEdit && !credentialsConfigured && !replaceCredentialsMode"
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
          <div v-if="!isEdit && reusableCredentialSources.length" class="form-item credential-reuse">
            <label class="form-label">{{ t('datasource.credentialReuse.label') }}</label>
            <t-select
              v-model="reusedCredentialSourceId"
              data-testid="credential-reuse-select"
              @change="credentialSourceTouched = true"
            >
              <t-option value="" :label="t('datasource.credentialReuse.manual')" />
              <t-option
                v-for="source in reusableCredentialSources"
                :key="source.id"
                :value="source.id"
                :label="credentialSourceLabel(source)"
              />
            </t-select>
            <p class="form-desc">
              {{ usingReusedCredentials
                ? t('datasource.credentialReuse.reuseHint', { name: credentialSourceLabel(selectedReusableCredential) })
                : t('datasource.credentialReuse.manualHint') }}
            </p>
          </div>
          <template v-if="!usingReusedCredentials">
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
          </template>
          <div v-if="isEdit && replaceCredentialsMode" class="credential-edit-actions">
            <t-button size="small" variant="text" @click="cancelReplaceCredentials">
              {{ t('common.cancel') }}
            </t-button>
          </div>
        </template>
      </section>
    </template>

    <section v-if="step === 1 && form.type === 'nextcloud'" class="setting-drawer__section">
      <div class="form-item">
        <label class="form-label">{{ t('datasource.nextcloud.includeExtensions') }}</label>
        <t-input v-model="form.config.settings.include_extensions" placeholder=".pdf, .md" />
      </div>
      <div class="form-item">
        <label class="form-label">{{ t('datasource.nextcloud.excludeExtensions') }}</label>
        <t-input v-model="form.config.settings.exclude_extensions" placeholder=".html" />
      </div>
      <p class="form-desc">{{ t('datasource.nextcloud.extensionsHint') }}</p>
    </section>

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
      <template v-else-if="form.type === 'wecom_drive'">
        <h4 class="setting-drawer__section-title">{{ t('datasource.step.resources') }}</h4>
        <p class="ds-resource-hint">{{ t('datasource.wecomDrive.scopeHint') }}</p>
        <div class="wecom-search">
          <t-input
            v-model="wecomKeyword"
            :placeholder="t('datasource.wecomDrive.searchPlaceholder')"
            clearable
            @clear="loadWecom('spaces', [])"
            @enter="searchWecom"
          />
          <t-button @click="searchWecom">{{ t('datasource.wecomDrive.search') }}</t-button>
        </div>
        <div class="wecom-path-nav">
          <t-button
            variant="text" size="small" :theme="wecomRoot === 'spaces' ? 'primary' : 'default'"
            @click="loadWecom('spaces', [])"
          >
            {{ t('datasource.wecomDrive.spaces') }}
          </t-button>
          <t-button
            v-if="wecomRoot.startsWith('search:')" variant="text" size="small" theme="primary"
            @click="loadWecom(wecomRoot, [])"
          >
            {{ t('datasource.wecomDrive.search') }} · {{ wecomRoot.slice(7) }}
          </t-button>
          <template v-for="(folder, index) in wecomFolders" :key="folder.external_id">
            <t-icon name="chevron-right" />
            <t-button
              variant="text" size="small"
              @click="loadWecom(wecomRoot, wecomFolders.slice(0, index + 1))"
            >{{ folder.name }}</t-button>
          </template>
        </div>
        <div class="resource-picker">
          <div v-if="resources.length" class="resource-picker__list">
            <div
              v-for="r in resources" :key="r.external_id"
              class="resource-picker__row wecom-row"
              :class="{ 'is-checked': selectedResourceIds.includes(r.external_id) }"
            >
              <t-checkbox
                :checked="selectedResourceIds.includes(r.external_id)"
                :aria-label="r.name"
                @change="toggleWecomResource(r.external_id, r)"
              />
              <button
                type="button" class="wecom-entry"
                @click="r.has_children ? loadWecom(wecomRoot, [...wecomFolders, r]) : toggleWecomResource(r.external_id, r)"
              >
                <span class="wecom-item">
                  <span class="resource-picker__label">
                    <span class="resource-picker__name" :title="r.name">{{ r.name || t('datasource.untitled') }}</span>
                    <span class="resource-picker__type">
                      {{ r.type === 'file' ? t('common.file') : t(`datasource.wecomDrive.${r.type}`) }}
                    </span>
                  </span>
                  <span v-if="r.metadata?.path" class="wecom-path" :title="r.metadata.path">{{ r.metadata.path }}</span>
                </span>
                <t-icon v-if="r.has_children" name="chevron-right" />
              </button>
            </div>
          </div>
          <div v-else-if="loadingResources && !wecomNextCursor" class="ds-loading-center"><t-loading /></div>
          <div v-else-if="!wecomLoadError && !wecomNextCursor" class="ds-resource-empty">{{ t('common.noResult') }}</div>
          <div v-if="wecomLoadError || wecomNextCursor" class="wecom-pagination">
            <span v-if="wecomLoadError" role="alert">{{ wecomLoadError }}</span>
            <t-button variant="text" theme="primary" :loading="loadingResources" @click="loadWecomPage">
              {{ wecomLoadError ? t('common.retry') : t('common.loadMore') }}
            </t-button>
          </div>
        </div>
        <div class="resource-picker__count">{{ t('knowledgeBase.selectedCount', { count: selectedResourceIds.length }) }}</div>
        <div v-if="selectedResourceIds.length" class="wecom-selected">
          <div v-for="id in selectedResourceIds" :key="id" class="wecom-selected__row">
            <div class="wecom-item">
              <span class="resource-picker__name" :title="wecomNames[id]?.name || id">{{ wecomNames[id]?.name || id }}</span>
              <span v-if="wecomNames[id]?.path" class="wecom-path" :title="wecomNames[id].path">{{ wecomNames[id].path }}</span>
            </div>
            <t-button size="small" variant="text" @click="toggleWecomResource(id)">{{ t('common.remove') }}</t-button>
          </div>
        </div>
      </template>
      <template v-else>
      <h4 class="setting-drawer__section-title">{{ t('datasource.step.resources') }}</h4>
      <p
        v-if="!isWikiConnector(form.type) || wikiAccessMode"
        class="ds-resource-hint"
      >
        {{ isWikiConnector(form.type)
          ? t(wikiAccessMode === 'link'
            ? 'datasource.wikiAccessMode.resourceHintLink'
            : 'datasource.wikiAccessMode.resourceHintSpace')
          : t('datasource.resourceHint') }}
      </p>

      <!-- Feishu/Lark wiki access mode chooser: link-first vs space-first.
           Picking one only then reveals (and, for space mode, loads) the
           matching entry so a link-only app is not greeted with a "not a
           member of any wiki space" warning on arrival. -->
      <div v-if="isWikiConnector(form.type)" class="wiki-access-mode">
        <p class="wiki-access-mode__label">{{ t('datasource.wikiAccessMode.label') }}</p>
        <div
          class="wiki-access-mode__options"
          role="radiogroup"
          :aria-label="t('datasource.wikiAccessMode.label')"
        >
          <button
            type="button"
            class="wiki-access-mode__card"
            :class="{ 'is-active': wikiAccessMode === 'link' }"
            role="radio"
            :aria-checked="wikiAccessMode === 'link'"
            @click="setWikiAccessMode('link')"
          >
            <span class="wiki-access-mode__card-title">
              <t-icon name="link" size="16px" />
              {{ t('datasource.wikiAccessMode.linkTitle') }}
            </span>
            <span class="wiki-access-mode__card-desc">{{ t('datasource.wikiAccessMode.linkDesc') }}</span>
          </button>
          <button
            type="button"
            class="wiki-access-mode__card"
            :class="{ 'is-active': wikiAccessMode === 'space' }"
            role="radio"
            :aria-checked="wikiAccessMode === 'space'"
            @click="setWikiAccessMode('space')"
          >
            <span class="wiki-access-mode__card-title">
              <t-icon name="root-list" size="16px" />
              {{ t('datasource.wikiAccessMode.spaceTitle') }}
            </span>
            <span class="wiki-access-mode__card-desc">{{ t('datasource.wikiAccessMode.spaceDesc') }}</span>
          </button>
        </div>
      </div>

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

      <!-- Feishu/Lark wiki document-link entry: sync a document authorised to
           the app directly (as a document collaborator) and its sub-documents,
           without the app joining the wiki space. -->
      <div
        v-if="isWikiConnector(form.type) && wikiAccessMode === 'link'"
        class="resolve-links-input"
      >
        <label class="resolve-links-input__label">
          {{ t('datasource.resolveLinks.label') }}
          <t-tooltip :content="t('datasource.resolveLinks.hint')" placement="top">
            <t-icon name="help-circle" class="drive-folder-input__help" />
          </t-tooltip>
        </label>
        <div class="resolve-links-input__row">
          <t-textarea
            v-model="resolveLinkInput"
            :placeholder="t('datasource.resolveLinks.placeholder')"
            :autosize="{ minRows: 2, maxRows: 4 }"
            :disabled="resolvingLinks"
            @keydown.ctrl.enter="resolveDocumentLinks"
          />
          <t-button
            theme="primary"
            :loading="resolvingLinks"
            :disabled="!resolveLinkInput.trim()"
            @click="resolveDocumentLinks"
          >
            {{ t('datasource.resolveLinks.add') }}
          </t-button>
        </div>
        <ul v-if="linkResolveErrors.length" class="resolve-links-input__errors">
          <li v-for="(err, idx) in linkResolveErrors" :key="`${err.ref}:${idx}`">
            <code>{{ err.ref }}</code> {{ err.message }}
          </li>
        </ul>
        <p
          v-if="resources.length === 0 && unavailableResources.length === 0 && !loadingResources"
          class="resolve-links-input__hint"
        >
          {{ t('datasource.resolveLinks.emptyHint') }}
        </p>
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
      <div v-else-if="resources.length > 0 || unavailableResources.length > 0" class="resource-picker">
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
        <div class="resource-picker__list" role="tree">
          <div
            v-for="u in unavailableResources"
            :key="`unavailable:${u.external_id}`"
            class="resource-picker__row resource-picker__row--unavailable"
            :class="{ 'is-checked': resourceRowState(u.external_id) === 'checked' }"
            role="treeitem"
            @click="toggleResource(u.external_id)"
          >
            <span class="resource-picker__expand-spacer" aria-hidden="true" />
            <span
              class="resource-picker__check"
              :class="{ 'is-checked': resourceRowState(u.external_id) === 'checked' }"
              aria-hidden="true"
            >
              <svg
                v-if="resourceRowState(u.external_id) === 'checked'"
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
              <t-icon name="file" size="16px" />
            </span>
            <span class="resource-picker__label">
              <span
                class="resource-picker__name"
                :title="u.label !== u.external_id ? `${u.label} (${u.external_id})` : u.external_id"
              >
                {{ u.label }}
              </span>
              <span class="resource-picker__type resource-picker__type--unavailable">
                {{ t('datasource.resourceUnavailable') }}
              </span>
            </span>
          </div>
          <template
            v-for="{ resource: r, depth, noticeAfter } in visibleTree"
            :key="noticeAfter ? `${r.external_id}__notice` : r.external_id"
          >
          <div
            v-if="!noticeAfter"
            class="resource-picker__row"
            :class="{
              'is-checked': resourceRowState(r.external_id) === 'checked',
              'is-indeterminate': resourceRowState(r.external_id) === 'indeterminate',
            }"
            :style="{ '--depth': depth }"
            role="treeitem"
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
        </div>
      </div>
      <div
        v-else-if="!isWikiConnector(form.type) || wikiAccessMode === 'space'"
        class="ds-resource-empty"
      >
        <t-icon name="info-circle" size="32px" style="color: var(--td-warning-color); margin-bottom: 8px;" />
        <p class="ds-empty-title">{{ t(`datasource.noResources_${form.type}`, t('datasource.noResources')) }}</p>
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

        <div v-if="isFeishuFamilyConnector(form.type)" class="form-item form-item--flat">
          <label class="form-label">{{ t('datasource.parseModeLabel') }}</label>
          <div class="option-group" role="radiogroup" :aria-label="t('datasource.parseModeLabel')">
            <button
              v-if="isEdit"
              type="button"
              class="option-pill"
              :class="{ 'is-active': feishuParseMode === '' }"
              role="radio"
              :aria-checked="feishuParseMode === ''"
              @click="feishuParseMode = ''"
            >
              {{ t('datasource.parseMode.inherit') }}
            </button>
            <button
              type="button"
              class="option-pill"
              :class="{ 'is-active': feishuParseMode === 'blocks' }"
              role="radio"
              :aria-checked="feishuParseMode === 'blocks'"
              @click="feishuParseMode = 'blocks'"
            >
              {{ t('datasource.parseMode.blocks') }}
            </button>
            <button
              type="button"
              class="option-pill"
              :class="{ 'is-active': feishuParseMode === 'export' }"
              role="radio"
              :aria-checked="feishuParseMode === 'export'"
              @click="feishuParseMode = 'export'"
            >
              {{ t('datasource.parseMode.export') }}
            </button>
          </div>
          <p class="form-desc">{{ t('datasource.parseModeHint') }}</p>
        </div>

        <p v-if="form.type === 'wecom_drive'" class="form-desc">{{ t('datasource.wecomDrive.syncHint') }}</p>
        <div v-else class="form-item form-item--flat">
          <t-checkbox v-model="form.sync_deletions">{{ t('datasource.syncDeletions') }}</t-checkbox>
        </div>
      </section>

      <!-- DingTalk only: which extra node types the connector may ingest. -->
      <section v-if="form.type === 'dingtalk'" class="setting-drawer__section">
        <h4 class="setting-drawer__section-title">{{ t('datasource.dingtalkIngestLabel') }}</h4>
        <div class="form-item form-item--flat">
          <t-checkbox v-model="dingtalkIncludeUploadedFiles">
            {{ t('datasource.dingtalkIncludeUploadedFiles') }}
          </t-checkbox>
        </div>
        <p class="form-desc">{{ t('datasource.dingtalkIncludeUploadedFilesHint') }}</p>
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

.wecom-search,
.wecom-path-nav,
.wecom-entry,
.wecom-selected__row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.wecom-path-nav {
  overflow-x: auto;
  flex-shrink: 0;
  gap: 2px;
}

.wecom-pagination {
  flex-shrink: 0;
  text-align: center;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.resource-picker__row.wecom-row {
  grid-template-columns: 16px minmax(0, 1fr);
}

.wecom-entry {
  padding: 0;
  border: 0;
  text-align: left;
  color: var(--td-text-color-secondary);
  background: transparent;
  cursor: inherit;
}

.wecom-item {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.wecom-path {
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.wecom-selected {
  max-height: 25%;
  overflow-y: auto;
}

.wecom-selected__row {
  padding: 4px 8px;
}

/* Feishu/Lark wiki access-mode chooser (link vs space). */
.wiki-access-mode {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.wiki-access-mode__label {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.wiki-access-mode__options {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 8px;
}

.wiki-access-mode__card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
  padding: 10px 12px;
  border: 1px solid var(--td-border-level-1-color);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, background var(--app-motion-fast) ease, box-shadow var(--app-motion-fast) ease;
}

.wiki-access-mode__card:hover {
  border-color: var(--td-brand-color);
}

.wiki-access-mode__card:focus-visible {
  outline: 2px solid var(--td-brand-color);
  outline-offset: 1px;
}

.wiki-access-mode__card.is-active {
  border-color: var(--td-brand-color);
  background: var(--td-brand-color-light);
  box-shadow: 0 0 0 1px var(--td-brand-color) inset;
}

.wiki-access-mode__card-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-md);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.wiki-access-mode__card.is-active .wiki-access-mode__card-title {
  color: var(--td-brand-color);
}

.wiki-access-mode__card-desc {
  font-size: var(--app-text-sm);
  line-height: 1.45;
  color: var(--td-text-color-secondary);
}

/* Feishu/Lark wiki document-link input - paste authorised document links. */
.resolve-links-input {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--td-border-level-1-color);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.resolve-links-input__label {
  display: flex;
  align-items: center;
  gap: 4px;
  font-size: var(--app-text-md);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.resolve-links-input__row {
  display: flex;
  gap: 8px;
  align-items: flex-start;
}

.resolve-links-input__errors {
  margin: 0;
  padding-left: 18px;
  font-size: var(--app-text-sm);
  color: var(--td-error-color);
}

.resolve-links-input__errors code {
  word-break: break-all;
}

.resolve-links-input__hint {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);}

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

.resource-picker {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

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

.resource-picker__type--unavailable {
  color: var(--td-warning-color);
  background: var(--td-warning-color-1);
}

.resource-picker__row--unavailable .resource-picker__name {
  color: var(--td-text-color-secondary);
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
