<template>
  <div :class="[
    'submenu_item',
    !batchMode && activePath === item.path ? 'submenu_item_active' : '',
    batchMode && selectedIds.includes(item.id) ? 'submenu_item_selected' : '',
    batchMode ? 'submenu_item_batch' : '',
    menuOpen ? 'submenu_item--menu-open' : '',
    showUnread ? 'submenu_item--unread' : '',
  ]" @mouseenter="emit('hover-in')" @mouseleave="emit('hover-out')"
    @click="batchMode ? emit('toggle-select') : emit('navigate')">
    <t-checkbox v-if="batchMode" class="batch-checkbox" :checked="selectedIds.includes(item.id)" @click.stop
      @change="emit('toggle-select')" />
    <form v-if="titleEditing" class="session-title-edit" @submit.prevent="submitTitleEdit" @click.stop>
      <input ref="titleInputRef" v-model="titleDraft" class="session-title-edit__input"
        :maxlength="SESSION_TITLE_MAX_LENGTH" @keydown.esc.prevent="cancelTitleEdit" @blur="submitTitleEdit" />
    </form>
    <span v-else class="submenu_title" :class="batchMode ? 'submenu_title--batch' : ''" :title="item.title">
      <t-icon v-if="item.is_pinned" name="pin" class="submenu_pin_icon" />
      <span ref="titleTextRef" class="submenu_title-text">{{ item.title }}</span>
      <span v-if="apiOwnerTag" class="session-owner-tag" :class="`session-owner-tag--${apiOwnerTag.kind}`"
        :title="apiOwnerTag.full">{{ apiOwnerTag.label }}</span>
    </span>
    <div v-if="!batchMode || hasBadge" class="session-row-menu-wrap"
      :class="{ 'session-row-menu-wrap--badge': hasBadge }" @click.stop>
      <span v-if="running" class="session-row-badge session-running-indicator" role="status"
        :aria-label="t('menu.sessionInProgress')" :title="t('menu.sessionInProgress')">
        <span class="session-running-indicator__spinner" aria-hidden="true" />
      </span>
      <span v-else-if="showUnread" class="session-row-badge session-unread-indicator" role="status"
        :aria-label="t('menu.sessionUnread')" :title="t('menu.sessionUnread')">
        <span class="session-unread-indicator__dot" aria-hidden="true" />
      </span>
      <span v-else-if="item.parent_session_id" class="session-row-badge session-fork-indicator" role="img" aria-label="由其他会话分叉而来">
        <t-icon name="git-branch" class="submenu_fork_icon" />
      </span>
      <t-popup v-if="!batchMode" v-model:visible="menuOpen" :overlay-class-name="menuOverlayClass" trigger="click" destroy-on-close
        placement="bottom-right" @visible-change="onMenuVisibleChange">
        <button ref="menuTrigger" type="button" class="menu-more-wrap" :aria-label="t('chatHeader.moreActions')" aria-haspopup="menu" :aria-expanded="menuOpen"
          @keydown.esc="dismissMenu" @click.stop>
          <t-icon name="ellipsis" class="menu-more" />
        </button>
        <template #content>
          <div class="card-menu" @click.stop @keydown.esc="dismissMenu">
            <template v-if="menuMode === 'menu'">
              <template v-for="(option, index) in menuOptions" :key="option.value">
                <div v-if="shouldShowDividerBefore(option.value, index)" class="session-action-menu__divider" />
                <button type="button" class="card-menu-item"
                  :class="{ danger: option.theme === 'error' }" @click="handleMenuClick(option)">
                  <component :is="option.prefixIcon" v-if="option.prefixIcon" class="icon" />
                  <span>{{ option.content }}</span>
                </button>
              </template>
            </template>

            <div v-else class="session-action-confirm">
              <div class="session-action-confirm__title">
                {{ menuMode === 'clear' ? t('chatHeader.clearConfirmTitle') : t('chatHeader.deleteConfirmTitle') }}
              </div>
              <div class="session-action-confirm__body">
                {{ menuMode === 'clear' ? t('chatHeader.clearConfirmBody') : t('chatHeader.deleteConfirmBody') }}
              </div>
              <div class="session-action-confirm__footer">
                <button type="button" class="session-action-confirm__btn" @click="backToMenu">
                  {{ t('common.cancel') }}
                </button>
                <button type="button" class="session-action-confirm__btn is-danger" @click="confirmDangerAction">
                  {{ menuMode === 'clear' ? t('common.clear') : t('common.delete') }}
                </button>
              </div>
            </div>
          </div>
        </template>
      </t-popup>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { normalizeSessionTitleDraft, SESSION_TITLE_MAX_LENGTH } from './sessionTitleEdit'
