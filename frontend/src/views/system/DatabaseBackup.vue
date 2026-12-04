<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'

import {
  archiveDatabaseBackup,
  createDatabaseBackup,
  deleteDatabaseBackup,
  getDatabaseBackups,
  listSystemSettings,
  restoreDatabaseBackup,
  updateSystemSetting,
  type DatabaseBackupFile,
  type DatabaseBackupsResponse,
  type DatabaseBackupRun,
} from '@/api/system'

/**
 * 数据库管理：定时备份配置 + 备份文件列表 / 删除 / 回滚。
 *
 * 实际执行在宿主 release-agent（pg_dump 必须与服务端同版本；回滚要先停 app）。
 * 回滚期间本进程会被 agent 杀掉，因此这里的轮询对网络错误保持沉默，等服务
 * 重启后自然恢复，再根据 last_restore 汇报结果。
 */
const props = defineProps<{ active: boolean }>()

const { t } = useI18n()

const KEYS = {
  enabled: 'backup.enabled',
  mode: 'backup.schedule_mode',
  interval: 'backup.interval_hours',
  dailyTime: 'backup.daily_time',
  maxKeep: 'backup.max_keep',
  target: 'backup.target',
} as const

// 发布前备份独立配置；target 为空 / max_keep 为 0 时跟随上方定时备份。
const KEYS_PRE = {
  enabled: 'backup.pre_release.enabled',
  target: 'backup.pre_release.target',
  maxKeep: 'backup.pre_release.max_keep',
} as const

const cfg = reactive({
  enabled: false,
  mode: 'daily' as 'daily' | 'interval',
  interval_hours: 24,
  daily_time: '02:00',
  max_keep: 7,
  target: 'local' as 'local' | 'minio',
})

const preCfg = reactive({
  enabled: true,
  target: '' as '' | 'local' | 'minio',
  max_keep: 0,
})

const cfgLoading = ref(false)
const cfgSaving = ref(false)
const cfgDirty = ref(false)
const cfgError = ref('')

const preCfgLoading = ref(false)
const preCfgSaving = ref(false)
const preCfgDirty = ref(false)
const preCfgError = ref('')
const preBackupStarting = ref(false)

const overview = ref<DatabaseBackupsResponse | null>(null)
const overviewLoading = ref(false)
const overviewError = ref('')

const startingBackup = ref(false)
const deletingName = ref('')
const restoringName = ref('')
const archivingName = ref('')

const restoreDialogVisible = ref(false)
const restoreTarget = ref<DatabaseBackupFile | null>(null)
const restoreAck = ref(false)
const restoreSubmitting = ref(false)

const busy = computed(() => Boolean(overview.value?.busy) || startingBackup.value || preBackupStarting.value)
const agentAvailable = computed(() => overview.value?.agent_available !== false)
const agentError = computed(() => overview.value?.agent_error || '')
const files = computed(() => overview.value?.files ?? [])
const runs = computed(() => overview.value?.runs ?? [])
const lastRestore = computed(() => overview.value?.last_restore ?? null)

/**
 * 回滚会整库替换，DB 里的任务记录会随之回退，因此「最近一次回滚结果」以
 * agent 落盘的 last_restore 为准，只在 24h 内展示，避免长期挂着旧结果。
 */
const recentRestore = computed(() => {
  const res = lastRestore.value
  if (!res || !res.finished || restoringName.value) return null
  const finishedAt = new Date(res.finished).getTime()
  if (Number.isNaN(finishedAt) || Date.now() - finishedAt > 24 * 60 * 60 * 1000) return null
  return res
})

const restoreResultText = computed(() => {
  const res = recentRestore.value
  if (!res) return ''
  const head = res.ok
    ? t('system.databaseBackup.message.restoreDone')
    : t('system.databaseBackup.message.restoreFailed')
  const parts = [head, res.filename]
  if (res.message) parts.push(res.message)
  return parts.filter(Boolean).join(' · ')
})

const modeOptions = computed(() => [
  { label: t('system.databaseBackup.config.modeDaily'), value: 'daily' },
  { label: t('system.databaseBackup.config.modeInterval'), value: 'interval' },
])

const targetOptions = computed(() => [
  { label: t('system.databaseBackup.config.targetLocal'), value: 'local' },
  { label: t('system.databaseBackup.config.targetMinio'), value: 'minio' },
])

const storageInfo = computed(() => overview.value?.storage ?? null)

let pollTimer: ReturnType<typeof setInterval> | null = null
let restoreWatchStarted = 0

