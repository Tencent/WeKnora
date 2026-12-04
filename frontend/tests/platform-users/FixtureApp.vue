<template>
  <main style="max-width:1200px;margin:32px auto;font-family:sans-serif">
    <h1>Platform user management integration</h1>
    <form v-if="!authenticated" @submit.prevent="login">
      <label>Email<input v-model="email" aria-label="Email"></label>
      <label>Password<input v-model="password" type="password" aria-label="Password"></label>
      <button>Sign in</button><p>{{ error }}</p>
    </form>
    <template v-else>
      <div id="system-users-actions"></div><div id="system-users-toolbar"></div>
      <UserManagement :active="true" />
    </template>
  </main>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import UserManagement from '../../src/views/system/UserManagement.vue'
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
