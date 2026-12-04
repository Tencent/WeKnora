import { reactive } from 'vue'
export const fixtureAuth = reactive({ currentUserId: '' })
export function useAuthStore() { return fixtureAuth }
