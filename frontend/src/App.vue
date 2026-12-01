<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { MessagePlugin, NotifyPlugin } from 'tdesign-vue-next'
import ProtectedResourcePreview from '@/components/ProtectedResourcePreview.vue'
import ManualKnowledgeEditor from '@/components/manual-knowledge-editor.vue'
import UploadConfirmHost from '@/components/UploadConfirmHost.vue'
import UploadTasksPanel from '@/components/upload-tasks/UploadTasksPanel.vue'
import { useAuthStore } from '@/stores/auth'
import { useNotificationsStore } from '@/stores/notifications'
import { useSettingsStore } from '@/stores/settings'
import { getCurrentUser, userInfoFromApi } from '@/api/auth'
import { consumePendingTenantSwitchToast } from '@/utils/tenantSwitch'
import { useRoleLabel } from '@/composables/useRoleLabel'
import { notifyLoginSuccess } from '@/utils/loginNotify'
import { renderWorkspaceNotifyContent } from '@/utils/workspaceNotifyContent'
import {
  LITE_LAST_PATH_KEY,
  clearAuthReturnTarget,
  consumeAuthReturnTarget,
  resolvePostAuthLanding,
} from '@/utils/authRedirect'

// TDesign locale configs
import enUSConfig from 'tdesign-vue-next/esm/locale/en_US'
import zhCNConfig from 'tdesign-vue-next/esm/locale/zh_CN'
import koKRConfig from 'tdesign-vue-next/esm/locale/ko_KR'
import jaJPConfig from 'tdesign-vue-next/esm/locale/ja_JP'
import ruRUConfig from 'tdesign-vue-next/esm/locale/ru_RU'

const { locale, t, tm } = useI18n()
const { formatRole, roleIcon } = useRoleLabel()
const router = useRouter()
const authStore = useAuthStore()
const notificationsStore = useNotificationsStore()
const settingsStore = useSettingsStore()

const tdLocaleMap: Record<string, object> = {
  'en-US': enUSConfig,
  'zh-CN': zhCNConfig,
  'ko-KR': koKRConfig,
  'ja-JP': jaJPConfig,
  'ru-RU': ruRUConfig,
}

const tdGlobalConfig = computed(() => tdLocaleMap[locale.value] || enUSConfig)

const clearOIDCCallbackState = (path = '/') => {
  window.history.replaceState({}, document.title, path)
}

const syncOIDCUserContext = async () => {
  const currentUserResponse = await getCurrentUser()
  if (!currentUserResponse.success || !currentUserResponse.data?.user) {
    throw new Error(currentUserResponse.message || 'Failed to get user information')
  }

  const { user, tenant, memberships, capabilities } = currentUserResponse.data
  authStore.setUser(userInfoFromApi(user, tenant?.id))
  if (tenant) {
    authStore.setTenant({
      id: String(tenant.id) || '',
      name: tenant.name || '',
      owner_id: tenant.owner_id || user.id || '',
      description: tenant.description,
      status: tenant.status,
      business: tenant.business,
      storage_quota: tenant.storage_quota,
      storage_used: tenant.storage_used,
      created_at: tenant.created_at || new Date().toISOString(),
      updated_at: tenant.updated_at || new Date().toISOString()
    })
  } else {
    authStore.setTenant(null)
  }
  // Refresh memberships so currentTenantRole reflects any role change
  // since the last login (e.g. an Owner demoted us to Viewer in a
  // peer tenant). Without this, memberships stay frozen at the
  // login-time snapshot and the UI silently lies about our authority.
  if (Array.isArray(memberships)) {
    authStore.setMemberships(memberships)
  }
  if (typeof capabilities?.can_create_tenant === 'boolean') {
    authStore.setCanCreateTenant(capabilities.can_create_tenant)
  }
  // Same active-vs-home reconciliation as Login.vue: if the OIDC login
  // landed us in a non-home tenant (because the backend honoured a
  // remembered last-active-tenant preference) make sure X-Tenant-ID
  // override is set; otherwise drop any stale override.
  const activeIdNum = tenant?.id != null ? Number(tenant.id) : NaN
  const homeIdNum = user.tenant_id != null ? Number(user.tenant_id) : NaN
  if (Number.isFinite(activeIdNum) && Number.isFinite(homeIdNum) && activeIdNum !== homeIdNum) {
    authStore.setSelectedTenant(activeIdNum, tenant?.name || null)
  } else {
    authStore.setSelectedTenant(null, null)
  }
}

