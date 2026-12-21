import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

// The file-type filter dropdown in KnowledgeBase.vue is a hand-written list,
// while the set of extensions a user can actually upload comes from
// DEFAULT_VALID_TYPES in utils/fileTypeVerification.ts. The two have drifted
// apart repeatedly (xlsx/xls/wps/et/dps were added to the whitelist but only
// reached the dropdown in #6261, and htm/html/jpg/jpeg/png/csv/xmind were
// still missing). This test pins the invariant: every uploadable extension
// must appear as a filter option.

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

function dropdownValues(): Set<string> {
  const start = pageSrc.indexOf('const fileTypeOptions')
  const end = pageSrc.indexOf(']);', start)
  assert.ok(start > -1 && end > start, 'fileTypeOptions list not found')
  return new Set(
    [...pageSrc.slice(start, end).matchAll(/value: '([^']+)'/g)].map(m => m[1])
  )
}

test('file type filter covers every uploadable extension', () => {
  const types = whitelistedExtensions()
  // Sanity guard: the whitelist itself is the upload entry point, so the
  // invariant is only meaningful while it keeps a realistic size.
  assert.ok(types.length >= 20, `unexpectedly small whitelist: ${types.length}`)
  const values = dropdownValues()
  const missing = types.filter(ext => !values.has(ext))
  assert.deepEqual(
    missing, [],
    `extensions that can be uploaded but not filtered: ${missing.join(', ')}`,
  )
})
