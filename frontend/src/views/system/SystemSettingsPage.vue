<template>
  <div class="system-settings-page">
    <header>
      <RouterLink to="/portal"><t-icon name="chevron-left" />{{ t('portal.admin.back') }}</RouterLink>
      <div class="system-settings-page__account"><UserMenu /></div>
    </header>
    <main><SystemSettings /></main>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import UserMenu from '@/components/UserMenu.vue'
import SystemSettings from './SystemSettings.vue'

const { t } = useI18n()
</script>

<style scoped lang="less">
.system-settings-page {
  min-height: 100vh;
  background: var(--td-bg-color-page);
  color: var(--td-text-color-primary);

  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-height: 64px;
    padding: 0 clamp(20px, 4vw, 56px);
    background: var(--td-bg-color-container);
    border-bottom: 1px solid var(--td-component-stroke);
  }

  header a {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--td-text-color-secondary);
    text-decoration: none;
    white-space: nowrap;
    flex-shrink: 0;
  }

  &__account {
    width: min(320px, 65vw);

    :deep(.user-dropdown) {
      top: 100%;
      bottom: auto;
      left: auto;
      right: 0;
      width: min(320px, calc(100vw - 40px));
      max-height: calc(100vh - 100px);
      overflow-y: auto;
      margin-top: 6px;
      margin-bottom: 0;
    }
  }

  main {
    max-width: 1480px;
    margin: 0 auto;
    padding: 32px clamp(20px, 4vw, 56px);
  }
}
</style>