const persistOIDCLoginResponse = async (response: any) => {
  if (!response.token) {
    throw new Error(response.message || 'OIDC login failed')
  }

  authStore.setToken(response.token)
  authStore.setRefreshToken(response.refresh_token || '')

  await syncOIDCUserContext()

  // OIDC 跳转前暂存的邀请 token：拿到会话后兑换并进入对应空间。
  const pendingInviteToken = sessionStorage.getItem('weknora_pending_invite_token')
  if (pendingInviteToken) {
    clearAuthReturnTarget()
    sessionStorage.removeItem('weknora_pending_invite_token')
    const result = await authStore.acceptInvitationByTokenAndRefresh(pendingInviteToken)
    await nextTick()
    if (result.ok) MessagePlugin.success(t('inviteRegister.joined'))
    else MessagePlugin.warning(t('inviteRegister.invalidBody'))
    // 会话已有效，无论 token 是否兑换成功都进入应用。
    router.replace('/platform/knowledge-bases')
    return
  }

  await nextTick()
  router.replace(resolvePostAuthLanding({
    storedTarget: consumeAuthReturnTarget(),
    liteMode: authStore.isLiteMode,
    liteRecentTarget: sessionStorage.getItem(LITE_LAST_PATH_KEY),
  }))
}

const handleGlobalOIDCCallback = async () => {
  const hash = window.location.hash.startsWith('#') ? window.location.hash.slice(1) : ''
  if (!hash) return

  const params = new URLSearchParams(hash)
  const oidcError = params.get('oidc_error')
  const oidcComplete = params.get('oidc_complete')

  if (!oidcError && !oidcComplete) return

  if (oidcError) {
    clearOIDCCallbackState('/login')
    await router.replace('/login')
    const messages: Record<string, [string, string]> = {
	  identity_contract_pending: ['OIDC protocol verification completed. Employee identity approval is still required; no local login was created.', 'OIDC 协议验证已完成，员工身份契约与审核尚待确认，未创建本地登录会话。'],
      enrollment_required: ['We could not connect your existing account automatically. Contact an administrator to verify it.', '暂时无法自动关联原账号，请联系管理员核实。'],
      identity_conflict: ['This SID identity conflicts with an existing binding. Contact an administrator.', '企业身份与现有绑定冲突，请联系管理员。'],
      account_disabled: ['This employee or KnowHub account is disabled.', '员工身份或知汇账号已停用。'],
      identity_fields_missing: ['SID did not supply the required employee or session identity. Contact an administrator.', 'SID 未提供必需的工号或会话信息，请联系管理员。'],
      invalid_state: ['The login request expired. Please sign in again.', '登录请求已失效，请重新登录。'],
      provider_error: ['SID login was cancelled or is currently unavailable.', 'SID 登录已取消或暂时不可用。'],
    }
    const message = messages[oidcError]
    MessagePlugin.error(message ? message[locale.value === 'zh-CN' ? 1 : 0] : t('auth.oidcLoginFailed'))
    return
  }

  try {
    if (!oidcComplete) {
      clearOIDCCallbackState('/login')
      await router.replace('/login')
      MessagePlugin.error('OIDC login failed')
      return
    }

    const result = await fetch('/api/v1/auth/oidc/result', {
      method: 'POST', credentials: 'same-origin',
      headers: { 'X-KnowHub-OIDC-Result': '1' },
    })
    if (!result.ok) throw new Error('OIDC login expired; please sign in again')
    const response = await result.json()
    if (response.success) {
      clearOIDCCallbackState('/')
      await persistOIDCLoginResponse(response)
      notifyLoginSuccess(response, t, tm, formatRole, roleIcon)
      return
    }

    clearOIDCCallbackState('/login')
    await router.replace('/login')
    MessagePlugin.error(response.message || 'OIDC login failed')
  } catch (error: any) {
    console.error('Global OIDC callback handling failed:', error)
    authStore.logout()
    clearOIDCCallbackState('/login')
    await router.replace('/login')
    MessagePlugin.error(error.message || 'OIDC login failed')
  }
}

watch(() => authStore.user?.id, () => {
  notificationsStore.reset()
  if (authStore.isLoggedIn) void notificationsStore.refresh()
})

let updateCheckTimer: ReturnType<typeof setInterval> | null = null

// Pending invitations poll: fires once on mount (logged-in case) and
// then every 2 minutes. Light enough to keep the avatar-row badge
// near-live without slamming the API, and avoids the cost of a
// dedicated SSE/WebSocket connection. Stopped on logout via the
// computed below.
let invitationPollTimer: ReturnType<typeof setInterval> | null = null
const INVITATION_POLL_INTERVAL_MS = 2 * 60 * 1000

