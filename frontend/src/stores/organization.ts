import { defineStore } from 'pinia'
import { ref, computed, watch } from 'vue'
import type {
  Organization,
  OrganizationMember,
  SharedKnowledgeBase,
  SharedAgentInfo,
  OrganizationPreview,
  ResourceCountsByOrg,
  SearchableOrganizationItem,
  UpdateOrganizationRequest,
  ShareKnowledgeBaseRequest,
  UpdateSharePermissionRequest,
  InviteMemberRequest,
  ReviewJoinRequestRequest,
  RequestRoleUpgradeRequest,
  ApiResponse,
  KnowledgeBaseShare,
  AgentShareResponse
} from '@/api/organization'
import {
  listMyOrganizations,
  createOrganization,
  updateOrganization as updateOrganizationApi,
  deleteOrganization,
  joinOrganization as joinOrganizationApi,
  joinOrganizationById as joinOrganizationByIdApi,
  previewOrganization,
  leaveOrganization,
  generateInviteCode,
  listMembers,
  updateMemberRole,
  removeMember,
  listSharedKnowledgeBases,
  listSharedAgents,
  searchSearchableOrganizations,
  shareKnowledgeBase as shareKnowledgeBaseApi,
  removeShare as removeShareApi,
  updateSharePermission as updateSharePermissionApi,
  shareAgent as shareAgentApi,
  removeAgentShare as removeAgentShareApi,
  inviteMember as inviteMemberApi,
  reviewJoinRequest as reviewJoinRequestApi,
  requestRoleUpgrade as requestRoleUpgradeApi
} from '@/api/organization'
import { getCurrentLanguage } from '@/utils/request'
import { createVersionedRequestCoordinator } from './versionedRequest'
import { shouldForceLocalizedRefetch } from './localizedResourceCache'
import {
  applyOrganizationResourceDelta,
  upsertById,
  mergeById,
  reviewMemberCountDelta
} from './organizationState'

