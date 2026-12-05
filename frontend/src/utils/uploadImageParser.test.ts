import assert from 'node:assert/strict'
import test from 'node:test'
import { selectedImagesUseStandaloneOCR } from './uploadImageParser.ts'

const native = { file_types: ['png', 'jpg', 'jpeg'], engine: 'unlimited_ocr' }

test('explicit native rules cover all selected PNG/JPEG variants with Go file-type normalization', () => {
  assert.equal(selectedImagesUseStandaloneOCR(['PNG', '.jpg', ' jpeg '], [native]), true)
  assert.equal(selectedImagesUseStandaloneOCR(['png'], [{ file_types: [' .PNG '], engine: 'unlimited_ocr' }]), true)
})

test('the first normalized matching rule wins', () => {
  const builtin = { file_types: [' .PNG '], engine: 'builtin' }
  assert.equal(selectedImagesUseStandaloneOCR(['png'], [builtin, native]), false)
  assert.equal(selectedImagesUseStandaloneOCR(['png'], [native, builtin]), true)
})

test('rules must explicitly cover every selected image type without aliases or wildcards', () => {
  assert.equal(selectedImagesUseStandaloneOCR(['jpg', 'jpeg'], [{ file_types: ['jpg'], engine: 'unlimited_ocr' }]), false)
  assert.equal(selectedImagesUseStandaloneOCR(['png'], [{ file_types: ['*'], engine: 'unlimited_ocr' }]), false)
  assert.equal(selectedImagesUseStandaloneOCR([], [native]), false)
  assert.equal(selectedImagesUseStandaloneOCR(['png'], undefined), false)
  assert.equal(selectedImagesUseStandaloneOCR(['png'], []), false)
})

for (const engine of ['builtin', 'simple', 'Unlimited_OCR', ' unlimited_ocr ', '']) {
  test(`engine ${JSON.stringify(engine)} does not bypass image prerequisites`, () => {
    assert.equal(selectedImagesUseStandaloneOCR(['png'], [{ file_types: ['png'], engine }]), false)
  })
}

for (const type of ['gif', 'webp', 'bmp', 'tiff', 'svg', 'pdf']) {
  test(`${type} cannot use the PNG/JPEG-only exemption`, () => {
    assert.equal(selectedImagesUseStandaloneOCR([type], [{ file_types: [type], engine: 'unlimited_ocr' }]), false)
    assert.equal(selectedImagesUseStandaloneOCR(['png', type], [native]), false)
  })
}