const startInvitationPolling = () => {
  if (invitationPollTimer || !authStore.isLoggedIn) return
  // Immediate fetch so the badge is correct before the first tick.
  authStore.fetchPendingInvitationCount()
  void notificationsStore.refresh()
  invitationPollTimer = setInterval(() => {
    if (!authStore.isLoggedIn) return
    authStore.fetchPendingInvitationCount()
    void notificationsStore.refresh()
  }, INVITATION_POLL_INTERVAL_MS)
}

const stopInvitationPolling = () => {
  if (invitationPollTimer) {
    clearInterval(invitationPollTimer)
    invitationPollTimer = null
  }
}

const refreshVisibleInbox = () => {
  if (authStore.isLoggedIn && document.visibilityState !== 'hidden') void notificationsStore.refresh()
}

// React to login/logout via the store's isLoggedIn computed. Watching
// here (rather than only on first mount) handles the OIDC callback
// flow where the user logs in well after App.vue has already mounted.
watch(
  () => authStore.isLoggedIn,
  (logged) => {
    if (logged) startInvitationPolling()
    else { stopInvitationPolling(); notificationsStore.reset() }
  },
  { immediate: true },
)

// 切换空间后会 hard reload；切换前 stash 的 toast 这里 consume 并弹出，
// 这样 toast 显示在新页面上，duration 才真正生效。
const showPendingTenantSwitchToast = () => {
  const pending = consumePendingTenantSwitchToast()
  if (!pending) return
  const templateKey = pending.role
    ? 'tenant.switchSuccessContentWithRole'
    : 'tenant.switchSuccessContent'
  // Use tm() not t() — vue-i18n v11's `t()` replaces unspecified named
  // placeholders with empty strings, which would strip {name}/{role}
  // before the chip renderer can split on them. tm() returns the raw
  // message verbatim.
  const rawTemplate = tm(templateKey)
  const template = typeof rawTemplate === 'string' ? rawTemplate : ''
  NotifyPlugin.success({
    title: t('tenant.switchSuccessTitle'),
    content: renderWorkspaceNotifyContent({
      template,
      name: pending.name,
      roleLabel: pending.role,
      roleEnum: pending.roleEnum,
      roleIconName: pending.roleEnum ? roleIcon(pending.roleEnum) : undefined,
    }),
    duration: 6000,
    closeBtn: true,
  })
}

onMounted(() => {
  window.addEventListener('focus', refreshVisibleInbox)
  document.addEventListener('visibilitychange', refreshVisibleInbox)
  handleGlobalOIDCCallback()
  showPendingTenantSwitchToast()

  // Auto check for updates on startup
  setTimeout(() => {
    if (settingsStore.isAutoCheckUpdateEnabled) {
      // @ts-ignore
      if (window.go && window.go.main && window.go.main.App && window.go.main.App.AutoCheckForUpdates) {
        // @ts-ignore
        window.go.main.App.AutoCheckForUpdates()
      }
    }
  }, 2000)

  // Periodically check for updates (every 4 hours)
  updateCheckTimer = setInterval(() => {
    if (settingsStore.isAutoCheckUpdateEnabled) {
      // @ts-ignore
      if (window.go && window.go.main && window.go.main.App && window.go.main.App.AutoCheckForUpdates) {
        // @ts-ignore
        window.go.main.App.AutoCheckForUpdates()
      }
    }
  }, 4 * 60 * 60 * 1000)
})

onUnmounted(() => {
  window.removeEventListener('focus', refreshVisibleInbox)
  document.removeEventListener('visibilitychange', refreshVisibleInbox)
  if (updateCheckTimer) {
    clearInterval(updateCheckTimer)
  }
  stopInvitationPolling()
})

</script>
<template>
  <t-config-provider :globalConfig="tdGlobalConfig">
    <div id="app">
      <RouterView />
      <ManualKnowledgeEditor />
      <ProtectedResourcePreview />
      <UploadConfirmHost />
      <UploadTasksPanel v-if="authStore.isLoggedIn" />
    </div>
  </t-config-provider>
</template>
<style>
html {
  /* 提示 UA 使用对应配色绘制滚动条等，减少主题切换时的额外重绘 */
  color-scheme: light dark;
}

body,
html,
#app {
  width: 100%;
  height: 100%;
  margin: 0;
  padding: 0;
  font-size: 14px;
  font-family: var(--app-font-family);
  -webkit-font-smoothing: antialiased;
  -moz-osx-font-smoothing: grayscale;
  background: var(--td-bg-color-page);
  color: var(--td-text-color-primary);
}

#app {
  /* 独立合成层，减轻 WebKit 全量重绘时整窗与内容的撕裂感（桌面 WebView 尤其明显） */
  isolation: isolate;
  transform: translateZ(0);
  backface-visibility: hidden;
}
</style>
