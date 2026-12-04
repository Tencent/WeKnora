<template>
  <Teleport to="#system-users-actions">
    <t-button v-show="active" variant="text" size="small" class="platform-user-trigger" @click="visible = true">
      <template #icon><t-icon name="upload" size="16px" /></template>批量管理
    </t-button>
  </Teleport>
  <t-dialog :visible="visible && active" header="批量用户管理" width="min(1040px, calc(100vw - 48px))"
    :footer="false" :close-btn="!busy" :close-on-overlay-click="!busy" :close-on-esc-keydown="!busy"
    :z-index="3100" @update:visible="(value: boolean) => { if (!busy) visible = value }">
  <section class="bulk-users platform-user-panel" aria-label="批量用户与空间管理">
    <p class="platform-user-hint">上传人员表，预览后再确认变更。已有账号资料和空间权限不会被重复导入覆盖。</p>
    <div class="bulk-users__file">
      <input ref="fileInput" class="bulk-users__file-input" aria-label="导入人员 Excel" type="file" accept=".xlsx,.xls" :disabled="busy" @change="readFile" />
      <t-button variant="outline" :disabled="busy" @click="fileInput?.click()">
        <template #icon><t-icon name="upload" /></template>选择 Excel
      </t-button>
      <span class="platform-user-muted">{{ fileName || '支持 .xlsx / .xls，最多 200 行' }}</span>
      <t-tooltip content="列名：employee_no、username、email；工号请使用文本格式。">
        <t-icon name="info-circle" class="platform-user-muted" />
      </t-tooltip>
    </div>
    <t-form label-align="top" class="bulk-users__form">
      <t-form-item label="操作">
        <t-select v-model="operation" :disabled="busy" :options="operations" :popup-props="{ overlayClassName: 'wk-popover', zIndex: 3200 }" />
      </t-form-item>
      <t-form-item v-if="operation === 'import'" label="目标空间 ID">
        <t-input v-model="tenantId" placeholder="留空则不分配空间" :disabled="busy" clearable />
      </t-form-item>
      <t-form-item v-if="operation === 'import'" label="新增成员角色">
        <t-select v-model="role" :disabled="busy" :options="roles" :popup-props="{ overlayClassName: 'wk-popover', zIndex: 3200 }" />
      </t-form-item>
    </t-form>
    <t-alert v-if="error" theme="error" :message="error" />
    <div v-if="results.length" class="platform-user-table bulk-users__results">
      <t-table row-key="row" :data="results" :columns="columns" size="small" :loading="busy" hover>
        <template #user_id="{ row }"><span class="platform-user-muted">{{ row.user_id || '待创建' }}</span></template>
        <template #action="{ row }"><t-tag :theme="resultTheme(row.action)" variant="light">{{ actionLabel(row.action) }}</t-tag></template>
        <template #error="{ row }"><span :class="{ 'platform-user-error': row.error }">{{ failureLabel(row.error) }}</span></template>
      </t-table>
    </div>
    <div v-else class="bulk-users__empty"><t-icon name="file-excel" size="32px" /><span>选择人员表后，点击预览查看处理结果</span></div>
    <div class="platform-user-footer">
      <span class="platform-user-muted">{{ rows.length ? `已读取 ${rows.length} 行` : '' }}</span>
      <t-button variant="outline" :disabled="busy" @click="visible = false">关闭</t-button>
      <t-button variant="outline" :loading="busy" :disabled="busy || !rows.length" @click="preview">预览 {{ rows.length }} 行</t-button>
      <t-popconfirm :visible="confirmVisible && !!prepared && !busy"
        :popup-props="{ overlayClassName: 'wk-popover bulk-users-confirm-popup', zIndex: 3300 }"
        content="确认执行预览中的用户变更？已有账号密码和空间权限不会覆盖。"
        @visible-change="(value: boolean) => { confirmVisible = value && !!prepared && !busy }" @confirm="apply">
        <t-button theme="primary" :disabled="busy || !prepared">确认执行</t-button>
      </t-popconfirm>
    </div>
  </section>
  </t-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { post } from '@/utils/request'
type ImportRow = { employee_no: string; username: string; email: string; expected_updated_at?: string }
type RowResult = { row: number; employee_no: string; user_id?: string; action: string; error?: string; updated_at?: string }
type BulkRequest = { apply: boolean; operation: string; tenant_id: number; role: string; rows: ImportRow[] }
const emit = defineEmits<{ changed: [] }>()
withDefaults(defineProps<{ active?: boolean }>(), { active: true })
const visible = ref(false), fileName = ref(''), fileInput = ref<HTMLInputElement | null>(null)
const operations = [{ label: '导入 / 加入空间', value: 'import' }, { label: '批量启用', value: 'enable' }, { label: '批量停用', value: 'disable' }]
const roles = [{ label: '只读成员', value: 'viewer' }, { label: '贡献者', value: 'contributor' }, { label: '空间管理员', value: 'admin' }]
const columns = [
  { colKey: 'row', title: '行', width: 54 }, { colKey: 'employee_no', title: '员工工号', width: 130 },
  { colKey: 'user_id', title: '用户 ID', width: 170, ellipsis: true },
  { colKey: 'action', title: '处理结果', width: 250 }, { colKey: 'error', title: '失败明细', minWidth: 230 },
]
function resultTheme(action: string) {
  if (action === 'failed') return 'danger'
  return action.startsWith('preview_') ? 'primary' : 'default'
}
const rows = ref<ImportRow[]>([]), results = ref<RowResult[]>([])
const operation = ref('import'), tenantId = ref(''), role = ref('viewer'), busy = ref(false), error = ref('')
const prepared = ref<BulkRequest | null>(null)
const confirmVisible = ref(false)
watch([operation, tenantId, role], () => { confirmVisible.value = false; prepared.value = null; results.value = [] })
const labels: Record<string, string> = {
  create_pending_oa: '已创建，待首次 OA 校验', existing_preserved: '保留已有账号',
  enable: '已启用', disable: '已停用', failed: '失败', skipped_duplicate: '文件内工号重复，已跳过',
  preview_create_pending_oa: '将创建 OA 预登记账号', preview_existing_preserved: '复用已有账号',
  preview_enable: '将启用', preview_disable: '将停用',
}
function actionLabel(action: string) { return labels[action] || action }
function failureLabel(message?: string) {
  if (!message) return '—'
  const messages: Record<string, string> = {
    'username or email already exists; employee mapping requires review': '账号名或邮箱已存在，请核对员工身份关联',
    'stable employee identity not found; no email/name matching performed': '未找到该工号对应的账号',
    'active workspace required': '目标空间不存在或不可用',
    'account changed; refresh before retrying': '账号已变更，请重新预览',
  }
  return messages[message] || message
}
async function readFile(event: Event) {
  prepared.value = null; results.value = []; rows.value = []; error.value = ''
  const file = (event.target as HTMLInputElement).files?.[0]
  fileName.value = file?.name || ''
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

<style scoped lang="less">
@import './platformUserPanels.less';
.bulk-users__file { display: flex; align-items: center; gap: 12px; margin: 20px 0; }
.bulk-users__file-input { display: none; }
.bulk-users__form { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 16px; }
.bulk-users__results { margin-top: 8px; max-height: 42vh; overflow: auto; }
.bulk-users__empty { display: flex; flex-direction: column; align-items: center; gap: 12px; padding: 40px 16px; color: var(--td-text-color-placeholder); }
@media (max-width: 680px) { .bulk-users__form { grid-template-columns: 1fr; gap: 0; } }
</style>
