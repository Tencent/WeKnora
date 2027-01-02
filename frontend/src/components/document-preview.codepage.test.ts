import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import ts from 'typescript'
import * as XLSX from 'xlsx'
import { buildBiff5 } from '../utils/spreadsheetBiff5.fixture'
import * as codepages from '../utils/spreadsheetCodepages'

// Runs the component's real renderExcel() against the ESM build of SheetJS.
const source = readFileSync(new URL('./document-preview.vue', import.meta.url), 'utf8')
const start = source.indexOf('async function renderExcel(')
const end = source.indexOf('\nasync function renderText(', start)
assert.ok(start >= 0 && end > start)
const compiled = ts.transpileModule(
  source.slice(start, end).replace("await import('xlsx')", 'sheetjs'),
  { compilerOptions: { target: ts.ScriptTarget.ES2022 } },
).outputText

test('Excel 95 .xls preview decodes GBK text by the workbook codepage', async () => {
  const excelHtml = { value: '' }
  const context = runInNewContext(`${compiled}\n({ renderExcel })`, {
    ...codepages,
    sheetjs: XLSX,
    excelSheetNames: [],
    excelHtml,
    sanitizeHTML: (html: string) => html,
  }) as { renderExcel(blob: unknown, fileType: string): Promise<void> }

  const data = buildBiff5('明细账', [['科目', '金额'], ['营业外收入', 69.34]])
  await context.renderExcel({ arrayBuffer: async () => Uint8Array.from(data).buffer }, 'xls')

  assert.match(excelHtml.value, /营业外收入/)
  assert.match(excelHtml.value, /69\.34/)
})
