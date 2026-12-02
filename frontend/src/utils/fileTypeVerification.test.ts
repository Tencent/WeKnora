import assert from 'node:assert/strict'
import test from 'node:test'

import { shouldRejectKnowledgeFileType } from './fileTypeVerification.ts'

test('shouldRejectKnowledgeFileType accepts HTML in the fallback whitelist', () => {
  assert.equal(shouldRejectKnowledgeFileType('page.html'), false)
  assert.equal(shouldRejectKnowledgeFileType('legacy.HTM'), false)
  assert.equal(shouldRejectKnowledgeFileType('payload.exe'), true)
})

test('shouldRejectKnowledgeFileType preserves dynamic whitelist behavior', () => {
  assert.equal(shouldRejectKnowledgeFileType('custom.xyz', ['xyz']), false)
  assert.equal(shouldRejectKnowledgeFileType('page.html', ['pdf']), true)
  assert.equal(shouldRejectKnowledgeFileType('page.html', []), false)
})

test('XMind uploads work before engine discovery and respect discovered capabilities', () => {
  for (const filename of ['architecture.xmind', 'ARCHITECTURE.XMIND']) {
    assert.equal(shouldRejectKnowledgeFileType(filename), false)
    assert.equal(shouldRejectKnowledgeFileType(filename, []), false)
    assert.equal(shouldRejectKnowledgeFileType(filename, new Set()), false)
    assert.equal(shouldRejectKnowledgeFileType(filename, ['pdf', 'xmind']), false)
    assert.equal(shouldRejectKnowledgeFileType(filename, ['pdf']), true)
  }
})

test('shouldRejectKnowledgeFileType accepts image formats in the fallback whitelist', () => {
  for (const name of ['photo.gif', 'diagram.bmp', 'shot.webp', 'vector.svg', 'scan.tiff']) {
    assert.equal(shouldRejectKnowledgeFileType(name), false)
  }
})

test('Kingsoft WPS Office trio (.wps, .et, .dps) is accepted in default and dynamic whitelists', () => {
  for (const filename of ['制度汇编.wps', 'CONTRACT.WPS', '预算表.et', '路演.dps']) {
    assert.equal(shouldRejectKnowledgeFileType(filename), false)
    assert.equal(shouldRejectKnowledgeFileType(filename, []), false)
    assert.equal(shouldRejectKnowledgeFileType(filename, ['wps', 'et', 'dps']), false)
  }
})
