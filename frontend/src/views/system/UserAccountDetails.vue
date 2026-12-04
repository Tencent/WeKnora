<template>
  <t-dialog :visible="visible" header="账号详情" width="min(680px, calc(100vw - 48px))" :z-index="3100" :footer="false" @update:visible="emit('update:visible', $event)">
    <section class="platform-user-panel account-details">
      <t-loading v-if="loading" text="正在读取账号状态…" />
      <t-alert v-else-if="error" theme="error" :message="error" />
      <template v-else-if="details">
        <t-descriptions :column="1" layout="horizontal" size="medium">
          <t-descriptions-item label="个人 MCP Key">{{ details.mcp_key_count }} 个 <span class="platform-user-muted">· {{ details.active_mcp_key_count }} 个未撤销且未过期</span></t-descriptions-item>
          <t-descriptions-item label="最近 MCP 使用">{{ format(details.last_mcp_used_at) }}</t-descriptions-item>
          <t-descriptions-item label="最近 OA 登录">{{ format(details.last_oa_login_at) }}</t-descriptions-item>
        </t-descriptions>
        <p class="platform-user-hint account-details__hint">账号停用后，个人 MCP 访问同时失效。</p>
        <h4 class="account-details__heading">所属空间</h4>
        <div class="platform-user-table"><t-table row-key="tenant_id" :data="details.memberships" :columns="columns" size="small" empty="暂无有效空间成员关系">
          <template #role="{ row }"><t-tag variant="light">{{ roleLabel(row.role) }}</t-tag></template>
        </t-table></div>
      </template>
      <div class="platform-user-footer"><t-button variant="outline" @click="emit('update:visible', false)">关闭</t-button></div>
    </section>
  </t-dialog>
</template>
<script setup lang="ts">
import { ref, watch } from 'vue'
import { get } from '@/utils/request'
const props = defineProps<{ visible: boolean; userId: string }>()
const emit = defineEmits<{ 'update:visible': [boolean] }>()
type Details = { mcp_key_count: number; active_mcp_key_count: number; last_mcp_used_at?: string; last_oa_login_at?: string; memberships: { tenant_id: number; tenant_name: string; role: string }[] }
const details = ref<Details | null>(null), loading = ref(false), error = ref('')
let sequence = 0
const columns = [{ colKey: 'tenant_name', title: '空间名称' }, { colKey: 'tenant_id', title: '空间 ID', width: 110 }, { colKey: 'role', title: '角色', width: 130 }]
function roleLabel(role: string) { return ({ owner: '所有者', admin: '管理员', contributor: '贡献者', viewer: '只读成员' } as Record<string, string>)[role] || role }
function format(value?: string) { return value ? new Date(value).toLocaleString() : '暂无记录' }
watch(() => [props.visible, props.userId], async () => {
  const request = ++sequence
  details.value = null; error.value = ''
  if (!props.visible || !props.userId) return
  loading.value = true
  try {
    const response = await get(`/api/v1/system/admin/users/${encodeURIComponent(props.userId)}/details`)
    if (request === sequence) details.value = response as unknown as Details
  } catch { if (request === sequence) error.value = '账号详情读取失败，请重试。' }
  finally { if (request === sequence) loading.value = false }
}, { immediate: true })
</script>
<style scoped lang="less">
@import './platformUserPanels.less';
.account-details__hint { margin-top: 16px; }
.account-details__heading { margin: 24px 0 12px; font-size: var(--app-text-base); font-weight: 500; }
</style>
