import { computed, onScopeDispose, ref, watch } from 'vue'
import { DEFAULT_RESOURCE_SORT, RESOURCE_SORT_OPTIONS, type ResourceSortValue } from '../utils/resourceSorting'
import { readUserId, safeGetItem, safeSetItem } from './preferenceStorage'

interface SortContext {
  readonly user: { id: string } | null
  readonly effectiveTenantId: number | null
  readonly isLoggedIn: boolean
}

const sessionKeys = ['weknora_token', 'weknora_user', 'weknora_selected_tenant_id', 'weknora_tenant']

function validTenant(id: unknown): id is number {
  return typeof id === 'number' && Number.isSafeInteger(id) && id > 0
}

function storedTenantId(): unknown {
  const selected = safeGetItem('weknora_selected_tenant_id')
  if (selected) return Number(selected)
  try {
    const id = JSON.parse(safeGetItem('weknora_tenant') ?? 'null')?.id
    return typeof id === 'string' ? Number(id) : id
  } catch {
    return null
  }
}

export function useResourceSortPreference(auth: SortContext, list: 'kb' | 'agent' | 'organization') {
  const sort = ref<ResourceSortValue>(DEFAULT_RESOURCE_SORT)
  let activeKey: string | null = null

  function sessionKey() {
    if (!auth.isLoggedIn || !auth.user?.id || auth.user.id === 'anon' || !validTenant(auth.effectiveTenantId)) return null
    if (!safeGetItem('weknora_token')) return null
    const id = readUserId()
    const tenant = storedTenantId()
    if (id === 'anon' || !validTenant(tenant)) return null
    return `WeKnora_${id}_t${tenant}_${list}_sort`
  }

  function restore() {
    activeKey = sessionKey()
    const saved = activeKey ? safeGetItem(activeKey) : null
    sort.value = RESOURCE_SORT_OPTIONS.find(option => option.value === saved)?.value ?? DEFAULT_RESOURCE_SORT
  }

  // Auth setters persist after updating their refs; read once those synchronous writes finish.
  watch([() => auth.isLoggedIn, () => auth.user?.id, () => auth.effectiveTenantId], restore, { immediate: true })

  if (typeof window !== 'undefined') {
    const tab = window
    const onStorage = (event: StorageEvent) => {
      if (event.key === null || sessionKeys.includes(event.key) || event.key === activeKey) restore()
    }
    tab.addEventListener('storage', onStorage)
    onScopeDispose(() => tab.removeEventListener('storage', onStorage))
  }

  return computed({
    get: () => sort.value,
    set(value: ResourceSortValue) {
      // Another tab may have switched sessions before its storage event reaches this tab.
      activeKey = sessionKey()
      sort.value = value
      if (activeKey) safeSetItem(activeKey, value)
    },
  })
}
