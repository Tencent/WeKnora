<script setup lang="ts">
import { ref, watch } from 'vue'
import { requireKBContentWrite } from '@/api/knowledge-base/index'
import { MessagePlugin } from 'tdesign-vue-next'
import { useAuthStore } from '@/stores/auth'
import UploadConfirmDialog from '@/views/knowledge/components/UploadConfirmDialog.vue'
import { useUploadConfirmStore } from '@/stores/uploadConfirm'

const uploadConfirmStore = useUploadConfirmStore()
const auth = useAuthStore()
watch([() => auth.user?.id, () => auth.effectiveTenantId], () => {
  if (uploadConfirmStore.visible) uploadConfirmStore.rejectConfirm()
}, { flush: 'sync' })

const checkingPermission = ref(false)
const handleConfirm = async (payload: Parameters<typeof uploadConfirmStore.resolveConfirm>[0]) => {
  if (checkingPermission.value) return
  checkingPermission.value = true
  const kb = uploadConfirmStore.kbInfo
  const owner = `${auth.user?.id}:${auth.effectiveTenantId}`
  try {
    await requireKBContentWrite(kb?.id || payload.manual?.kbId || '')
    if (!uploadConfirmStore.visible || uploadConfirmStore.kbInfo !== kb || owner !== `${auth.user?.id}:${auth.effectiveTenantId}`) return
    uploadConfirmStore.resolveConfirm(payload)
  } catch {
    MessagePlugin.warning('当前账号没有此知识库的上传或编辑权限，请联系空间管理员')
    if (uploadConfirmStore.kbInfo === kb) uploadConfirmStore.rejectConfirm()
    window.dispatchEvent(new CustomEvent('kbContentPermissionChanged', { detail: { kbId: kb?.id } }))
  } finally {
    checkingPermission.value = false
  }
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