export const useOrganizationStore = defineStore('organization', () => {
  // State
  const organizations = ref<Organization[]>([])
  const currentOrganization = ref<Organization | null>(null)
  const currentMembers = ref<OrganizationMember[]>([])
  const sharedKnowledgeBases = ref<SharedKnowledgeBase[]>([])
  const sharedAgents = ref<SharedAgentInfo[]>([])
  // 共享列表是否已成功拉取过（语言切换/失效时回到 false）。工具与校正逻辑
  // 用它区分「列表已取到但没有这个智能体」和「列表还没取到」。
  const sharedAgentsLoaded = ref(false)
  const searchableOrganizations = ref<SearchableOrganizationItem[]>([])
  const previewData = ref<OrganizationPreview | null>(null)
  const loading = ref(false)
  const error = ref<string | null>(null)
  /** 各空间内知识库/智能体数量（由 GET /organizations 的 resource_counts 填充，供列表侧栏使用） */
  const resourceCounts = ref<ResourceCountsByOrg | null>(null)
  // 组织 / 共享资源列表不设 TTL：每次 fetch 都发请求（并发共用同一个），
  // 写操作后 `fetch({ force: true })` 排在飞行中的请求之后再拉一次。
  // 输入联想的搜索结果例外，按查询串短期记忆，写操作时整体清空。
  const SEARCHABLE_ORGANIZATION_TTL_MS = 5 * 60_000
  /** 共享智能体含按请求语言本地化的内置名称；切换 UI 语言后快照随之失效 */
  let sharedAgentsLoadedLocale = ''
  let sharedAgentsInflightLocale = ''
  let searchableOrganizationsRequestSequence = 0
  const searchableOrganizationCache = new Map<
    string,
    { data: SearchableOrganizationItem[]; loadedAt: number }
  >()

  // Computed
  const myOrganizations = computed(() => organizations.value)
  
  const ownedOrganizations = computed(() => 
    organizations.value.filter(org => org.is_owner)
  )

  const joinedOrganizations = computed(() => 
    organizations.value.filter(org => !org.is_owner)
  )

  /** 当前用户作为管理员/创建者可见的待审批加入申请总数（用于侧栏提醒） */
  const totalPendingJoinRequestCount = computed(() =>
    organizations.value.reduce((sum, org) => sum + (org.pending_join_request_count ?? 0), 0)
  )

  // Actions

  /**
   * Fetch all organizations the user belongs to.
   * 并发去重，列表页与侧栏等多处共用。
   */
  const organizationsRequest = createVersionedRequestCoordinator(
    async () => {
      loading.value = true
      error.value = null
      try {
        return await listMyOrganizations()
      } finally {
        loading.value = false
      }
    },
    (response) => {
      if (response.success && response.data) {
        organizations.value = response.data.organizations
        resourceCounts.value = response.data.resource_counts ?? null
      } else {
        resourceCounts.value = null
        error.value = response.message || 'Failed to fetch organizations'
      }
    }
  )

  async function fetchOrganizations(options?: { force?: boolean }) {
    return organizationsRequest.fetch(options?.force ?? false)
  }

  function patchOrganization(id: string, patch: Partial<Organization>) {
    organizationsRequest.invalidate()
    organizations.value = organizations.value.map(org =>
      org.id === id ? { ...org, ...patch } : org
    )
    if (currentOrganization.value?.id === id) {
      currentOrganization.value = { ...currentOrganization.value, ...patch }
    }
  }

  function upsertOrganization(organization: Organization) {
    organizationsRequest.invalidate()
    organizations.value = upsertById(organizations.value, organization)
    if (currentOrganization.value?.id === organization.id) {
      currentOrganization.value = organization
    }
  }

  /**
   * Merge a detail payload (which may omit list-only aggregate fields) onto the
   * existing card instead of replacing it, so badges like share_count survive.
   */
  function mergeOrganizationDetail(organization: Organization) {
    organizationsRequest.invalidate()
    const next = mergeById(organizations.value, organization)
    organizations.value = next
    currentOrganization.value =
      next.find(org => org.id === organization.id) ?? organization
  }

  function adjustOrganizationResourceCount(
    organizationId: string,
    resource: 'knowledge_bases' | 'agents',
    delta: number
  ) {
    organizationsRequest.invalidate()
    const result = applyOrganizationResourceDelta(
      organizations.value,
      resourceCounts.value,
      organizationId,
      resource,
      delta
    )
    organizations.value = result.organizations
    resourceCounts.value = result.resourceCounts
    if (currentOrganization.value?.id === organizationId) {
      currentOrganization.value =
        result.organizations.find(org => org.id === organizationId) ?? currentOrganization.value
    }
  }

  /**
   * Create a new organization
   */
  async function create(name: string, description?: string, avatar?: string) {
    loading.value = true
    error.value = null
    try {
      const response = await createOrganization({ name, description, avatar })
      if (response.success && response.data) {
        upsertOrganization(response.data)
        // 创建接口不返回 resource_counts 等聚合字段，强刷一次列表补齐。
        void fetchOrganizations({ force: true })
        return response.data
      } else {
        error.value = response.message || 'Failed to create organization'
        return null
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to create organization'
      return null
    } finally {
      loading.value = false
    }
  }

  /**
   * Update an organization
   */
  async function updateOrganization(id: string, updates: UpdateOrganizationRequest) {
    loading.value = true
    error.value = null
    try {
      const response = await updateOrganizationApi(id, updates)
      if (response.success && response.data) {
        upsertOrganization(response.data)
        void fetchOrganizations({ force: true })
        return response.data
      } else {
        error.value = response.message || 'Failed to update organization'
        return null
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to update organization'
      return null
    } finally {
      loading.value = false
    }
  }

  async function update(id: string, name?: string, description?: string) {
    return updateOrganization(id, { name, description })
  }

  /**
   * Delete an organization
   */
  async function remove(id: string) {
    loading.value = true
    error.value = null
    try {
      const response = await deleteOrganization(id)
      if (response.success) {
        organizationsRequest.invalidate()
        organizations.value = organizations.value.filter(o => o.id !== id)
        if (currentOrganization.value?.id === id) {
          currentOrganization.value = null
        }
        return true
      } else {
        error.value = response.message || 'Failed to delete organization'
        return false
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to delete organization'
      return false
    } finally {
      loading.value = false
    }
  }

  /**
   * Preview an organization by invite code (without joining)
   */
  async function preview(inviteCode: string) {
    loading.value = true
    error.value = null
    previewData.value = null
    try {
      const response = await previewOrganization(inviteCode)
      if (response.success && response.data) {
        previewData.value = response.data
        return response.data
      } else {
        error.value = response.message || 'Failed to preview organization'
        return null
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to preview organization'
      return null
    } finally {
      loading.value = false
    }
  }

  /**
   * Join an organization by invite code
   */
  async function join(inviteCode: string) {
    loading.value = true
    error.value = null
    try {
      const response = await joinOrganizationApi({ invite_code: inviteCode })
      if (response.success && response.data) {
        upsertOrganization(response.data)
        invalidateSearchableOrganizations(response.data.id)
        void fetchOrganizations({ force: true })
        return response.data
      } else {
        error.value = response.message || 'Failed to join organization'
        return null
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to join organization'
      return null
    } finally {
      loading.value = false
    }
  }

  /**
   * Leave an organization
   */
  async function leave(id: string) {
    loading.value = true
    error.value = null
    try {
      const response = await leaveOrganization(id)
      if (response.success) {
        organizationsRequest.invalidate()
        organizations.value = organizations.value.filter(o => o.id !== id)
        if (currentOrganization.value?.id === id) {
          currentOrganization.value = null
        }
        return true
      } else {
        error.value = response.message || 'Failed to leave organization'
        return false
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to leave organization'
      return false
    } finally {
      loading.value = false
    }
  }

  /**
   * Generate a new invite code
   */
  async function refreshInviteCode(id: string) {
    loading.value = true
    error.value = null
    try {
      const response = await generateInviteCode(id)
      if (response.success && response.data) {
        patchOrganization(id, { invite_code: response.data.invite_code })
        void fetchOrganizations({ force: true })
        return response.data.invite_code
      } else {
        error.value = response.message || 'Failed to generate invite code'
        return null
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to generate invite code'
      return null
    } finally {
      loading.value = false
    }
  }

  /**
   * Fetch members of an organization
   */
  async function fetchMembers(orgId: string) {
    loading.value = true
    error.value = null
    try {
      const response = await listMembers(orgId)
      if (response.success && response.data) {
        currentMembers.value = response.data.members
        return response.data.members
      } else {
        error.value = response.message || 'Failed to fetch members'
        return []
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to fetch members'
      return []
    } finally {
      loading.value = false
    }
  }

  /**
   * Update a member's role (member identified by tenant_id)
   */
  async function changeMemberRole(orgId: string, tenantId: number, role: 'admin' | 'editor' | 'viewer') {
    loading.value = true
    error.value = null
    try {
      const response = await updateMemberRole(orgId, tenantId, { role })
      if (response.success) {
        const member = currentMembers.value.find(m => m.tenant_id === tenantId)
        if (member) {
          member.role = role
        }
        return true
      } else {
        error.value = response.message || 'Failed to update member role'
        return false
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to update member role'
      return false
    } finally {
      loading.value = false
    }
  }

  /**
   * Remove a member from organization (member identified by tenant_id)
   */
  async function kickMember(orgId: string, tenantId: number) {
    loading.value = true
    error.value = null
    try {
      const response = await removeMember(orgId, tenantId)
      if (response.success) {
        currentMembers.value = currentMembers.value.filter(m => m.tenant_id !== tenantId)
        const organization = organizations.value.find(org => org.id === orgId)
        patchOrganization(orgId, {
          member_count: Math.max(0, (organization?.member_count ?? 0) - 1)
        })
        void fetchOrganizations({ force: true })
        return true
      } else {
        error.value = response.message || 'Failed to remove member'
        return false
      }
    } catch (e: any) {
      error.value = e.message || 'Failed to remove member'
      return false
    } finally {
      loading.value = false
    }
  }

  /**
   * Fetch shared knowledge bases.
   * 并发去重，避免对话页等多处同时重复请求。
   */
  const sharedKnowledgeBasesRequest = createVersionedRequestCoordinator(
    async () => {
      loading.value = true
      error.value = null
      try {
        return await listSharedKnowledgeBases()
      } finally {
        loading.value = false
      }
    },
    (response) => {
      if (response.success && response.data) {
        sharedKnowledgeBases.value = response.data.filter(s => s.knowledge_base != null)
      } else {
        error.value = response.message || 'Failed to fetch shared knowledge bases'
      }
    }
  )

  async function fetchSharedKnowledgeBases(options?: { force?: boolean }) {
    await sharedKnowledgeBasesRequest.fetch(options?.force ?? false)
    return sharedKnowledgeBases.value
  }

  /**
   * Fetch shared agents (shared to me through organizations).
   * 并发去重；快照只对拉取时的 UI 语言有效。
   */
  const sharedAgentsRequest = createVersionedRequestCoordinator(
    async () => {
      const locale = getCurrentLanguage()
      sharedAgentsInflightLocale = locale
      const response = await listSharedAgents()
      return { response, locale }
    },
    ({ response, locale }) => {
      if (response.success && response.data) {
        sharedAgents.value = response.data.filter(s => s.agent != null)
        sharedAgentsLoaded.value = true
        sharedAgentsLoadedLocale = locale
      }
    }
  )

  watch(
    () => getCurrentLanguage(),
    (locale) => {
      if (sharedAgentsLoadedLocale && sharedAgentsLoadedLocale !== locale) {
        sharedAgentsRequest.invalidate()
        sharedAgentsLoaded.value = false
        sharedAgentsLoadedLocale = ''
        sharedAgentsInflightLocale = ''
      }
    },
  )

  async function fetchSharedAgents(options?: { force?: boolean }) {
    const locale = getCurrentLanguage()
    const force = options?.force ?? false
    // 飞行中的请求是用另一种语言发起的：不能复用它，排在它后面再发一次。
    const mustForce =
      force ||
      shouldForceLocalizedRefetch(
        sharedAgentsRequest.hasInFlightRequest(),
        sharedAgentsInflightLocale,
        locale,
      )
    await sharedAgentsRequest.fetch(mustForce)
    return sharedAgents.value
  }

  interface InvalidateOrganizationDataOptions {
    organizations?: boolean
    sharedKnowledgeBases?: boolean
    sharedAgents?: boolean
    searchableOrganizations?: boolean
    excludeSearchableOrganizationId?: string
  }

  // 作废在途响应，保留当前列表和已缓存的结果。
  function cancelSearchableOrganizationRequest() {
    searchableOrganizationsRequestSequence += 1
  }

  function invalidateSearchableOrganizations(organizationId?: string) {
    cancelSearchableOrganizationRequest()
    searchableOrganizationCache.clear()
    if (organizationId) {
      searchableOrganizations.value = searchableOrganizations.value.filter(
        organization => organization.id !== organizationId
      )
    }
  }

  function invalidateOrganizationData(options: InvalidateOrganizationDataOptions) {
    if (options.organizations) {
      organizationsRequest.invalidate()
    }
    if (options.sharedKnowledgeBases) {
      sharedKnowledgeBasesRequest.invalidate()
    }
    if (options.sharedAgents) {
      sharedAgentsRequest.invalidate()
      sharedAgentsLoaded.value = false
      sharedAgentsLoadedLocale = ''
      sharedAgentsInflightLocale = ''
    }
    if (options.searchableOrganizations) {
      invalidateSearchableOrganizations(options.excludeSearchableOrganizationId)
    }
  }

  async function fetchSearchableOrganizations(
    query: string,
    options?: { force?: boolean; limit?: number }
  ) {
    const normalizedQuery = query.trim()
    const requestSequence = ++searchableOrganizationsRequestSequence
    const cached = searchableOrganizationCache.get(normalizedQuery)
    if (
      !options?.force &&
      cached &&
      Date.now() - cached.loadedAt < SEARCHABLE_ORGANIZATION_TTL_MS
    ) {
      searchableOrganizations.value = cached.data
      return cached.data
    }

    const response = await searchSearchableOrganizations(normalizedQuery, options?.limit ?? 20)
    const page = response.success ? response.data : undefined
    const data = page ? page.data.filter(organization => !organization.is_already_member) : []
    if (requestSequence === searchableOrganizationsRequestSequence) {
      if (page) {
        searchableOrganizationCache.set(normalizedQuery, { data, loadedAt: Date.now() })
      }
      searchableOrganizations.value = data
    }
    return data
  }

  function clearSearchableOrganizations() {
    cancelSearchableOrganizationRequest()
    searchableOrganizations.value = []
  }

  async function joinById(
    organizationId: string,
    message?: string,
    role?: 'admin' | 'editor' | 'viewer',
    options?: { requiresApproval?: boolean }
  ) {
    const response = await joinOrganizationByIdApi(organizationId, message, role)
    if (response.success) {
      invalidateOrganizationData({
        searchableOrganizations: true,
        excludeSearchableOrganizationId: organizationId
      })
      if (!options?.requiresApproval && response.data) {
        upsertOrganization(response.data)
        void fetchOrganizations({ force: true })
      }
    }
    return response
  }

  async function shareKnowledgeBase(
    knowledgeBaseId: string,
    request: ShareKnowledgeBaseRequest
  ): Promise<ApiResponse<KnowledgeBaseShare>> {
    const response = await shareKnowledgeBaseApi(knowledgeBaseId, request)
    if (response.success) {
      adjustOrganizationResourceCount(request.organization_id, 'knowledge_bases', 1)
      invalidateOrganizationData({ sharedKnowledgeBases: true })
      void Promise.all([
        fetchOrganizations({ force: true }),
        fetchSharedKnowledgeBases({ force: true })
      ])
    }
    return response
  }

  async function unshareKnowledgeBase(
    knowledgeBaseId: string,
    shareId: string,
    organizationId: string
  ): Promise<ApiResponse<void>> {
    const response = await removeShareApi(knowledgeBaseId, shareId)
    if (response.success) {
      adjustOrganizationResourceCount(organizationId, 'knowledge_bases', -1)
      invalidateOrganizationData({ sharedKnowledgeBases: true })
      void Promise.all([
        fetchOrganizations({ force: true }),
        fetchSharedKnowledgeBases({ force: true })
      ])
    }
    return response
  }

  async function changeKnowledgeBaseSharePermission(
    knowledgeBaseId: string,
    shareId: string,
    request: UpdateSharePermissionRequest
  ): Promise<ApiResponse<void>> {
    const response = await updateSharePermissionApi(knowledgeBaseId, shareId, request)
    if (response.success) {
      invalidateOrganizationData({ sharedKnowledgeBases: true })
      void fetchSharedKnowledgeBases({ force: true })
    }
    return response
  }

  async function shareAgent(
    agentId: string,
    request: ShareKnowledgeBaseRequest
  ): Promise<ApiResponse<AgentShareResponse>> {
    const response = await shareAgentApi(agentId, request)
    if (response.success) {
      adjustOrganizationResourceCount(request.organization_id, 'agents', 1)
      invalidateOrganizationData({ sharedAgents: true, sharedKnowledgeBases: true })
      void Promise.all([
        fetchOrganizations({ force: true }),
        fetchSharedAgents({ force: true }),
        fetchSharedKnowledgeBases({ force: true })
      ])
    }
    return response
  }

  async function unshareAgent(
    agentId: string,
    shareId: string,
    organizationId: string
  ): Promise<ApiResponse<void>> {
    const response = await removeAgentShareApi(agentId, shareId)
    if (response.success) {
      adjustOrganizationResourceCount(organizationId, 'agents', -1)
      invalidateOrganizationData({ sharedAgents: true, sharedKnowledgeBases: true })
      void Promise.all([
        fetchOrganizations({ force: true }),
        fetchSharedAgents({ force: true }),
        fetchSharedKnowledgeBases({ force: true })
      ])
    }
    return response
  }

  async function inviteOrganizationMember(
    organizationId: string,
    request: InviteMemberRequest
  ): Promise<ApiResponse<void>> {
    const response = await inviteMemberApi(organizationId, request)
    if (response.success) {
      const organization = organizations.value.find(org => org.id === organizationId)
      patchOrganization(organizationId, {
        member_count: (organization?.member_count ?? 0) + 1
      })
      void fetchOrganizations({ force: true })
    }
    return response
  }

  async function reviewOrganizationJoinRequest(
    organizationId: string,
    requestId: string,
    request: ReviewJoinRequestRequest,
    options?: { requestType?: 'join' | 'upgrade' }
  ): Promise<ApiResponse<void>> {
    const response = await reviewJoinRequestApi(organizationId, requestId, request)
    if (response.success) {
      const organization = organizations.value.find(org => org.id === organizationId)
      patchOrganization(organizationId, {
        member_count:
          (organization?.member_count ?? 0) +
          reviewMemberCountDelta(request.approved, options?.requestType),
        pending_join_request_count: Math.max(
          0,
          (organization?.pending_join_request_count ?? 0) - 1
        )
      })
      void fetchOrganizations({ force: true })
    }
    return response
  }

  async function requestOrganizationRoleUpgrade(
    organizationId: string,
    request: RequestRoleUpgradeRequest
  ) {
    const response = await requestRoleUpgradeApi(organizationId, request)
    if (response.success) {
      patchOrganization(organizationId, { has_pending_upgrade: true })
      void fetchOrganizations({ force: true })
    }
    return response
  }

  /**
   * Set current organization for detail view
   */
  function setCurrentOrganization(org: Organization | null) {
    if (org) {
      mergeOrganizationDetail(org)
      void fetchOrganizations({ force: true })
    } else {
      currentOrganization.value = null
    }
  }

  function clearCurrentOrganizationContext() {
    currentOrganization.value = null
    currentMembers.value = []
  }

  /**
   * Get user's permission for a specific knowledge base
   * Returns 'owner' if user owns the KB, or the share permission ('admin' | 'editor' | 'viewer'), or null if no access
   */
  function getKBPermission(kbId: string): 'owner' | 'admin' | 'editor' | 'viewer' | null {
    const shared = sharedKnowledgeBases.value.find(
      s => s.knowledge_base?.id === kbId
    )
    return shared?.permission || null
  }

  /**
   * Check if user can edit a knowledge base (owner, admin, or editor)
   */
  function canEditKB(kbId: string, isOwner: boolean): boolean {
    if (isOwner) return true
    const permission = getKBPermission(kbId)
    return permission === 'admin' || permission === 'editor'
  }

  /**
   * Check if user can delete/manage a knowledge base (owner or admin only)
   */
  function canManageKB(kbId: string, isOwner: boolean): boolean {
    if (isOwner) return true
    const permission = getKBPermission(kbId)
    return permission === 'admin'
  }

  /**
   * Clear all state
   */
  function clearState() {
    organizations.value = []
    currentOrganization.value = null
    currentMembers.value = []
    sharedKnowledgeBases.value = []
    sharedAgents.value = []
    sharedAgentsLoaded.value = false
    clearSearchableOrganizations()
    resourceCounts.value = null
    previewData.value = null
    error.value = null
    sharedAgentsLoadedLocale = ''
    sharedAgentsInflightLocale = ''
    searchableOrganizationCache.clear()
    organizationsRequest.invalidate()
    sharedKnowledgeBasesRequest.invalidate()
    sharedAgentsRequest.invalidate()
  }

  return {
    // State
    organizations,
    currentOrganization,
    currentMembers,
    sharedKnowledgeBases,
    sharedAgents,
    sharedAgentsLoaded,
    searchableOrganizations,
    resourceCounts,
    previewData,
    loading,
    error,

    // Computed
    myOrganizations,
    ownedOrganizations,
    joinedOrganizations,
    totalPendingJoinRequestCount,

    // Actions
    fetchOrganizations,
    create,
    updateOrganization,
    update,
    remove,
    preview,
    join,
    leave,
    refreshInviteCode,
    fetchMembers,
    changeMemberRole,
    kickMember,
    fetchSharedKnowledgeBases,
    fetchSharedAgents,
    fetchSearchableOrganizations,
    cancelSearchableOrganizationRequest,
    clearSearchableOrganizations,
    invalidateOrganizationData,
    joinById,
    shareKnowledgeBase,
    unshareKnowledgeBase,
    changeKnowledgeBaseSharePermission,
    shareAgent,
    unshareAgent,
    inviteOrganizationMember,
    reviewOrganizationJoinRequest,
    requestOrganizationRoleUpgrade,
    setCurrentOrganization,
    clearCurrentOrganizationContext,
    getKBPermission,
    canEditKB,
    canManageKB,
    clearState
  }
})