import { useSessionTitleMotion } from '@/composables/useSessionTitleMotion'

interface SessionMenuOption {
  content: string
  value: string
  theme?: 'default' | 'success' | 'warning' | 'error' | 'primary'
  prefixIcon?: any
}

type MenuMode = 'menu' | 'clear' | 'delete'

const props = defineProps<{
  item: { id: string; path: string; title: string; is_pinned?: boolean; user_id?: string; parent_session_id?: string }
  batchMode: boolean
  activePath: string
  selectedIds: string[]
  menuOptions: SessionMenuOption[]
  running?: boolean
  unread?: boolean
  /** 渠道文件夹下的会话（样式与聊天区会话共用文案列对齐） */
  nested?: boolean
}>()

const emit = defineEmits<{
  (e: 'navigate'): void
  (e: 'toggle-select'): void
  (e: 'menu-click', data: { value: string }): void
  (e: 'rename-submit', data: { title: string }): void
  (e: 'hover-in'): void
  (e: 'hover-out'): void
}>()

const { t } = useI18n()

const menuOpen = ref(false)
const menuTrigger = ref<HTMLButtonElement | null>(null)
const menuMode = ref<MenuMode>('menu')
const titleEditing = ref(false)
const titleDraft = ref('')
const titleInputRef = ref<HTMLInputElement | null>(null)
const titleTextRef = ref<HTMLElement | null>(null)
useSessionTitleMotion(titleTextRef, () => props.item.id, () => props.item.title)

const showUnread = computed(() => Boolean(props.unread) && !props.running && props.activePath !== props.item.path)
const hasBadge = computed(() => Boolean(props.running || showUnread.value || props.item.parent_session_id))

const menuOverlayClass = computed(() => (
  menuMode.value === 'menu'
    ? 'card-more session-action-menu-popup'
    : 'card-more session-action-menu-popup is-confirm'
))

/**
 * API/渠道会话的 owner 是合成主体（api_external_user:<tenant>:<EMP_ID> /
 * api_tenant_key:<tenant>:<keyID>），不是真实账号。为方便管理员稽核"这条是谁的"，
 * 在标题旁渲染一个小徽标：外部员工会话取 sub（可读标识），平台 key 会话标 generic。
 * 普通账号会话（user_id 为空或为真实用户 UUID）不显示。
 */
interface ApiOwnerTag { kind: 'user' | 'key'; label: string; full: string }
const API_EXTERNAL_USER_PREFIX = 'api_external_user:'
const API_TENANT_KEY_PREFIX = 'api_tenant_key:'

const apiOwnerTag = computed<ApiOwnerTag | null>(() => {
  const uid = props.item.user_id || ''
  if (uid.startsWith(API_EXTERNAL_USER_PREFIX)) {
    const tail = uid.slice(API_EXTERNAL_USER_PREFIX.length)
    const segments = tail.split(':').filter(Boolean)
    const label = segments.length ? segments[segments.length - 1] : tail
    return label ? { kind: 'user', label, full: uid } : null
  }
  if (uid.startsWith(API_TENANT_KEY_PREFIX)) {
    return { kind: 'key', label: 'API', full: uid }
  }
  return null
})

