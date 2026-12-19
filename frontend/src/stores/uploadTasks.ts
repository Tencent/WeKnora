import { defineStore } from 'pinia'
import SparkMD5 from 'spark-md5'
import { batchQueryKnowledge, checkKnowledgeFileExists, uploadKnowledgeFile } from '@/api/knowledge-base/index'
import { useAuthStore } from './auth'
import type { KnowledgeStatusRow } from './uploadQueue'
import { createUploadTasks } from './uploadTasksCore'

export type { UploadBatch } from './uploadQueue'
export type { EnqueueUploadsInput } from './uploadTasksCore'

/**
 * Incrementally computes the MD5 hex digest of a File, reading it in slices
 * so large files never load fully into memory. The server deduplicates
 * knowledge files by the same MD5 (calculateFileHash in
 * internal/application/service/knowledge_util.go), so this digest is what the
 * upload pre-check compares against.
 */
async function fileMD5(file: File, chunkSize = 2 * 1024 * 1024): Promise<string> {
  const spark = new SparkMD5.ArrayBuffer()
  let offset = 0
  while (offset < file.size) {
    const slice = file.slice(offset, Math.min(offset + chunkSize, file.size))
    spark.append(await slice.arrayBuffer())
    // Yield to the event loop between slices so progress events and the UI
    // stay responsive while hashing a large file.
    offset += slice.size
    await new Promise<void>(resolve => setTimeout(resolve, 0))
  }
  return spark.end()
}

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
      // Upload pre-check: skip files the knowledge base already has before a
      // single byte is sent. The server deduplicates on the same MD5 + KB +
      // file type (checkKnowledgeFileExists hits CheckKnowledgeExists), so a
      // duplicate here is the same verdict the upload would have returned.
      const fileHash = await fileMD5(payload.file)
      const pre = await checkKnowledgeFileExists(batch.kbId, {
        file_hash: fileHash,
        file_name: payload.fileName || payload.file.name,
      }).catch(() => null)
      if (pre?.data?.exists) {
        // Shape mirrors the server's 409 duplicate_file rejection so the
        // queue's existing duplicate branch classifies it the same way.
        throw { code: 'duplicate_file', data: { id: pre.data.knowledge_id } }
      }
      return uploadKnowledgeFile(
        batch.kbId,
        {
          file: payload.file,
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
      window.dispatchEvent(new CustomEvent('knowledgeFileUploaded', { detail: { kbId, settled } }))
    },
    owner: [() => auth.user?.id, () => auth.effectiveTenantId],
  })
})
