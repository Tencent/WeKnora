<script setup lang="ts">
import { provide } from 'vue'
import { workspace, type Workspace, type Tab } from './workspace'
import Retrieval from './Retrieval.vue'
import Cases from './Cases.vue'
import Evaluations from './Evaluations.vue'
const props = defineProps<{ workspace: Workspace; tab: Tab }>()
provide(workspace, props.workspace)
</script>
<template>
  <Retrieval v-if="tab === 'probe'" />
  <Cases v-else-if="tab === 'cases'" />
  <Evaluations v-else />
</template>
