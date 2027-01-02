import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { buildFileTypeOptions } from './fileTypeOptions.ts'

// The file-type filter dropdown must cover every extension a user can
// upload. The fallback whitelist is DEFAULT_VALID_TYPES in
// utils/fileTypeVerification.ts; once parser engines load, the whitelist
// widens to supportedFileTypes (the built-in and simple engines also accept
// md/gif/bmp/tiff/webp/json). Both sets have drifted apart from the
// dropdown repeatedly (xlsx/xls/wps/et/dps only reached it in #6261, and
// htm/html/jpg/jpeg/png/csv/xmind were still missing), so both invariants
// are pinned here.

const whitelistSrc = readFileSync(
  new URL('../../utils/fileTypeVerification.ts', import.meta.url), 'utf8')
const pageSrc = readFileSync(
  new URL('./KnowledgeBase.vue', import.meta.url), 'utf8')

function whitelistedExtensions(): string[] {
  const start = whitelistSrc.indexOf('DEFAULT_VALID_TYPES')
  const end = whitelistSrc.indexOf('])', start)
  assert.ok(start > -1 && end > start, 'DEFAULT_VALID_TYPES set not found')
  return [...whitelistSrc.slice(start, end).matchAll(/"([a-z0-9]+)"/g)].map(m => m[1])
}

const t = (key: string) => key

test('file type filter covers every uploadable extension of the fallback whitelist', () => {
  const types = whitelistedExtensions()
  // Sanity guard: the whitelist itself is the upload entry point, so the
  // invariant is only meaningful while it keeps a realistic size.
  assert.ok(types.length >= 20, `unexpectedly small whitelist: ${types.length}`)
  const values = buildFileTypeOptions(t, []).map(option => option.value)
  const missing = types.filter(ext => !values.includes(ext))
  assert.deepEqual(
    missing, [],
    `extensions that can be uploaded but not filtered: ${missing.join(', ')}`,
  )
  assert.equal(values[0], '', 'the "all" option must stay first')
})

test('engine-backed extensions merge into the filter options', () => {
  const options = buildFileTypeOptions(t, [
    'md', 'gif', 'bmp', 'tiff', 'webp', 'json', 'pdf',
  ])
  const values = options.map(option => option.value)
  for (const ext of ['gif', 'bmp', 'tiff', 'webp', 'json']) {
    assert.ok(values.includes(ext), `engine-backed extension missing from filter: ${ext}`)
  }
  // Extensions already in the base list must not be duplicated.
  assert.equal(values.filter(v => v === 'pdf').length, 1, 'duplicate pdf option')
  assert.equal(values.filter(v => v === 'md').length, 1, 'duplicate md option')
  // Extras keep a deterministic order with uppercase labels.
  assert.deepEqual(
    options.slice(-5).map(o => `${o.label}:${o.value}`),
    ['BMP:bmp', 'GIF:gif', 'JSON:json', 'TIFF:tiff', 'WEBP:webp'],
  )
})

test('KnowledgeBase.vue builds its options through the shared builder', () => {
  assert.ok(
    pageSrc.includes('buildFileTypeOptions(t, supportedFileTypes.value)'),
    'fileTypeOptions must merge supportedFileTypes via buildFileTypeOptions',
  )
})
