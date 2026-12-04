import { shouldRejectKnowledgeFileType } from '../../../utils/fileTypeVerification'
import { isFileSizeOverLimit, MAX_FILE_SIZE_BYTES } from '../../../utils/uploadLimits'

export interface UploadPreflight {
  originalFiles: File[]
  /** User-removed files retained as cancelled when the batch is confirmed. */
  cancelledFiles?: File[]
  rejectedFiles: RejectedUploadFile[]
}

export const uploadRejectLabels: Record<UploadFileRejectReason, string> = {
  no_engine: '无可用解析引擎', engine_unavailable: '解析引擎列表加载失败，请重选文件重试',
  unsupported_type: '不支持的文件格式', oversize: '文件超过大小限制',
  hidden: '隐藏文件', video_filtered: '不支持的视频文件',
  office_encrypted: 'Office 打开密码保护', drm: 'DRM 权限保护',
}

export const UPLOAD_VIDEO_EXTENSIONS = ['mp4', 'mov', 'avi', 'mkv', 'webm', 'wmv', 'flv']

export function getUploadFileExt(file: File): string {
  const dot = file.name.lastIndexOf('.')
  if (dot < 0) return ''
  return file.name.substring(dot + 1).toLowerCase()
}

export function getUploadFileKey(file: File): string {
  const path = (file as File & { webkitRelativePath?: string }).webkitRelativePath || ''
  return `${path || file.name}\0${file.size}`
}

export interface FilterUploadFilesOptions {
  supportedFileTypes?: Set<string> | string[]
  fromFolder?: boolean
  maxFileSizeBytes?: number
}

export type UploadFileRejectReason =
  | 'no_engine'
  | 'engine_unavailable'
  | 'office_encrypted'
  | 'drm'
  | 'unsupported_type'
  | 'oversize'
  | 'hidden'
  | 'video_filtered'

export interface RejectedUploadFile {
  file: File
  reason: UploadFileRejectReason
  message?: string
}

export interface FilterUploadFilesResult {
  validFiles: File[]
  rejectedFiles: RejectedUploadFile[]
}

export interface UploadRejectionSummary {
  unsupportedTypeCount: number
  oversizeCount: number
  videoFilteredCount: number
  hiddenFileCount: number
}

export interface UploadRejectionNotice {
  key: 'knowledgeBase.filesSkippedNoEngine'
    | 'knowledgeBase.filesSkippedOversize'
    | 'knowledgeBase.filesSkippedMixed'
  params: Record<string, number>
}

export function summarizeUploadRejections(
  rejectedFiles: RejectedUploadFile[],
): UploadRejectionSummary {
  const summary: UploadRejectionSummary = {
    unsupportedTypeCount: 0,
    oversizeCount: 0,
    videoFilteredCount: 0,
    hiddenFileCount: 0,
  }
  for (const rejected of rejectedFiles) {
    switch (rejected.reason) {
      case 'no_engine':
      case 'unsupported_type': summary.unsupportedTypeCount++; break
      case 'oversize': summary.oversizeCount++; break
      case 'video_filtered': summary.videoFilteredCount++; break
      case 'hidden': summary.hiddenFileCount++; break
    }
  }
  return summary
}

export function getUploadRejectionNotice(
  summary: UploadRejectionSummary,
  maxFileSizeMB: number,
): UploadRejectionNotice | undefined {
  const { unsupportedTypeCount, oversizeCount } = summary
  if (oversizeCount > 0 && unsupportedTypeCount > 0) {
    return {
      key: 'knowledgeBase.filesSkippedMixed',
      params: {
        count: oversizeCount + unsupportedTypeCount,
        oversize: oversizeCount,
        unsupported: unsupportedTypeCount,
        size: maxFileSizeMB,
      },
    }
  }
  if (oversizeCount > 0) {
    return {
      key: 'knowledgeBase.filesSkippedOversize',
      params: { count: oversizeCount, size: maxFileSizeMB },
    }
  }
  if (unsupportedTypeCount > 0) {
    return {
      key: 'knowledgeBase.filesSkippedNoEngine',
      params: { count: unsupportedTypeCount },
    }
  }
  return undefined
}

export function filterUploadFiles(
  files: FileList | File[],
  options: FilterUploadFilesOptions = {},
): FilterUploadFilesResult {
  const list = Array.from(files)
  const dynamicTypesRaw = options.supportedFileTypes
    ? options.supportedFileTypes instanceof Set
      ? options.supportedFileTypes
      : new Set(options.supportedFileTypes)
    : undefined
  const dynamicTypes = dynamicTypesRaw

  const validFiles: File[] = []
  const rejectedFiles: RejectedUploadFile[] = []
  const maxFileSizeBytes = options.maxFileSizeBytes ?? MAX_FILE_SIZE_BYTES

  for (const file of list) {
    if (file.name.startsWith('.')) {
      rejectedFiles.push({ file, reason: 'hidden' })
      continue
    }
    if (options.fromFolder) {
      const relativePath = (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name
      if (relativePath.split('/').some(part => part.startsWith('.'))) {
        rejectedFiles.push({ file, reason: 'hidden' })
        continue
      }
    }

    const fileExt = getUploadFileExt(file)
    if (UPLOAD_VIDEO_EXTENSIONS.includes(fileExt)) {
      rejectedFiles.push({ file, reason: 'video_filtered' })
      continue
    }

    if (shouldRejectKnowledgeFileType(file.name, dynamicTypes)) {
      rejectedFiles.push({ file, reason: dynamicTypes && !shouldRejectKnowledgeFileType(file.name) ? 'no_engine' : 'unsupported_type' })
      continue
    }

    if (isFileSizeOverLimit(file, maxFileSizeBytes)) {
      rejectedFiles.push({ file, reason: 'oversize' })
      continue
    }

    validFiles.push(file)
  }

  return { validFiles, rejectedFiles }
}
