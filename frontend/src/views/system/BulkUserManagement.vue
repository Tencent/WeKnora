<template>
  <section class="bulk-users" aria-label="批量用户与空间管理">
    <h3>批量用户与空间管理</h3>
    <p>Excel 列名：employee_no、username、email。员工工号应为文本。最多 200 行；已有密码、管理员身份和空间权限保持不变。</p>
    <input aria-label="导入人员 Excel" type="file" accept=".xlsx,.xls" :disabled="busy" @change="readFile" />
    <label>操作 <select v-model="operation" :disabled="busy">
      <option value="import">导入 / 加入空间</option><option value="enable">批量启用</option><option value="disable">批量停用</option>
    </select></label>
    <label v-if="operation === 'import'">空间 ID（留空则不分配）<input v-model="tenantId" inputmode="numeric" :disabled="busy" /></label>
    <label v-if="operation === 'import'">新增成员角色 <select v-model="role" :disabled="busy">
      <option value="viewer">只读成员</option><option value="contributor">贡献者</option><option value="admin">空间管理员</option>
    </select></label>
    <div>
      <t-button :disabled="busy || !rows.length" @click="preview">预览 {{ rows.length }} 行</t-button>
      <t-popconfirm :visible="confirmVisible && !!prepared && !busy"
        :popup-props="{ overlayClassName: 'bulk-users-confirm-popup' }"
        content="确认执行预览中的用户变更？已有账号密码和空间权限不会覆盖。"
        @visible-change="(value: boolean) => { confirmVisible = value && !!prepared && !busy }" @confirm="apply">
        <t-button theme="primary" :disabled="busy || !prepared">确认执行</t-button>
      </t-popconfirm>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <div class="bulk-users__scroll"><table v-if="results.length">
      <thead><tr><th>行</th><th>员工工号</th><th>用户 ID</th><th>结果</th><th>失败明细</th></tr></thead>
      <tbody><tr v-for="result in results" :key="result.row"><td>{{ result.row }}</td><td>{{ result.employee_no }}</td><td>{{ result.user_id || '待创建' }}</td><td>{{ actionLabel(result.action) }}</td><td>{{ result.error || '—' }}</td></tr></tbody>
    </table></div>
  </section>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { post } from '@/utils/request'
type ImportRow = { employee_no: string; username: string; email: string; expected_updated_at?: string }
type RowResult = { row: number; employee_no: string; user_id?: string; action: string; error?: string; updated_at?: string }
type BulkRequest = { apply: boolean; operation: string; tenant_id: number; role: string; rows: ImportRow[] }
const emit = defineEmits<{ changed: [] }>()
const rows = ref<ImportRow[]>([]), results = ref<RowResult[]>([])
const operation = ref('import'), tenantId = ref(''), role = ref('viewer'), busy = ref(false), error = ref('')
const prepared = ref<BulkRequest | null>(null)
const confirmVisible = ref(false)
watch([operation, tenantId, role], () => { confirmVisible.value = false; prepared.value = null; results.value = [] })
const labels: Record<string, string> = {
  create_pending_oa: '已创建，待首次 OA 校验', existing_preserved: '已有账号保留（已有空间权限不覆盖）',
  enable: '已启用', disable: '已停用', failed: '失败', skipped_duplicate: '文件内工号重复，已跳过',
  preview_create_pending_oa: '将创建 OA 预登记账号', preview_existing_preserved: '复用已有账号，已有空间权限保留',
  preview_enable: '将启用', preview_disable: '将停用',
}
function actionLabel(action: string) { return labels[action] || action }
async function readFile(event: Event) {
  prepared.value = null; results.value = []; rows.value = []; error.value = ''
  const file = (event.target as HTMLInputElement).files?.[0]
  if (!file) return
  if (file.size > 2 * 1024 * 1024) { error.value = '文件不能超过 2 MiB'; return }
  busy.value = true
  try {
    const xlsx = await import('xlsx')
    const workbook = xlsx.read(await file.arrayBuffer(), { type: 'array', cellFormula: false })
    if (!workbook.SheetNames.length) throw new Error('empty')
    const sheet = workbook.Sheets[workbook.SheetNames[0]]
    const source = xlsx.utils.sheet_to_json<Record<string, unknown>>(sheet, { raw: false, defval: '' })
    if (!source.length || source.length > 200) { error.value = 'Excel 必须包含 1 至 200 行'; return }
    rows.value = source.map(row => ({ employee_no: String(row.employee_no || '').trim(), username: String(row.username || '').trim(), email: String(row.email || '').trim() }))
  } catch { error.value = '无法读取 Excel，请检查文件及列名。' }
  finally { busy.value = false }
}
async function send(payload: BulkRequest) {
  return await post('/api/v1/system/admin/users/bulk', payload) as unknown as { results: RowResult[] }
}
async function preview() {
  if (busy.value) return
  confirmVisible.value = false
  error.value = ''; busy.value = true; prepared.value = null
  try {
    const space = tenantId.value.trim() ? Number(tenantId.value) : 0
    if (!Number.isSafeInteger(space) || space < 0) { error.value = '空间 ID 必须为有效整数'; return }
    const payload: BulkRequest = { apply: false, operation: operation.value, tenant_id: space, role: role.value, rows: rows.value.map(row => ({ ...row })) }
    const response = await send(payload)
    results.value = response.results
    payload.rows = payload.rows.map((row, index) => ({ ...row, expected_updated_at: response.results[index]?.updated_at }))
    prepared.value = payload
  } catch { error.value = '预览失败，请重试。' }
  finally { busy.value = false }
}
async function apply() {
  if (busy.value || !prepared.value) return
  confirmVisible.value = false
  busy.value = true; error.value = ''
  try {
    results.value = (await send({ ...prepared.value, apply: true })).results
    prepared.value = null; emit('changed')
  } catch { error.value = '执行失败，请重新预览后重试。'; prepared.value = null }
  finally { busy.value = false }
}
</script>

<style scoped>
.bulk-users { margin-block: 24px; padding: 16px; border: 1px solid var(--td-component-border); border-radius: 8px; }
label { display: inline-block; margin: 8px; } input, select { padding: 6px; }
.bulk-users__scroll { overflow-x: auto; } th, td { text-align: left; padding: 8px; }
</style>
