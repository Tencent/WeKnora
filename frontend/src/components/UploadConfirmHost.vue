<script setup lang="ts">
import { watch } from 'vue'
import { useAuthStore } from '@/stores/auth'
import UploadConfirmDialog from '@/views/knowledge/components/UploadConfirmDialog.vue'
import { useUploadConfirmStore } from '@/stores/uploadConfirm'

const uploadConfirmStore = useUploadConfirmStore()
const auth = useAuthStore()
watch([() => auth.user?.id, () => auth.effectiveTenantId], () => {
  if (uploadConfirmStore.visible) uploadConfirmStore.rejectConfirm()
}, { flush: 'sync' })

const handleConfirm = (payload: Parameters<typeof uploadConfirmStore.resolveConfirm>[0]) => {
  uploadConfirmStore.resolveConfirm(payload)
}

const handleCancel = () => {
  uploadConfirmStore.rejectConfirm()
}
</script>

<template>
  <UploadConfirmDialog
    v-model:visible="uploadConfirmStore.visible"
    :mode="uploadConfirmStore.mode"
    :kb-info="uploadConfirmStore.kbInfo"
    :files="uploadConfirmStore.files"
    :preflight="uploadConfirmStore.preflight"
    :urls="uploadConfirmStore.urls"
    :tag-ids="uploadConfirmStore.tagIds"
    :manual-preview="uploadConfirmStore.manual"
    :reparse-preview="uploadConfirmStore.reparse"
    :accept-file-types="uploadConfirmStore.acceptFileTypes"
    :supported-file-types="uploadConfirmStore.supportedFileTypes"
    :target-folder="uploadConfirmStore.targetFolder"
    :folder-options="uploadConfirmStore.folderOptions"
    @confirm="handleConfirm"
    @cancel="handleCancel"
  />
</template>
