import { filesHaveSameContents } from './uploadVerification'
import { defineStore } from 'pinia'
import { requireKBContentWrite, batchQueryKnowledge, uploadKnowledgeFile, reparseKnowledge, listKnowledgeFiles, downKnowledgeDetails } from '@/api/knowledge-base/index'
import { useAuthStore } from './auth'
import type { KnowledgeStatusRow } from './uploadQueue'
import { createUploadTasks } from './uploadTasksCore'
import { invalidatePortalAssets } from './portalEvents'

export type { UploadBatch } from './uploadQueue'
export type { EnqueueUploadsInput } from './uploadTasksCore'

/**
 * Knowledge file uploads behind the floating progress panel
 * (components/upload-tasks/UploadTasksPanel.vue). Lives in a store rather than
 * the knowledge base page so uploads keep going, and stay visible, when the
 * user navigates elsewhere in the app. Behaviour is in uploadTasksCore.ts and
 * uploadQueue.ts; this file only connects it to the API and the page.
 */
export const useUploadTasksStore = defineStore('uploadTasks', () => {
  const auth = useAuthStore()

  return createUploadTasks({
    upload: async (batch, payload, onProgress, signal) => {
      const owner = `${auth.user?.id}:${auth.effectiveTenantId}`
      await requireKBContentWrite(batch.kbId)
      if (signal.aborted || owner !== `${auth.user?.id}:${auth.effectiveTenantId}`) {
        throw { status: 403, message: '上传所属账号或空间已切换，请重新选择文件' }
      }
      return uploadKnowledgeFile(
      batch.kbId,
      {
        file: payload.file,
        metadata: JSON.stringify({ knowhub_client_upload_id: payload.uploadId }),
        fileName: payload.fileName,
        tag_ids: batch.tagIds,
        process_config: batch.processConfig,
      },
      (event: { loaded?: number; total?: number; progress?: number }) => {
        onProgress(event.progress ?? (event.total ? (event.loaded ?? 0) / event.total : 0))
      },
      { signal },
      )
    },
    reparse: async (batch, id) => {
      const owner = `${auth.user?.id}:${auth.effectiveTenantId}`
      await requireKBContentWrite(batch.kbId)
      if (owner !== `${auth.user?.id}:${auth.effectiveTenantId}`) throw { status: 403, message: '账号或空间已切换' }
      return reparseKnowledge(id, { process_config: batch.processConfig })
    },
    verifyUpload: async (batch, payload) => {
      // Name/size alone are not identity. Compare the original bytes with the
      // downloaded candidate, using existing permission-checked APIs.
      const owner = `${auth.user?.id}:${auth.effectiveTenantId}`
      const assertOwner = () => {
        if (owner !== `${auth.user?.id}:${auth.effectiveTenantId}`) throw new Error('上传所属账号或空间已切换')
      }
      for (let page = 1; ; page++) {
        assertOwner()
        const result: any = await listKnowledgeFiles(batch.kbId, { page, page_size: 100, keyword: payload.file.name })
        if (!result?.success || !Array.isArray(result.data)) throw new Error('无法核实服务端保存结果，请稍后重试')
        assertOwner()
        for (const row of result.data) {
          if (row.file_size !== payload.file.size || row.file_name !== payload.file.name) continue
          const intendedPath = (payload.fileName || payload.file.name).split('/').slice(0, -1).join('/')
          if ((row.folder_path || '') !== intendedPath) continue
          assertOwner()
          const saved = await downKnowledgeDetails(row.id)
          assertOwner()
          if (await filesHaveSameContents(payload.file, saved)) {
            const metadata = typeof row.metadata === 'string' ? JSON.parse(row.metadata) : row.metadata
            return { ...row, verification: payload.uploadId && metadata?.knowhub_client_upload_id === payload.uploadId ? 'uploaded' : 'duplicate' }
          }
        }
        if (result.data.length < 100) throw new Error('尚未找到已保存记录，请稍后重试核实；为避免重复入库，暂不重新发送文件')
      }
    },
    queryStatus: async (kbId, knowledgeIds) => {
      const query = knowledgeIds.map(id => `ids=${encodeURIComponent(id)}`).join('&')
      try {
        const result: any = await batchQueryKnowledge(query, kbId)
        return result?.success && Array.isArray(result.data) ? (result.data as KnowledgeStatusRow[]) : null
      } catch {
        return null
      }
    },
    emitListRefresh: (kbId, settled) => {
      invalidatePortalAssets()
      window.dispatchEvent(new CustomEvent('knowledgeFileUploaded', { detail: { kbId, settled } }))
    },
    owner: [() => auth.user?.id, () => auth.effectiveTenantId],
  })
})
