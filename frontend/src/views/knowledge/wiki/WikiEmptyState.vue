<template>
  <div class="wiki-empty-state">
    <t-loading v-if="loading" />
    <div v-else-if="icon" class="wiki-empty-icon">
      <t-icon :name="icon" :size="iconSize || '48px'" />
    </div>
    <p v-if="title" class="wiki-empty-title">{{ title }}</p>
    <p v-if="description" class="wiki-empty-desc">{{ description }}</p>
  </div>
</template>

<script setup lang="ts">
defineProps<{
  icon?: string
  iconSize?: string
  loading?: boolean
  title?: string
  description?: string
}>()
</script>

<style scoped lang="less">
.wiki-empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 60px 20px;
  text-align: center;
}

.wiki-empty-icon {
  width: 64px;
  height: 64px;
  border-radius: 50%;
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 16px;
  color: var(--td-text-color-placeholder);
}

.wiki-empty-title {
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--td-text-color-secondary);
  margin: 0 0 4px;
}

.wiki-empty-desc {
  font-size: var(--app-text-md);
  color: var(--td-text-color-placeholder);
  margin: 0;
}

</style>
