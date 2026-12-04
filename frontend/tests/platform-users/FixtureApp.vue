<template>
  <main class="platform-fixture">
    <h1>平台用户管理</h1>
    <form v-if="!authenticated" @submit.prevent="login">
      <label>Email<input v-model="email" aria-label="Email"></label>
      <label>Password<input v-model="password" type="password" aria-label="Password"></label>
      <button>Sign in</button><p>{{ error }}</p>
    </form>
    <template v-else>
      <div class="platform-fixture__toolbar"><div id="system-users-toolbar"></div><div id="system-users-actions"></div></div>
      <UserManagement :active="true" />
      <EnterpriseUsers />
    </template>
  </main>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import UserManagement from '../../src/views/system/UserManagement.vue'
import EnterpriseUsers from '../../src/views/system/EnterpriseUsers.vue'
import { fixtureAuth } from './auth'
import { post, setFixtureToken } from './request'
const email = ref('admin@example.test'), password = ref(''), authenticated = ref(false), error = ref('')
async function login() {
  try {
    const response = await post('/api/v1/auth/login', { email: email.value, password: password.value })
    setFixtureToken(response.token); fixtureAuth.currentUserId = response.user.id; authenticated.value = true
  } catch { error.value = 'Login failed' }
}
</script>
<style scoped>
.platform-fixture { max-width: 1200px; margin: 40px auto; padding: 0 24px; font-family: var(--app-font-family); }
h1 { margin: 0 0 24px; font-size: var(--app-text-xl); font-weight: 600; color: var(--td-text-color-primary); }
.platform-fixture__toolbar { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 16px; margin-bottom: 16px; }
#system-users-actions { display: flex; gap: 8px; align-items: center; }
</style>
<style>
html, body, #app { margin: 0; min-height: 100%; font-size: 14px; font-family: var(--app-font-family); background: var(--td-bg-color-page); color: var(--td-text-color-primary); -webkit-font-smoothing: antialiased; }
</style>
