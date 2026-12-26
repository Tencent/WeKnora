import assert from 'node:assert/strict'
import test from 'node:test'
import * as XLSX from 'xlsx'
import * as cpexcel from 'xlsx/dist/cpexcel.full.mjs'

import { buildBiff5, type Cell } from './spreadsheetBiff5.fixture'
import { prepareLegacyCodepages } from './spreadsheetCodepages'

const ROWS: Cell[][] = [
  ['科目', '摘要', '金额'],
  ['营业外收入', '小微企业增值税免税', 69.34],
]

function readAll(data: Uint8Array) {
  const workbook = XLSX.read(data, { type: 'array', cellNF: true })
  const name = workbook.SheetNames[0]
  return { name, rows: XLSX.utils.sheet_to_json<Cell[]>(workbook.Sheets[name], { header: 1 }) }
}

// Runs first: SheetJS keeps the codepage table globally once it is set.
test('without the codepage table the GBK text is mojibake (the bug)', () => {
  const { name, rows } = readAll(buildBiff5('明细账', ROWS))
  assert.notEqual(name, '明细账')
  assert.notEqual(rows[0][0], '科目')
})

test('does not load the table for files that never need it', async () => {
  let loads = 0
  const load = async () => {
    loads += 1
    return cpexcel
  }
  for (const type of ['xlsx', 'csv', 'tsv', '', undefined]) {
    assert.equal(await prepareLegacyCodepages(XLSX, type, load), false)
  }
  assert.equal(loads, 0)
})

test('a failed table load does not fail the preview', async () => {
  const warn = console.warn
  console.warn = () => {}
  try {
    const result = await prepareLegacyCodepages(XLSX, 'xls', async () => {
      throw new Error('chunk load failed')
    })
    assert.equal(result, false)
  } finally {
    console.warn = warn
  }
  // The preview still renders, as before the fix.
  assert.equal(readAll(buildBiff5('明细账', ROWS)).rows.length, 2)
})

test('.xls cell text and sheet names decode as GBK, numbers unchanged', async () => {
  assert.equal(await prepareLegacyCodepages(XLSX, 'XLS'), true)
  const { name, rows } = readAll(buildBiff5('明细账', ROWS))
  assert.equal(name, '明细账')
  assert.deepEqual(rows, ROWS)
})
