<template>
  <main class="invite-fixture">
    <header class="invite-fixture__header">
      <h1>空间成员管理全栈验收</h1>
      <div v-if="authenticated" class="invite-fixture__session">
        <span data-testid="session-user">{{ fixtureAuth.user?.email }} ({{ fixtureAuth.currentTenantRole || 'none' }})</span>
        <t-button size="small" variant="outline" data-testid="switch-account-btn" @click="logout">切换账号</t-button>
      </div>
    </header>

    <form v-if="!authenticated" class="invite-fixture__login" @submit.prevent="login">
      <label>Email <input v-model="email" data-testid="login-email" aria-label="Email"></label>
      <label>Password <input v-model="password" type="password" data-testid="login-password" aria-label="Password"></label>
      <button type="submit" data-testid="login-submit">Sign in</button>
      <p v-if="error" class="invite-fixture__error">{{ error }}</p>
    </form>

    <template v-else>
      <section v-if="canShowTenantMembers" class="invite-fixture__workspace">
        <TenantMembers :key="sessionEpoch" />
      </section>

      <section class="invite-fixture__inbox" data-testid="my-invitations-panel">
        <div class="invite-fixture__inbox-head">
          <h2>我的空间邀请（/me/invitations）</h2>
          <t-button size="small" variant="outline" data-testid="refresh-my-invites" @click="loadMyInvitations">刷新</t-button>
        </div>
        <div v-if="!myInvitations.length" class="invite-fixture__empty" data-testid="my-invites-empty">暂无待处理邀请</div>
        <ul v-else class="invite-fixture__list">
          <li v-for="inv in myInvitations" :key="inv.id" class="invite-fixture__item" :data-testid="`my-inv-${inv.id}`">
            <span>{{ inv.tenant_name || `空间 #${inv.tenant_id}` }} — 角色：{{ inv.role }}（{{ inv.status }}）</span>
            <t-button
              v-if="inv.status === 'pending'"
              size="small"
              theme="primary"
              :data-testid="`accept-inv-${inv.id}`"
              @click="onAccept(inv.id)"
            >
              接受邀请
            </t-button>
          </li>
        </ul>
      </section>
    </template>
  </main>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import TenantMembers from '../../src/views/settings/TenantMembers.vue'
import { listMyInvitations, acceptInvitation, type TenantInvitation } from '../../src/api/tenant/invitations'
import { fixtureAuth } from './auth'
import { get, post, setFixtureSession } from './request'

const email = ref('owner@corp.test')
const password = ref('')
const authenticated = ref(false)
const error = ref('')
const sessionEpoch = ref(0)
const myInvitations = ref<TenantInvitation[]>([])

const activeToken = ref('')
const canShowTenantMembers = computed(() => Boolean(fixtureAuth.currentTenantRole))

async function hydrateSession(token: string) {
  activeToken.value = token
  setFixtureSession(token, null)
  const me = await get('/api/v1/auth/me')
  const data = me?.data || {}
  const memberships = Array.isArray(data.memberships) ? data.memberships : []
  const t1 = memberships.find((m: any) => Number(m.tenant_id) === 1)
  fixtureAuth.user = data.user || null
  fixtureAuth.currentTenantId = t1 ? 1 : Number(data.tenant?.id || 0)
  fixtureAuth.currentTenantRole = t1 ? String(t1.role || '') : ''
  fixtureAuth.canAccessAllTenants = Boolean(data.user?.can_access_all_tenants)
  fixtureAuth.autoAcceptInvitation = Boolean(data.capabilities?.auto_accept_invitation)
  setFixtureSession(token, t1 ? 1 : null)
}

async function loadMyInvitations() {
  const resp = await listMyInvitations()
  myInvitations.value = resp?.data?.invitations || []
}

async function onAccept(invId: number) {
  await acceptInvitation(invId)
  await loadMyInvitations()
  await hydrateSession(activeToken.value)
  sessionEpoch.value += 1
}

async function login() {
  error.value = ''
  try {
    const response = await post('/api/v1/auth/login', { email: email.value, password: password.value })
    await hydrateSession(response.token)
    await loadMyInvitations()
    sessionEpoch.value += 1
    authenticated.value = true
  } catch (e: any) {
    error.value = e?.message || 'Login failed'
  }
}

function logout() {
  setFixtureSession('', 1)
  fixtureAuth.user = null
  fixtureAuth.currentTenantRole = ''
  myInvitations.value = []
  authenticated.value = false
}
</script>

<style scoped>
.invite-fixture {
  max-width: 1120px;
  margin: 24px auto;
  padding: 0 20px 48px;
  font-family: var(--app-font-family);
}
.invite-fixture__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
}
.invite-fixture__session {
  display: flex;
  align-items: center;
  gap: 10px;
}
.invite-fixture__login {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
}
.invite-fixture__workspace {
  margin-bottom: 24px;
}
.invite-fixture__inbox {
  border: 1px solid var(--td-component-stroke);
  border-radius: 8px;
  padding: 16px;
  background: var(--td-bg-color-container);
}
.invite-fixture__inbox-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}
.invite-fixture__list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.invite-fixture__item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.invite-fixture__error {
  color: var(--td-error-color);
}
</style>

<style>
html, body, #app {
  margin: 0;
  min-height: 100%;
  font-size: 14px;
  font-family: var(--app-font-family);
  background: var(--td-bg-color-page);
  color: var(--td-text-color-primary);
  -webkit-font-smoothing: antialiased;
}
</style>