function errMessage(err: unknown, fallback: string): string {
  const e = err as { error?: unknown; message?: string } | null
  if (e && typeof e.error === 'string' && e.error) return e.error
  return e?.message || fallback
}

function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GB`
}

function formatTime(value?: string): string {
  if (!value) return '-'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString()
}

function triggerLabel(value?: string): string {
  switch (value) {
    case 'scheduled':
      return t('system.databaseBackup.trigger.scheduled')
    case 'restore':
      return t('system.databaseBackup.trigger.restore')
    case 'manual':
      return t('system.databaseBackup.trigger.manual')
    case 'pre_release':
      return t('system.databaseBackup.trigger.preRelease')
    default:
      return value || t('system.databaseBackup.trigger.unknown')
  }
}

function statusTheme(status?: string): 'success' | 'warning' | 'danger' | 'default' {
  switch (status) {
    case 'success':
      return 'success'
    case 'running':
      return 'warning'
    case 'failed':
      return 'danger'
    default:
      return 'default'
  }
}

function statusLabel(status?: string): string {
  switch (status) {
    case 'success':
      return t('system.databaseBackup.status.success')
    case 'running':
      return t('system.databaseBackup.status.running')
    case 'failed':
      return t('system.databaseBackup.status.failed')
    default:
      return status || t('system.databaseBackup.status.unknown')
  }
}

function fileTrigger(f: DatabaseBackupFile): string {
  if (f.trigger) return triggerLabel(f.trigger)
  if (f.name.includes('-pre-')) return t('system.databaseBackup.trigger.preRelease')
  return t('system.databaseBackup.trigger.unknown')
}

/**
 * 发布前备份由宿主 release-agent 在发布流程里生成：平台决定是否启用、
 * 归档落点与独立保留份数，这里从文件列表筛出这一类供面板汇总。
 */
const preReleaseFiles = computed(() => files.value.filter((f) => f.name.includes('-pre-')))
const latestPreRelease = computed<DatabaseBackupFile | null>(() => preReleaseFiles.value[0] ?? null)
const preReleaseStorageInfo = computed(() => overview.value?.pre_release_storage ?? null)

const effectivePreTarget = computed<'local' | 'minio'>(
  () => (preCfg.target === 'local' || preCfg.target === 'minio' ? preCfg.target : cfg.target),
)
const effectivePreMaxKeep = computed(() => (preCfg.max_keep >= 1 ? preCfg.max_keep : cfg.max_keep))

const preReleaseHostOnly = computed(
  () => effectivePreTarget.value === 'minio' && latestPreRelease.value?.storage !== 'minio',
)

const preTargetOptions = computed(() => [
  { label: t('system.databaseBackup.preRelease.targetInherit'), value: '' },
  { label: t('system.databaseBackup.config.targetLocal'), value: 'local' },
  { label: t('system.databaseBackup.config.targetMinio'), value: 'minio' },
])

const preReleaseStorageHint = computed(() => {
  if (preCfg.target === '') {
    return t('system.databaseBackup.preRelease.targetInheritHint', {
      target: cfg.target === 'minio' ? 'MinIO' : t('system.databaseBackup.config.targetLocal'),
    })
  }
  return preCfg.target === 'minio'
    ? t('system.databaseBackup.preRelease.targetHintMinio')
    : t('system.databaseBackup.preRelease.targetHintLocal')
})

const latestScheduledAttempt = computed<DatabaseBackupRun | null>(() => {
  const list = runs.value
    .filter((r) => r.trigger_type === 'scheduled')
    .slice()
    .sort((a, b) => new Date(b.started_at).getTime() - new Date(a.started_at).getTime())
  return list[0] ?? null
})

const nextRunLabel = computed(() => {
  if (!cfg.enabled) return t('system.databaseBackup.config.nextRunDisabled')
  if (cfg.mode === 'daily') {
    const [h, m] = cfg.daily_time.split(':').map((v) => Number(v))
    if (!Number.isFinite(h) || !Number.isFinite(m)) return '-'
    const now = new Date()
    const target = new Date(now)
    target.setHours(h, m, 0, 0)
    if (target.getTime() <= now.getTime()) target.setDate(target.getDate() + 1)
    return target.toLocaleString()
  }
  const last = latestScheduledAttempt.value
  if (!last) return t('system.databaseBackup.config.nextRunSoon')
  const base = new Date(last.finished_at || last.started_at)
  if (Number.isNaN(base.getTime())) return '-'
  base.setHours(base.getHours() + Number(cfg.interval_hours || 0))
  return base.toLocaleString()
})

async function loadConfig() {
  cfgLoading.value = true
  cfgError.value = ''
  try {
    const items = await listSystemSettings()
    const byKey = new Map(items.map((item) => [item.key, item.value]))
    if (byKey.has(KEYS.enabled)) cfg.enabled = Boolean(byKey.get(KEYS.enabled))
    const mode = String(byKey.get(KEYS.mode) ?? 'daily')
    cfg.mode = mode === 'interval' ? 'interval' : 'daily'
    if (byKey.has(KEYS.interval)) cfg.interval_hours = Number(byKey.get(KEYS.interval)) || 24
    if (byKey.has(KEYS.dailyTime)) cfg.daily_time = String(byKey.get(KEYS.dailyTime) || '02:00')
    if (byKey.has(KEYS.maxKeep)) cfg.max_keep = Number(byKey.get(KEYS.maxKeep)) || 7
    cfg.target = String(byKey.get(KEYS.target) ?? 'local') === 'minio' ? 'minio' : 'local'
    cfgDirty.value = false

    if (byKey.has(KEYS_PRE.enabled)) preCfg.enabled = Boolean(byKey.get(KEYS_PRE.enabled))
    const preTarget = String(byKey.get(KEYS_PRE.target) ?? '')
    preCfg.target = preTarget === 'local' || preTarget === 'minio' ? preTarget : ''
    if (byKey.has(KEYS_PRE.maxKeep)) preCfg.max_keep = Number(byKey.get(KEYS_PRE.maxKeep)) || 0
    preCfgDirty.value = false
  } catch (err) {
    cfgError.value = errMessage(err, t('system.databaseBackup.message.loadFailed'))
  } finally {
    cfgLoading.value = false
  }
}

async function saveConfig() {
  cfgError.value = ''
  if (cfg.mode === 'daily') {
    const ok = /^([01]?\d|2[0-3]):[0-5]\d$/.test(cfg.daily_time.trim())
    if (!ok) {
      cfgError.value = t('system.databaseBackup.config.dailyTimeInvalid')
      return
    }
  }
  const hours = Number(cfg.interval_hours)
  if (!Number.isFinite(hours) || hours < 1 || hours > 8760) {
    cfgError.value = t('system.databaseBackup.config.intervalInvalid')
    return
  }
  const keep = Number(cfg.max_keep)
  if (!Number.isFinite(keep) || keep < 1 || keep > 365) {
    cfgError.value = t('system.databaseBackup.config.maxKeepInvalid')
    return
  }
  cfgSaving.value = true
  try {
    await Promise.all([
      updateSystemSetting(KEYS.enabled, cfg.enabled),
      updateSystemSetting(KEYS.mode, cfg.mode),
      updateSystemSetting(KEYS.interval, Math.round(hours)),
      updateSystemSetting(KEYS.dailyTime, cfg.daily_time.trim()),
      updateSystemSetting(KEYS.maxKeep, Math.round(keep)),
      updateSystemSetting(KEYS.target, cfg.target),
    ])
    cfgDirty.value = false
    MessagePlugin.success(t('system.databaseBackup.message.saved'))
    await loadConfig()
    void loadOverview(true)
  } catch (err) {
    cfgError.value = errMessage(err, t('system.databaseBackup.message.saveFailed'))
  } finally {
    cfgSaving.value = false
  }
}

async function savePreCfg() {
  preCfgError.value = ''
  const keep = Number(preCfg.max_keep)
  if (!Number.isFinite(keep) || keep < 0 || keep > 365) {
    preCfgError.value = t('system.databaseBackup.preRelease.maxKeepInvalid')
    return
  }
  preCfgSaving.value = true
  try {
    await Promise.all([
      updateSystemSetting(KEYS_PRE.enabled, preCfg.enabled),
      updateSystemSetting(KEYS_PRE.target, preCfg.target),
      updateSystemSetting(KEYS_PRE.maxKeep, Math.round(keep)),
    ])
    preCfgDirty.value = false
    MessagePlugin.success(t('system.databaseBackup.message.saved'))
    await loadConfig()
    void loadOverview(true)
  } catch (err) {
    preCfgError.value = errMessage(err, t('system.databaseBackup.message.saveFailed'))
  } finally {
    preCfgSaving.value = false
  }
}

async function refreshPreCfg() {
  preCfgLoading.value = true
  try {
    await loadConfig()
    await loadOverview()
  } finally {
    preCfgLoading.value = false
  }
}

const overviewInFlight = ref(false)

async function loadOverview(silent = false) {
  if (overviewInFlight.value) return
  overviewInFlight.value = true
  if (!silent) overviewLoading.value = true
  try {
    const data = await getDatabaseBackups()
    overview.value = data
    overviewError.value = ''
    finishRestoreIfReady()
  } catch (err) {
    // 回滚会停掉本容器，期间的网络错误是预期行为，不弹错。
    if (restoringName.value) {
      if (Date.now() - restoreWatchStarted > 8 * 60 * 1000) {
        restoringName.value = ''
        MessagePlugin.warning(t('system.databaseBackup.message.restoreUnknown'))
      }
      return
    }
    overviewError.value = errMessage(err, t('system.databaseBackup.message.loadFailed'))
  } finally {
    overviewInFlight.value = false
    if (!silent) overviewLoading.value = false
  }
}

function finishRestoreIfReady() {
  if (!restoringName.value) return
  const res = lastRestore.value
  if (!res || !res.finished || res.filename !== restoringName.value) return
  const ok = res.ok
  restoringName.value = ''
  if (ok) MessagePlugin.success(res.message || t('system.databaseBackup.message.restoreDone'))
  else MessagePlugin.error(res.message || t('system.databaseBackup.message.restoreFailed'))
}

async function backupNow() {
  if (busy.value) return
  startingBackup.value = true
  try {
    await createDatabaseBackup('manual')
    MessagePlugin.success(t('system.databaseBackup.message.backupStarted'))
    await new Promise((resolve) => setTimeout(resolve, 1200))
    await loadOverview(true)
  } catch (err) {
    MessagePlugin.error(errMessage(err, t('system.databaseBackup.message.backupFailed')))
  } finally {
    startingBackup.value = false
  }
}

async function backupPreReleaseNow() {
  if (busy.value || !preCfg.enabled) return
  preBackupStarting.value = true
  try {
    await createDatabaseBackup('pre_release')
    MessagePlugin.success(t('system.databaseBackup.preRelease.backupStarted'))
    await new Promise((resolve) => setTimeout(resolve, 1200))
    await loadOverview(true)
  } catch (err) {
    MessagePlugin.error(errMessage(err, t('system.databaseBackup.message.backupFailed')))
  } finally {
    preBackupStarting.value = false
  }
}

async function removeFile(name: string) {
  deletingName.value = name
  try {
    await deleteDatabaseBackup(name)
    MessagePlugin.success(t('system.databaseBackup.message.deleted'))
    await loadOverview(true)
  } catch (err) {
    MessagePlugin.error(errMessage(err, t('system.databaseBackup.message.deleteFailed')))
  } finally {
    deletingName.value = ''
  }
}

async function archiveFile(name: string) {
  archivingName.value = name
  try {
    const res = await archiveDatabaseBackup(name)
    if (res.adopted) MessagePlugin.success(t('system.databaseBackup.message.archived'))
    else MessagePlugin.info(res.message || t('system.databaseBackup.message.archiveSkipped'))
    await loadOverview(true)
  } catch (err) {
    MessagePlugin.error(errMessage(err, t('system.databaseBackup.message.archiveFailed')))
  } finally {
    archivingName.value = ''
  }
}

function openRestore(file: DatabaseBackupFile) {
  restoreTarget.value = file
  restoreAck.value = false
  restoreDialogVisible.value = true
}

async function confirmRestore() {
  const target = restoreTarget.value
  if (!target || !restoreAck.value) return
  restoreSubmitting.value = true
  try {
    await restoreDatabaseBackup(target.name)
    restoreDialogVisible.value = false
    restoringName.value = target.name
    restoreWatchStarted = Date.now()
    MessagePlugin.info(t('system.databaseBackup.message.restoreStarted'))
    void loadOverview(true)
  } catch (err) {
    // 请求可能已送达、app 正被停机的竞态：网络层失败也进入观察态。
    const msg = errMessage(err, '')
    if (msg) MessagePlugin.error(msg)
    else {
      restoreDialogVisible.value = false
      restoringName.value = target.name
      restoreWatchStarted = Date.now()
    }
  } finally {
    restoreSubmitting.value = false
  }
}

function markDirty() {
  cfgDirty.value = true
}

// TDesign 的 v-model 事件值是宽类型，直接绑到字面量联合/数字字段会让
// vue-tsc 报不可赋值；这里用带类型的代理函数收敛。
function onEnabledChange(v: unknown) {
  cfg.enabled = Boolean(v)
  markDirty()
}

function onModeChange(v: unknown) {
  cfg.mode = v === 'interval' ? 'interval' : 'daily'
  markDirty()
}

function onTargetChange(v: unknown) {
  cfg.target = v === 'minio' ? 'minio' : 'local'
  markDirty()
}

function onIntervalChange(v: unknown) {
  cfg.interval_hours = Number(v) || 1
  markDirty()
}

function onMaxKeepChange(v: unknown) {
  cfg.max_keep = Number(v) || 1
  markDirty()
}

function markPreDirty() {
  preCfgDirty.value = true
}

function onPreEnabledChange(v: unknown) {
  preCfg.enabled = Boolean(v)
  markPreDirty()
}

function onPreTargetChange(v: unknown) {
  preCfg.target = v === 'local' || v === 'minio' ? v : ''
  markPreDirty()
}

function onPreMaxKeepChange(v: unknown) {
  preCfg.max_keep = Math.max(0, Number(v) || 0)
  markPreDirty()
}

onMounted(() => {
  void loadConfig()
  void loadOverview()
  let ticks = 0
  pollTimer = setInterval(() => {
    if (!props.active) return
    ticks += 1
    // 忙碌/回滚中 5s 一次；空闲每 30s 兜底刷新一次（文件可能被宿主脚本增删）。
    if (restoringName.value || busy.value) void loadOverview(true)
    else if (ticks % 6 === 0) void loadOverview(true)
  }, 5000)
})

onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer)
})

watch(() => props.active, (active) => {
  if (active) void loadOverview(true)
})
</script>

<template>
  <section class="database-backup">
    <t-alert
      v-if="agentError"
      theme="error"
      :message="agentError"
      class="database-backup__alert"
    />
    <t-alert
      v-else-if="restoringName"
      theme="warning"
      :message="t('system.databaseBackup.message.restoringBanner', { name: restoringName })"
      class="database-backup__alert"
    />
    <t-alert
      v-else-if="busy"
      theme="info"
      :message="t('system.databaseBackup.message.busyBanner', { stage: overview?.stage || '-' })"
      class="database-backup__alert"
    />
    <t-alert
      v-else-if="recentRestore"
      :theme="recentRestore.ok ? 'success' : 'error'"
      :message="restoreResultText"
      class="database-backup__alert"
    />

    <div class="database-backup__card">
      <div class="database-backup__card-head">
        <h3>{{ t('system.databaseBackup.config.title') }}</h3>
        <span v-if="cfgDirty" class="database-backup__dirty">
          {{ t('system.databaseBackup.config.dirty') }}
        </span>
      </div>

      <div class="database-backup__form">
        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.config.enabled') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.config.enabledHint') }}</p>
          </div>
          <t-switch :model-value="cfg.enabled" :loading="cfgLoading" @change="onEnabledChange" />
        </div>

        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.config.target') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.config.targetHint') }}</p>
            <p
              v-if="cfg.target === 'minio' && storageInfo && !storageInfo.available"
              class="database-backup__error"
            >
              {{ storageInfo.error }}
            </p>
            <p
              v-else-if="cfg.target === 'minio' && storageInfo && storageInfo.bucket"
              class="database-backup__hint"
            >
              {{ t('system.databaseBackup.config.targetMinioReady', {
                backend: storageInfo.backend_name || '-',
                bucket: storageInfo.bucket,
              }) }}
            </p>
          </div>
          <t-select
            :model-value="cfg.target"
            :options="targetOptions"
            style="width: 160px"
            @change="onTargetChange"
          />
        </div>

        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.config.mode') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.config.modeHint') }}</p>
          </div>
          <t-select
            :model-value="cfg.mode"
            :options="modeOptions"
            style="width: 160px"
            @change="onModeChange"
          />
        </div>

        <div v-if="cfg.mode === 'daily'" class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.config.dailyTime') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.config.dailyTimeHint') }}</p>
          </div>
          <t-input
            v-model="cfg.daily_time"
            placeholder="02:00"
            style="width: 140px"
            @change="markDirty"
          />
        </div>

        <div v-else class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.config.interval') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.config.intervalHint') }}</p>
          </div>
          <t-input-number
            :model-value="cfg.interval_hours"
            :min="1"
            :max="8760"
            theme="normal"
            style="width: 140px"
            @change="onIntervalChange"
          />
        </div>

        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.config.maxKeep') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.config.maxKeepHint') }}</p>
          </div>
          <t-input-number
            :model-value="cfg.max_keep"
            :min="1"
            :max="365"
            theme="normal"
            style="width: 140px"
            @change="onMaxKeepChange"
          />
        </div>

        <div class="database-backup__row database-backup__row--meta">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.config.nextRun') }}</span>
          </div>
          <span class="database-backup__next">{{ nextRunLabel }}</span>
        </div>
      </div>

      <p v-if="cfgError" class="database-backup__error">{{ cfgError }}</p>

      <div class="database-backup__actions">
        <t-button theme="primary" :loading="cfgSaving" :disabled="!cfgDirty" @click="saveConfig">
          {{ t('system.databaseBackup.config.save') }}
        </t-button>
        <t-button variant="outline" :loading="overviewLoading" @click="loadOverview()">
          {{ t('system.databaseBackup.actions.refresh') }}
        </t-button>
        <t-button
          theme="default"
          :loading="startingBackup || Boolean(overview?.busy)"
          :disabled="!agentAvailable"
          @click="backupNow"
        >
          {{ t('system.databaseBackup.actions.backupNow') }}
        </t-button>
      </div>
    </div>

    <div class="database-backup__card">
      <div class="database-backup__card-head">
        <h3>{{ t('system.databaseBackup.preRelease.title') }}</h3>
        <t-tag size="small" variant="light" theme="warning">
          {{ t('system.databaseBackup.preRelease.badge') }}
        </t-tag>
        <span v-if="preCfgDirty" class="database-backup__dirty">
          {{ t('system.databaseBackup.config.dirty') }}
        </span>
      </div>

      <div class="database-backup__form">
        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.preRelease.enabled') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.preRelease.enabledHint') }}</p>
          </div>
          <t-switch :model-value="preCfg.enabled" :loading="preCfgLoading" @change="onPreEnabledChange" />
        </div>

        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.preRelease.storage') }}</span>
            <p class="database-backup__hint">{{ preReleaseStorageHint }}</p>
            <p
              v-if="effectivePreTarget === 'minio' && preReleaseStorageInfo && !preReleaseStorageInfo.available"
              class="database-backup__error"
            >
              {{ preReleaseStorageInfo.error }}
            </p>
            <p
              v-else-if="effectivePreTarget === 'minio' && preReleaseStorageInfo && preReleaseStorageInfo.bucket"
              class="database-backup__hint"
            >
              {{ t('system.databaseBackup.config.targetMinioReady', {
                backend: preReleaseStorageInfo.backend_name || '-',
                bucket: preReleaseStorageInfo.bucket,
              }) }}
            </p>
          </div>
          <t-select
            :model-value="preCfg.target"
            :options="preTargetOptions"
            style="width: 200px"
            @change="onPreTargetChange"
          />
        </div>

        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.preRelease.retention') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.preRelease.retentionHint') }}</p>
            <p class="database-backup__hint">
              {{ t('system.databaseBackup.preRelease.retentionInheritHint', { keep: effectivePreMaxKeep }) }}
            </p>
          </div>
          <t-input-number
            :model-value="preCfg.max_keep"
            :min="0"
            :max="365"
            theme="normal"
            style="width: 140px"
            @change="onPreMaxKeepChange"
          />
        </div>

        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.preRelease.naming') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.preRelease.namingHint') }}</p>
          </div>
          <code class="database-backup__mono">weknora-pre-&lt;sha7&gt;-&lt;yyyyMMdd-HHmmss&gt;.dump</code>
        </div>

        <div class="database-backup__row">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.preRelease.trigger') }}</span>
            <p class="database-backup__hint">{{ t('system.databaseBackup.preRelease.triggerHint') }}</p>
          </div>
          <span class="database-backup__next">{{ t('system.databaseBackup.preRelease.triggerValue') }}</span>
        </div>

        <div class="database-backup__row database-backup__row--meta">
          <div class="database-backup__label">
            <span>{{ t('system.databaseBackup.preRelease.latest') }}</span>
            <p v-if="preReleaseHostOnly" class="database-backup__hint database-backup__hint--warn">
              {{ t('system.databaseBackup.preRelease.hostOnly') }}
            </p>
          </div>
          <div v-if="latestPreRelease" class="database-backup__pre-latest">
            <span class="database-backup__mono">{{ latestPreRelease.name }}</span>
            <span class="database-backup__next">
              {{ formatBytes(latestPreRelease.size_bytes) }} · {{ formatTime(latestPreRelease.created_at) }}
            </span>
            <t-tag
              size="small"
              variant="light"
              :theme="latestPreRelease.storage === 'minio' ? 'primary' : 'default'"
            >
              {{ latestPreRelease.storage === 'minio' ? 'MinIO' : t('system.databaseBackup.config.targetLocal') }}
            </t-tag>
          </div>
          <span v-else class="database-backup__next">
            {{ t('system.databaseBackup.preRelease.latestEmpty') }}
          </span>
        </div>
      </div>

      <p v-if="preCfgError" class="database-backup__error">{{ preCfgError }}</p>

      <div class="database-backup__actions">
        <t-button theme="primary" :loading="preCfgSaving" :disabled="!preCfgDirty" @click="savePreCfg">
          {{ t('system.databaseBackup.config.save') }}
        </t-button>
        <t-button variant="outline" :loading="preCfgLoading" @click="refreshPreCfg">
          {{ t('system.databaseBackup.actions.refresh') }}
        </t-button>
        <t-button
          theme="default"
          :loading="preBackupStarting || Boolean(overview?.busy)"
          :disabled="!agentAvailable || !preCfg.enabled || preCfgDirty"
          @click="backupPreReleaseNow"
        >
          {{ t('system.databaseBackup.preRelease.backupNow') }}
        </t-button>
      </div>
    </div>

    <div class="database-backup__card">
      <div class="database-backup__card-head">
        <h3>{{ t('system.databaseBackup.files.title') }}</h3>
        <span class="database-backup__count">{{ files.length }}</span>
      </div>

      <p v-if="overviewError" class="database-backup__error">{{ overviewError }}</p>

      <div v-if="!files.length" class="database-backup__empty">
        {{ t('system.databaseBackup.files.empty') }}
      </div>

      <table v-else class="database-backup__table">
        <thead>
          <tr>
            <th>{{ t('system.databaseBackup.files.filename') }}</th>
            <th>{{ t('system.databaseBackup.files.size') }}</th>
            <th>{{ t('system.databaseBackup.files.createdAt') }}</th>
            <th>{{ t('system.databaseBackup.files.trigger') }}</th>
            <th>{{ t('system.databaseBackup.files.storage') }}</th>
            <th>{{ t('system.databaseBackup.files.actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="f in files" :key="f.name">
            <td class="database-backup__mono">{{ f.name }}</td>
            <td>{{ formatBytes(f.size_bytes) }}</td>
            <td>{{ formatTime(f.created_at) }}</td>
            <td>{{ fileTrigger(f) }}</td>
            <td>
              <t-tag
                size="small"
                variant="light"
                :theme="f.storage === 'minio' ? 'primary' : 'default'"
              >
                {{ f.storage === 'minio' ? 'MinIO' : t('system.databaseBackup.config.targetLocal') }}
              </t-tag>
            </td>
            <td class="database-backup__ops">
              <t-button
                v-if="cfg.target === 'minio' && f.storage !== 'minio'"
                size="small"
                theme="primary"
                variant="text"
                :loading="archivingName === f.name"
                :disabled="busy || Boolean(restoringName)"
                @click="archiveFile(f.name)"
              >
                {{ t('system.databaseBackup.files.archive') }}
              </t-button>
              <t-button
                size="small"
                theme="danger"
                variant="text"
                :disabled="busy || Boolean(restoringName) || !agentAvailable"
                @click="openRestore(f)"
              >
                {{ t('system.databaseBackup.files.restore') }}
              </t-button>
              <t-popconfirm
                :content="t('system.databaseBackup.files.deleteConfirm')"
                @confirm="removeFile(f.name)"
              >
                <t-button
                  size="small"
                  variant="text"
                  :loading="deletingName === f.name"
                  :disabled="busy || Boolean(restoringName)"
                >
                  {{ t('system.databaseBackup.files.delete') }}
                </t-button>
              </t-popconfirm>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div class="database-backup__card">
      <div class="database-backup__card-head">
        <h3>{{ t('system.databaseBackup.runs.title') }}</h3>
      </div>

      <div v-if="!runs.length" class="database-backup__empty">
        {{ t('system.databaseBackup.runs.empty') }}
      </div>

      <table v-else class="database-backup__table">
        <thead>
          <tr>
            <th>{{ t('system.databaseBackup.runs.time') }}</th>
            <th>{{ t('system.databaseBackup.runs.type') }}</th>
            <th>{{ t('system.databaseBackup.runs.status') }}</th>
            <th>{{ t('system.databaseBackup.files.filename') }}</th>
            <th>{{ t('system.databaseBackup.runs.detail') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in runs" :key="r.id">
            <td>{{ formatTime(r.started_at) }}</td>
            <td>{{ triggerLabel(r.trigger_type) }}</td>
            <td>
              <t-tag :theme="statusTheme(r.status)" variant="light" size="small">
                {{ statusLabel(r.status) }}
              </t-tag>
            </td>
            <td class="database-backup__mono">{{ r.filename || '-' }}</td>
            <td class="database-backup__detail">{{ r.error || '-' }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <t-dialog
      v-model:visible="restoreDialogVisible"
      :header="t('system.databaseBackup.restore.title')"
      width="560px"
      :confirm-btn="{ content: t('system.databaseBackup.restore.confirm'), theme: 'danger' }"
      :cancel-btn="t('system.databaseBackup.restore.cancel')"
      :confirm-loading="restoreSubmitting"
      :close-on-overlay-click="!restoreSubmitting"
      @confirm="confirmRestore"
    >
      <div class="database-backup__restore">
        <p class="database-backup__restore-warning">{{ t('system.databaseBackup.restore.warning') }}</p>
        <ul class="database-backup__restore-list">
          <li>{{ t('system.databaseBackup.restore.point1') }}</li>
          <li>{{ t('system.databaseBackup.restore.point2') }}</li>
          <li>{{ t('system.databaseBackup.restore.point3') }}</li>
        </ul>
        <p class="database-backup__restore-file">
          <span>{{ t('system.databaseBackup.restore.target') }}</span>
          <code>{{ restoreTarget?.name }}</code>
        </p>
        <t-checkbox v-model="restoreAck">
          {{ t('system.databaseBackup.restore.ack') }}
        </t-checkbox>
      </div>
    </t-dialog>
  </section>
</template>

<style scoped>
.database-backup {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.database-backup__alert {
  margin-bottom: 0;
}

.database-backup__card {
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  padding: 16px 20px 20px;
}

.database-backup__card-head {
  display: flex;
  align-items: baseline;
  gap: 8px;
  margin-bottom: 12px;
}

.database-backup__card-head h3 {
  margin: 0;
  font-size: var(--app-text-lg);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.database-backup__dirty {
  font-size: var(--app-text-sm);
  color: var(--td-warning-color);
}

.database-backup__count {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.database-backup__form {
  display: flex;
  flex-direction: column;
}

.database-backup__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  padding: 10px 0;
  border-bottom: 1px dashed var(--td-component-stroke);
}

.database-backup__row:last-child {
  border-bottom: none;
}

.database-backup__row--meta {
  padding-bottom: 0;
}

.database-backup__label > span {
  font-size: var(--app-text-base);
  color: var(--td-text-color-primary);
}

.database-backup__hint {
  margin: 2px 0 0;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
  max-width: 620px;
}

.database-backup__hint--warn {
  color: var(--td-warning-color);
}

.database-backup__pre-latest {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 6px;
  text-align: right;
}

.database-backup__next {
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
}

.database-backup__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 16px;
}

.database-backup__error {
  margin: 12px 0 0;
  font-size: var(--app-text-sm);
  color: var(--td-error-color);
}

.database-backup__empty {
  padding: 20px 0;
  text-align: center;
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
}

.database-backup__table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-md);
}

.database-backup__table th {
  text-align: left;
  font-weight: 500;
  color: var(--td-text-color-secondary);
  padding: 8px 10px;
  border-bottom: 1px solid var(--td-component-stroke);
  white-space: nowrap;
}

.database-backup__table td {
  padding: 10px;
  border-bottom: 1px solid var(--td-component-stroke);
  color: var(--td-text-color-primary);
  vertical-align: top;
}

.database-backup__table tr:last-child td {
  border-bottom: none;
}

.database-backup__mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: var(--app-text-sm);
  word-break: break-all;
}

.database-backup__ops {
  white-space: nowrap;
}

.database-backup__detail {
  max-width: 360px;
  word-break: break-word;
  color: var(--td-text-color-secondary);
}

.database-backup__restore-warning {
  margin: 0 0 8px;
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-error-color);
}

.database-backup__restore-list {
  margin: 0 0 12px;
  padding-left: 18px;
  font-size: var(--app-text-md);
  line-height: 1.7;
  color: var(--td-text-color-secondary);
}

.database-backup__restore-file {
  margin: 0 0 12px;
  font-size: var(--app-text-md);
  display: flex;
  gap: 8px;
  align-items: baseline;
}

.database-backup__restore-file code {
  font-family: ui-monospace, monospace;
  font-size: var(--app-text-sm);
  word-break: break-all;
}
</style>
