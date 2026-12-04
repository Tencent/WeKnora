<template>
  <Teleport to="#system-users-actions">
    <t-button variant="text" size="small" class="platform-user-trigger" @click="open">
      <template #icon><t-icon name="user-circle" size="16px" /></template>企业档案
    </t-button>
  </Teleport>
  <t-dialog v-model:visible="visible" header="企业用户档案" width="min(1100px, calc(100vw - 48px))" :z-index="3100" :footer="false">
    <section aria-label="企业用户档案" class="enterprise-users platform-user-panel">
      <p class="platform-user-hint">姓名、组织和岗位随 OA 登录同步。尚无档案的历史账号将在下次登录时补齐。</p>
      <form class="enterprise-users__search" @submit.prevent="offset = 0; load()">
        <t-input v-model="search" maxlength="256" clearable placeholder="搜索姓名、工号、部门或账号" aria-label="查询企业用户档案">
          <template #prefix-icon><t-icon name="search" /></template>
        </t-input>
        <t-button variant="outline" :loading="loading" type="submit">查询</t-button>
      </form>
      <t-alert v-if="error" theme="error" :message="error" />
      <div class="platform-user-table enterprise-users__table">
        <t-table row-key="user_id" :data="users" :columns="columns" :loading="loading" size="medium" hover empty="暂无匹配用户">
          <template #name="{ row }"><div class="enterprise-users__identity"><span>{{ row.real_name || '—' }}</span><span class="platform-user-muted">公司姓名：{{ row.rj_name || '—' }}</span></div></template>
          <template #account="{ row }"><div class="enterprise-users__identity"><span>{{ row.username }}</span><span class="platform-user-muted">{{ row.email }}</span></div></template>
          <template #organization="{ row }"><span>{{ row.org_unit_name || [row.org_unit_id, row.org_unit_code].filter(Boolean).join(' / ') || '—' }}</span></template>
          <template #position_code="{ row }">{{ row.position_code || '—' }}</template>
          <template #last_synced_at="{ row }"><span class="platform-user-muted">{{ syncedTime(row.last_synced_at) }}</span></template>
        </t-table>
      </div>
      <div class="platform-user-footer">
        <span class="platform-user-muted">共 {{ total }} 人 · 组织、岗位原始编码含义待确认</span>
        <t-button variant="text" shape="square" :disabled="loading || offset === 0" aria-label="上一页" @click="offset -= 25; load()"><t-icon name="chevron-left" /></t-button>
        <span>{{ Math.floor(offset / 25) + 1 }}</span>
        <t-button variant="text" shape="square" :disabled="loading || offset + 25 >= total" aria-label="下一页" @click="offset += 25; load()"><t-icon name="chevron-right" /></t-button>
        <t-button variant="outline" @click="visible = false">关闭</t-button>
      </div>
    </section>
  </t-dialog>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { get } from '@/utils/request'
interface EnterpriseUser {
  user_id: string; username: string; email: string; employee_no: string
  real_name: string; xm_name: string; rj_name: string
  org_unit_id: string; org_unit_code: string; org_unit_name: string
  position_code: string; last_synced_at?: string
}
const search = ref(''), offset = ref(0), total = ref(0), loading = ref(false), error = ref('')
const users = ref<EnterpriseUser[]>([])
const visible = ref(false)
const columns = [
  { colKey: 'name', title: '姓名', width: 160 }, { colKey: 'account', title: '登录账号 / 企业邮箱', width: 230 },
  { colKey: 'employee_no', title: '员工工号', width: 120 }, { colKey: 'organization', title: '所属组织', width: 170 },
  { colKey: 'position_code', title: '岗位', width: 130 }, { colKey: 'last_synced_at', title: '最后同步', width: 180 },
]
let sequence = 0
function open() { visible.value = true; void load() }
function syncedTime(value?: string) {
  return value && !value.startsWith('0001-') ? new Date(value).toLocaleString() : '尚未同步'
}
async function load() {
  const current = ++sequence
  loading.value = true; error.value = ''
  try {
    const query = new URLSearchParams({ search: search.value, offset: String(offset.value), limit: '25' })
    const result = await get(`/api/v1/system/admin/enterprise-users?${query}`) as unknown as { users: EnterpriseUser[]; total: number }
    if (current === sequence) { users.value = result.users; total.value = result.total }
  } catch { if (current === sequence) { users.value = []; error.value = '企业用户档案加载失败，请重试。' } }
  finally { if (current === sequence) loading.value = false }
}
onBeforeUnmount(() => { sequence++ })
</script>

<style scoped lang="less">
@import './platformUserPanels.less';
.enterprise-users__search { display: flex; gap: 8px; max-width: 480px; margin-bottom: 20px; }
.enterprise-users__table { max-height: 60vh; overflow: auto; }
.enterprise-users__identity { display: flex; flex-direction: column; gap: 4px; }
</style>
