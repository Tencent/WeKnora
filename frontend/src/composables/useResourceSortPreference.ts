import { computed, ref, watch } from 'vue'
import { DEFAULT_RESOURCE_SORT, RESOURCE_SORT_OPTIONS, type ResourceSortValue } from '../utils/resourceSorting'
import { safeGetItem, safeSetItem } from './preferenceStorage'

interface SortContext {
  readonly user: { id: string } | null
  readonly effectiveTenantId: number | null
  readonly isLoggedIn: boolean
}

export function useResourceSortPreference(auth: SortContext, list: 'kb' | 'agent' | 'organization') {
  const key = computed(() => {
    const id = auth.user?.id
    const tenant = auth.effectiveTenantId
    if (!auth.isLoggedIn || !id || id === 'anon' || tenant === null || !Number.isSafeInteger(tenant) || tenant <= 0) return null
    return `WeKnora_${id}_t${tenant}_${list}_sort`
  })
  const sort = ref<ResourceSortValue>(DEFAULT_RESOURCE_SORT)
  watch(key, storageKey => {
    const saved = storageKey ? safeGetItem(storageKey) : null
    sort.value = RESOURCE_SORT_OPTIONS.find(option => option.value === saved)?.value ?? DEFAULT_RESOURCE_SORT
  }, { immediate: true, flush: 'sync' })

  return computed({
    get: () => sort.value,
    set(value: ResourceSortValue) {
      sort.value = value
      if (key.value) safeSetItem(key.value, value)
    },
  })
}
