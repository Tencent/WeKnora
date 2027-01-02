import assert from 'node:assert/strict'
import test from 'node:test'

import {
  CHAT_INLINE_ATTACHMENT_TOTAL_BYTES,
  CHAT_REQUEST_BODY_MAX_BYTES,
  CHAT_REQUEST_BODY_MAX_MB,
  exceedsChatRequestBodyLimit,
  getChatInlineAttachmentMaxFileSizeMB,
  getRuntimeMaxFileSizeMB,
  isSkillBundleUploadUrl,
  validateEmbedChatAttachments,
} from './uploadLimit.ts'

test('skill catalog and sandbox skill uploads use the skill-bundle 413 path', () => {
  assert.equal(isSkillBundleUploadUrl('/api/v1/skills/catalog'), true)
  assert.equal(isSkillBundleUploadUrl('/api/v1/skills/catalog/'), true)
  assert.equal(isSkillBundleUploadUrl('/api/v1/skills/catalog?foo=1'), true)
  assert.equal(isSkillBundleUploadUrl('/api/v1/sandbox-configs/cfg-a/skills'), true)
  assert.equal(isSkillBundleUploadUrl('https://host/api/v1/sandbox-configs/cfg-a/skills'), true)
  assert.equal(isSkillBundleUploadUrl('skills/catalog'), true)
  assert.equal(isSkillBundleUploadUrl('sandbox-configs/cfg-a/skills'), true)
})

test('skill JSON subpaths stay on the knowledge-size 413 path', () => {
  assert.equal(isSkillBundleUploadUrl('/api/v1/skills/catalog/cat-1/install'), false)
  assert.equal(isSkillBundleUploadUrl('/api/v1/skills/catalog/cat-1'), false)
  assert.equal(isSkillBundleUploadUrl('/api/v1/sandbox-configs/cfg-a/skills/sk-1'), false)
  assert.equal(isSkillBundleUploadUrl('/api/v1/sandbox-configs/cfg-a/skills/sk-1/reinstall'), false)
})

test('knowledge and other API uploads stay on the knowledge-size 413 path', () => {
  assert.equal(isSkillBundleUploadUrl(undefined), false)
  assert.equal(isSkillBundleUploadUrl('/api/v1/knowledge'), false)
  assert.equal(isSkillBundleUploadUrl('/api/v1/knowledge-bases/kb-1/knowledge'), false)
  assert.equal(isSkillBundleUploadUrl('/api/v1/models/debug'), false)
})

function withRuntimeMaxFileSizeMB(value, fn) {
  const prevWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  if (value === undefined) {
    Reflect.deleteProperty(globalThis, 'window')
  } else {
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { __RUNTIME_CONFIG__: { MAX_FILE_SIZE_MB: value } },
    })
  }
  try {
    return fn()
  } finally {
    if (prevWindow) Object.defineProperty(globalThis, 'window', prevWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
}

test('chat inline body constants mirror backend limits', () => {
  assert.equal(CHAT_INLINE_ATTACHMENT_TOTAL_BYTES, 100 * 1024 * 1024)
  assert.equal(CHAT_REQUEST_BODY_MAX_BYTES, 141907285)
  assert.equal(CHAT_REQUEST_BODY_MAX_MB, 135)
})

test('runtime and inline attachment limits respect MAX_FILE_SIZE_MB and 100 MiB cap', () => {
  withRuntimeMaxFileSizeMB(undefined, () => {
    assert.equal(getRuntimeMaxFileSizeMB(), 50)
    assert.equal(getChatInlineAttachmentMaxFileSizeMB(), 50)
  })
  withRuntimeMaxFileSizeMB(20, () => {
    assert.equal(getRuntimeMaxFileSizeMB(), 20)
    assert.equal(getChatInlineAttachmentMaxFileSizeMB(), 20)
  })
  withRuntimeMaxFileSizeMB(500, () => {
    assert.equal(getRuntimeMaxFileSizeMB(), 500)
    assert.equal(getChatInlineAttachmentMaxFileSizeMB(), 100)
  })
  withRuntimeMaxFileSizeMB('invalid', () => {
    assert.equal(getRuntimeMaxFileSizeMB(), 50)
    assert.equal(getChatInlineAttachmentMaxFileSizeMB(), 50)
  })
})

test('exceedsChatRequestBodyLimit checks ASCII fast paths and UTF-8 byte lengths', () => {
  assert.equal(exceedsChatRequestBodyLimit('abcd', 4), false)
  assert.equal(exceedsChatRequestBodyLimit('abcde', 4), true)
  // 2 CJK chars = 6 UTF-8 bytes
  assert.equal(exceedsChatRequestBodyLimit('中文', 6), false)
  assert.equal(exceedsChatRequestBodyLimit('中文', 5), true)
  // 1 emoji surrogate pair = 4 UTF-8 bytes
  assert.equal(exceedsChatRequestBodyLimit('😀', 4), false)
  assert.equal(exceedsChatRequestBodyLimit('😀', 3), true)
})

test('validateEmbedChatAttachments checks single file, total, and base64-inflated payload limits', () => {
  const mb = 1024 * 1024
  withRuntimeMaxFileSizeMB(50, () => {
    assert.deepEqual(
      validateEmbedChatAttachments({ attachmentFiles: [{ name: 'a.mp3', size: 50 * mb }] }),
      { ok: true },
    )
    assert.deepEqual(
      validateEmbedChatAttachments({ attachmentFiles: [{ name: 'a.mp3', size: 50 * mb + 1 }] }),
      { ok: false, reason: 'single_file_too_large', limitMB: 50 },
    )
  })
  withRuntimeMaxFileSizeMB(500, () => {
    assert.deepEqual(
      validateEmbedChatAttachments({ attachmentFiles: [{ name: 'full.mp3', size: 100 * mb }] }),
      { ok: true },
    )
    assert.deepEqual(
      validateEmbedChatAttachments({
        attachmentFiles: [
          { name: 'a.mp3', size: 60 * mb },
          { name: 'b.mp3', size: 60 * mb },
        ],
      }),
      { ok: false, reason: 'attachments_total_too_large', limitMB: 100 },
    )
    assert.deepEqual(
      validateEmbedChatAttachments({
        attachmentFiles: [{ name: 'a.mp3', size: 100 * mb }],
        imageFiles: [{ name: 'img.png', size: 10 * mb }],
      }),
      { ok: false, reason: 'payload_too_large', limitMB: 135 },
    )
  })
})