function dismissMenu(event: KeyboardEvent): void {
  if (!menuOpen.value) return
  event.preventDefault()
  event.stopPropagation()
  menuOpen.value = false
  menuMode.value = 'menu'
  nextTick(() => menuTrigger.value?.focus())
}

const onMenuVisibleChange = (visible: boolean): void => {
  if (!visible) menuMode.value = 'menu'
}

const backToMenu = (): void => {
  menuMode.value = 'menu'
}

const shouldShowDividerBefore = (value: string, index: number): boolean => {
  if (index === 0) return false
  return value === 'clearMessages'
}

const startTitleEdit = (): void => {
  menuOpen.value = false
  menuMode.value = 'menu'
  titleDraft.value = props.item.title || ''
  titleEditing.value = true
  nextTick(() => {
    titleInputRef.value?.focus()
    titleInputRef.value?.select()
  })
}

const cancelTitleEdit = (): void => {
  titleEditing.value = false
  titleDraft.value = ''
}

const submitTitleEdit = (): void => {
  // Enter 会先触发 form submit，随后 input blur 再进一次；必须同步退出编辑态防重入。
  if (!titleEditing.value) return
  const nextTitle = normalizeSessionTitleDraft(titleDraft.value)
  const currentTitle = normalizeSessionTitleDraft(props.item.title || '')
  titleEditing.value = false
  titleDraft.value = ''
  if (!nextTitle || nextTitle === currentTitle) return
  emit('rename-submit', { title: nextTitle })
}

const handleMenuClick = (option: SessionMenuOption): void => {
  if (option.value === 'rename') {
    startTitleEdit()
    return
  }
  if (option.value === 'clearMessages') {
    menuMode.value = 'clear'
    return
  }
  if (option.value === 'delete') {
    menuMode.value = 'delete'
    return
  }
  menuOpen.value = false
  menuMode.value = 'menu'
  emit('menu-click', { value: option.value })
}

const confirmDangerAction = (): void => {
  const value = menuMode.value === 'clear' ? 'clearMessages' : 'delete'
  menuOpen.value = false
  menuMode.value = 'menu'
  emit('menu-click', { value })
}
</script>

<style scoped lang="less">
.submenu_item {
  position: relative;
}

.session-running-indicator {
  color: var(--td-brand-color);
}

.session-running-indicator__spinner {
  display: block;
  box-sizing: border-box;
  width: 12px;
  height: 12px;
  border: 1.5px solid var(--td-component-stroke);
  border-top-color: currentColor;
  border-radius: 50%;
  animation: wk-spin 0.8s linear infinite;
}

@media (prefers-reduced-motion: reduce) {
  .session-running-indicator__spinner {
    animation: none;
  }
}

.session-unread-indicator__dot {
  display: block;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--td-brand-color);
}

.submenu_item--unread .submenu_title-text {
  font-weight: 500;
}

.session-row-menu-wrap {
  position: relative;
  // The sidebar resize handle uses z-index:10 and a 52px-wide pointer hotspot.
  // Keep this small interactive target clickable instead of starting a resize.
  z-index: 20;
  flex: 0 0 0;
  width: 0;
  min-width: 0;
  opacity: 0;
  pointer-events: none;
}

// A status badge (running / unread / fork) and the "more" button share one
// 24px slot, so hovering swaps them in place instead of reflowing the title.
.session-row-menu-wrap--badge {
  flex-basis: 24px;
  width: 24px;
  height: 24px;
  opacity: 1;
  pointer-events: auto;

  .menu-more-wrap { opacity: 0; }
}

.submenu_item_batch .session-row-menu-wrap--badge { pointer-events: none; }

.session-row-badge {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
  transition: opacity var(--app-motion-base) ease;
}

.session-fork-indicator .submenu_fork_icon { font-size: var(--app-text-sm); }

.submenu_item:hover,
.submenu_item:focus-within,
.submenu_item--menu-open {
  .session-row-menu-wrap {
    flex-basis: 24px;
    width: 24px;
    opacity: 1;
    pointer-events: auto;
  }
}

