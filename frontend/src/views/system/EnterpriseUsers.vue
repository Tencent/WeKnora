<template>
  <section aria-label="企业用户档案" class="enterprise-users">
    <h3>企业用户档案</h3>
    <p>真实姓名取 XM，公司姓名取 RJXM。组织、岗位编码含义待 SID 确认。空白档案将在下次 OA 登录时补齐。</p>
    <form @submit.prevent="offset = 0; load()">
      <label>查询姓名、工号、部门或登录账号 <input v-model="search" maxlength="256" /></label>
      <button :disabled="loading" type="submit">查询</button>
    </form>
    <p v-if="error" role="alert">{{ error }}</p>
    <div class="enterprise-users__scroll" :aria-busy="loading">
      <table>
        <thead><tr><th>真实姓名</th><th>公司姓名</th><th>登录账号</th><th>员工工号</th><th>企业邮箱</th><th>所属部门 / SID 原值</th><th>岗位原始编码</th><th>最后同步时间</th></tr></thead>
        <tbody><tr v-for="user in users" :key="user.user_id">
          <td>{{ user.real_name || '—' }}</td><td>{{ user.rj_name || '—' }}</td>
          <td>{{ user.username }}</td><td>{{ user.employee_no || '—' }}</td><td>{{ user.email }}</td>
          <td>{{ user.org_unit_name || [user.org_unit_id, user.org_unit_code].filter(Boolean).join(' / ') || '—' }}</td>
          <td>{{ user.position_code || '—' }}</td><td>{{ syncedTime(user.last_synced_at) }}</td>
        </tr><tr v-if="!loading && !users.length"><td colspan="8">暂无匹配用户</td></tr></tbody>
      </table>
    </div>
    <p>共 {{ total }} 人 <button :disabled="loading || offset === 0" @click="offset -= 25; load()">上一页</button>
      <button :disabled="loading || offset + 25 >= total" @click="offset += 25; load()">下一页</button></p>
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { get } from '@/utils/request'
interface EnterpriseUser {
  user_id: string; username: string; email: string; employee_no: string
  real_name: string; xm_name: string; rj_name: string
  org_unit_id: string; org_unit_code: string; org_unit_name: string
  position_code: string; last_synced_at?: string
}
const search = ref(''), offset = ref(0), total = ref(0), loading = ref(false), error = ref('')
const users = ref<EnterpriseUser[]>([])
function syncedTime(value?: string) {
  return value && !value.startsWith('0001-') ? new Date(value).toLocaleString() : '尚未同步'
}
async function load() {
  loading.value = true; error.value = ''
  try {
    const query = new URLSearchParams({ search: search.value, offset: String(offset.value), limit: '25' })
    const result = await get(`/api/v1/system/admin/enterprise-users?${query}`) as unknown as { users: EnterpriseUser[]; total: number }
    users.value = result.users; total.value = result.total
  } catch { users.value = []; error.value = '企业用户档案加载失败，请重试。' }
  finally { loading.value = false }
}
onMounted(load)
</script>

<style scoped>
.enterprise-users { margin-block: 24px; }
.enterprise-users__scroll { overflow-x: auto; }
table { border-collapse: collapse; width: 100%; }
th, td { padding: 10px; text-align: left; border-bottom: 1px solid var(--td-component-border); white-space: nowrap; }
input, button { margin: 6px; padding: 6px; }
</style>
