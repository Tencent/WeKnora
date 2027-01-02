/** True when nginx's skill-upload location (256MB) applies, not the knowledge 50MB cap. */
export function isSkillBundleUploadUrl(url: string | undefined): boolean {
  if (!url) return false
  const path = url.split('?')[0].replace(/\/+$/, '')
  return /(?:^|\/)api\/v1\/skills\/catalog$/.test(path)
    || /(?:^|\/)api\/v1\/sandbox-configs\/[^/]+\/skills$/.test(path)
    || /(?:^|\/)skills\/catalog$/.test(path)
    || /(?:^|\/)sandbox-configs\/[^/]+\/skills$/.test(path)
}

/**
 * Backend inline chat attachment and request-body limits.
 * Mirrors internal/handler/session/qa.go (maxAttachmentUploadsPerRequest,
 * maxAttachmentUploadTotalBytes, maxQARequestBodyBytes) and
 * internal/handler/upload_limit.go (embedChatJSONMaxBytes).
 */
export const CHAT_INLINE_ATTACHMENT_MAX_COUNT = 5
export const CHAT_INLINE_ATTACHMENT_TOTAL_MB = 100
export const CHAT_INLINE_ATTACHMENT_TOTAL_BYTES = CHAT_INLINE_ATTACHMENT_TOTAL_MB * 1024 * 1024
export const CHAT_REQUEST_BODY_MAX_BYTES =
  Math.floor((CHAT_INLINE_ATTACHMENT_TOTAL_BYTES * 4) / 3) + 2 * 1024 * 1024
export const CHAT_REQUEST_BODY_MAX_MB = Math.floor(CHAT_REQUEST_BODY_MAX_BYTES / (1024 * 1024))

function positiveMegabytes(value: unknown, fallback: number): number {
  const n = typeof value === 'number' ? value : Number(value)
  return Number.isFinite(n) && n > 0 ? n : fallback
}

/** Read MAX_FILE_SIZE_MB from runtime config or build-time env, falling back to 50MB. */
export function getRuntimeMaxFileSizeMB(): number {
  const runtime = typeof window !== 'undefined'
    ? (window as Window & { __RUNTIME_CONFIG__?: { MAX_FILE_SIZE_MB?: unknown } }).__RUNTIME_CONFIG__?.MAX_FILE_SIZE_MB
    : undefined
  const viteEnv = (import.meta as { env?: Record<string, unknown> }).env?.VITE_MAX_FILE_SIZE_MB
  return positiveMegabytes(runtime ?? viteEnv, 50)
}

/** Effective per-file limit for inline chat attachments (never exceeds the 100 MiB total budget). */
export function getChatInlineAttachmentMaxFileSizeMB(): number {
  return Math.min(getRuntimeMaxFileSizeMB(), CHAT_INLINE_ATTACHMENT_TOTAL_MB)
}

/** Allocation-free UTF-8 byte length counter (handles surrogate pairs). */
export function utf8ByteLength(str: string): number {
  let bytes = 0
  for (let i = 0; i < str.length; i++) {
    const code = str.charCodeAt(i)
    if (code <= 0x7f) {
      bytes += 1
    } else if (code <= 0x7ff) {
      bytes += 2
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < str.length) {
      const next = str.charCodeAt(i + 1)
      if (next >= 0xdc00 && next <= 0xdfff) {
        bytes += 4
        i++
      } else {
        bytes += 3
      }
    } else {
      bytes += 3
    }
  }
  return bytes
}

export function exceedsChatRequestBodyLimit(
  serializedBody: string,
  maxBytes = CHAT_REQUEST_BODY_MAX_BYTES,
): boolean {
  if (serializedBody.length > maxBytes) return true
  if (serializedBody.length * 3 <= maxBytes) return false
  return utf8ByteLength(serializedBody) > maxBytes
}

export interface EmbedChatAttachmentValidationInput {
  query?: string
  imageFiles?: ReadonlyArray<Pick<File, 'size' | 'name'>>
  attachmentFiles?: ReadonlyArray<Pick<File, 'size' | 'name'>>
}

export type EmbedChatAttachmentValidationResult =
  | { ok: true }
  | {
    ok: false
    reason: 'single_file_too_large' | 'attachments_total_too_large' | 'payload_too_large'
    limitMB: number
  }

/** Estimate JSON body bytes for inline base64 images and attachments before encoding. */
export function estimateChatInlineBodyBytes(params: EmbedChatAttachmentValidationInput): number {
  let total = 1024 + utf8ByteLength(params.query || '')
  for (const file of params.imageFiles || []) {
    total += Math.ceil(file.size / 3) * 4 + 128 + utf8ByteLength(file.name || '')
  }
  for (const file of params.attachmentFiles || []) {
    total += Math.ceil(file.size / 3) * 4 + 128 + utf8ByteLength(file.name || '')
  }
  return total
}

/** Validate embed inline attachments against per-file, total, and encoded-body limits. */
export function validateEmbedChatAttachments(
  params: EmbedChatAttachmentValidationInput,
): EmbedChatAttachmentValidationResult {
  const attachmentFiles = params.attachmentFiles || []
  const singleMaxMB = getChatInlineAttachmentMaxFileSizeMB()
  const singleMaxBytes = singleMaxMB * 1024 * 1024
  let totalAttachmentBytes = 0
  for (const file of attachmentFiles) {
    if (file.size > singleMaxBytes) {
      return { ok: false, reason: 'single_file_too_large', limitMB: singleMaxMB }
    }
    totalAttachmentBytes += file.size
  }
  if (totalAttachmentBytes > CHAT_INLINE_ATTACHMENT_TOTAL_BYTES) {
    return {
      ok: false,
      reason: 'attachments_total_too_large',
      limitMB: CHAT_INLINE_ATTACHMENT_TOTAL_MB,
    }
  }
  if (estimateChatInlineBodyBytes(params) > CHAT_REQUEST_BODY_MAX_BYTES) {
    return {
      ok: false,
      reason: 'payload_too_large',
      limitMB: CHAT_REQUEST_BODY_MAX_MB,
    }
  }
  return { ok: true }
}
