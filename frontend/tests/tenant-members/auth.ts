import { reactive } from 'vue'

export const fixtureAuth = reactive<{
  user: { id: string; username?: string; email?: string } | null
  currentTenantId: number
  currentTenantRole: string
  canAccessAllTenants: boolean
  autoAcceptInvitation: boolean
}>({
  user: null,
  currentTenantId: 1,
  currentTenantRole: '',
  canAccessAllTenants: false,
  autoAcceptInvitation: false,
})

export function useAuthStore() {
  return fixtureAuth
}