.submenu_item:not(.submenu_item_batch) {
  &:hover, &:focus-within, &.submenu_item--menu-open {
    .session-row-menu-wrap--badge .menu-more-wrap { opacity: 1; }
  }
}

@media (hover: hover) {
  .submenu_item:not(.submenu_item_batch) {
    &:hover, &:focus-within, &.submenu_item--menu-open {
      .session-row-badge { opacity: 0; }
    }
  }
}

@media (hover: none) {
  .session-row-menu-wrap {
    flex-basis: 24px;
    width: 24px;
    opacity: 1;
    pointer-events: auto;
  }
  .submenu_item:not(.submenu_item_batch) {
    .session-fork-indicator { display: none; }
    .session-row-menu-wrap--badge .menu-more-wrap { opacity: 1; }
  }
  // The "more" button never hides on touch, so the badge sits beside it.
  .session-row-menu-wrap--badge {
    display: flex;
    align-items: center;
    flex-basis: auto;
    width: auto;
  }
  .session-row-badge:not(.session-fork-indicator) {
    position: static;
    flex: 0 0 16px;
    height: 24px;
  }
}

.session-title-edit {
  flex: 1 1 auto;
  min-width: 0;
}

.session-title-edit__input {
  width: 100%;
  height: 26px;
  padding: 0 8px;
  border: 1px solid var(--td-brand-color);
  border-radius: 5px;
  color: var(--td-text-color-primary);
  background: var(--td-bg-color-container);
  font-size: var(--app-text-base);
  line-height: 24px;
  outline: none;
  box-shadow: 0 0 0 2px var(--td-brand-color-light);
}

.menu-more-wrap {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 0;
  border-radius: 5px;
  color: inherit;
  background: transparent;
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }
}

// 合成 owner（api_external_user / api_tenant_key）会话的"提问人"徽标。
// 父级 .submenu_title 是 flex，故必须 flex:0 0 auto，标题省略号只压缩标题文本。
.session-owner-tag {
  flex: 0 0 auto;
  margin-left: 8px;
  max-width: 108px;
  height: 16px;
  padding: 0 6px;
  box-sizing: border-box;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  font-size: var(--app-text-xs);
  line-height: 15px;
  font-weight: 400;
  border-radius: var(--app-radius-xs);

  &--user {
    color: var(--td-brand-color);
    background: var(--td-brand-color-light);
    border: 0.5px solid var(--td-brand-color-light-active);
  }

  &--key {
    color: var(--td-text-color-secondary);
    background: var(--td-bg-color-container-hover);
    border: 0.5px solid var(--td-component-stroke);
  }
}
</style>

<style lang="less">
.card-more.session-action-menu-popup {
  z-index: 3000 !important;

  &.is-confirm .t-popup__content {
    padding: 12px !important;
    width: 260px !important;
    min-width: 260px !important;
  }
}

.session-action-menu__divider {
  height: 1px;
  margin: 2px 6px;
  background: var(--td-component-stroke);
}

.session-action-confirm {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 236px;
}

.session-action-confirm__title {
  margin: 0;
  color: var(--td-text-color-primary);
  font-size: var(--app-text-base);
  font-weight: 600;
  line-height: 20px;
}

.session-action-confirm__body {
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-base);
  line-height: 1.5;
  word-break: break-word;
}

.session-action-confirm__footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 2px;
}

.session-action-confirm__btn {
  min-width: 60px;
  height: 30px;
  padding: 0 12px;
  border: 0.5px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  color: var(--td-text-color-primary);
  background: var(--td-bg-color-container);
  font-size: var(--app-text-base);
  line-height: 28px;
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease, border-color var(--app-motion-fast) ease;

  &:hover:not(:disabled) {
    background: var(--td-bg-color-container-hover);
  }

  &.is-danger {
    border-color: transparent;
    color: #fff;
    background: var(--td-error-color-6);

    &:hover:not(:disabled) {
      background: var(--td-error-color-5);
    }
  }
}

</style>
