<template>
  <t-dialog :visible="visible" header="用户空间与 MCP 状态" :footer="false" @update:visible="emit('update:visible', $event)">
    <p v-if="loading">正在读取账号状态…</p>
    <p v-else-if="error" role="alert">{{ error }}</p>
    <template v-else-if="details">
      <dl><dt>个人 MCP Key</dt><dd>共 {{ details.mcp_key_count }} 个，其中未撤销且未过期 {{ details.active_mcp_key_count }} 个</dd>
        <dt>最近 MCP 使用</dt><dd>{{ format(details.last_mcp_used_at) }}</dd>
        <dt>最近 OA 登录</dt><dd>{{ format(details.last_oa_login_at) }}</dd></dl>
      <p>账号停用时，即使 Key 未撤销也不能访问。此处不展示 Key 明文。</p>
      <h4>当前有效空间成员关系</h4>
      <ul><li v-for="space in details.memberships" :key="space.tenant_id">{{ space.tenant_name }}（{{ space.tenant_id }}） · {{ space.role }}</li></ul>
      <p v-if="!details.memberships.length">暂无有效空间成员关系</p>
    </template>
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
