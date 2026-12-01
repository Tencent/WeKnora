import { test, expect, type Page } from '@playwright/test'
import { fixtureApi, testAgent } from '../agent-editor/fixtures'

async function setup(page: Page, options: { engineFailure?: boolean; parseFailure?: boolean; failOnce?: boolean; uploadGate?: Promise<void>; faults?: Record<string, number | 'offline' | 'duplicate'> } = {}) {
  const api = await fixtureApi(page)
  const kb = { id: 'local-kb', tenant_id: 1, creator_id: testAgent.creator_id, name: 'Upload acceptance KB', type: 'document', storage_backend_id: 'local', embedding_model_id: 'embedding', summary_model_id: 'local-chat-model', chunking_config: {}, indexing_strategy: {}, capabilities: { vector: true, keyword: true, wiki: false } }
  const doc = (name: string) => ({ id: name, knowledge_base_id: kb.id, file_name: name, title: name, file_type: 'txt', type: 'file', file_size: 100, folder_path: '', parse_status: 'completed', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z', tags: [] })
  const docs = [doc('existing.txt')]
  let uploads = 0, listReads = 0, reparses = 0
  const events: any[] = []
  const failedNames = new Set<string>()
  await page.addInitScript(() => {
    localStorage.setItem('weknora.kb.docs.viewMode', 'list')
    Object.assign(window, { uploadRefreshEvents: [] })
    window.addEventListener('knowledgeFileUploaded', (event: any) => (window as any).uploadRefreshEvents.push(event.detail))
  })
  await page.route('**/api/v1/**', async route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname
    if (path.endsWith('/system/parser-engines')) return route.fulfill({ status: options.engineFailure ? 500 : 200, json: options.engineFailure ? { success: false } : { data: [{ Name: 'builtin', Available: true, FileTypes: ['txt'] }] } })
    if (path.endsWith('/knowledge/file') && request.method() === 'POST') {
      uploads++
      if (options.uploadGate) await options.uploadGate
      const name = /filename="([^"]+)"/.exec(request.postData() || '')?.[1] || `upload-${uploads}.txt`
      // Delay the response after the real browser has sent the multipart body.
      await new Promise(resolve => setTimeout(resolve, 30))
      const fault = options.faults?.[name]
      if (fault === 'offline') return route.abort('internetdisconnected')
      if (fault === 'duplicate') return route.fulfill({ status: 409, json: { success: false, code: 'duplicate_file', data: docs[0] } })
      if (typeof fault === 'number') return route.fulfill({ status: fault, json: { success: false, error: { code: 'injected_error', message: `HTTP failure: ${name}` } } })
      if (name.startsWith('bad-') && (!options.failOnce || !failedNames.has(name))) {
        failedNames.add(name)
        return route.fulfill({ status: 500, headers: { 'X-Request-ID': `request-${name}` }, json: { success: false, error: { code: 'storage_error', message: `Storage unavailable: ${name}` } } })
      }
      const row = { ...doc(name), parse_status: options.parseFailure ? 'failed' : 'pending', error_message: options.parseFailure ? 'Parser refused this document' : '' }
      docs.unshift(row)
      return route.fulfill({ json: { success: true, data: row } })
    }
    if (path === '/api/v1/knowledge/batch') {
      return route.fulfill({ json: { success: true, data: docs.filter(row => url.searchParams.getAll('ids').includes(row.id)).map(row => ({ ...row, parse_status: options.parseFailure && !reparses ? 'failed' : 'completed' })) } })
    }
    if (path.endsWith('/reparse')) { reparses++; return route.fulfill({ json: { success: true } }) }
    if (path === `/api/v1/knowledge-bases/${kb.id}`) return route.fulfill({ json: { success: true, data: kb } })
    if (path === `/api/v1/knowledge-bases/${kb.id}/knowledge`) {
      listReads++
      const size = Number(url.searchParams.get('page_size') || 35), offset = (Number(url.searchParams.get('page') || 1) - 1) * size
      return route.fulfill({ json: { success: true, data: docs.slice(offset, offset + size), total: docs.length } })
    }
    if (path.endsWith('/knowledge/folders')) return route.fulfill({ json: { success: true, data: { folders: [], root_document_count: docs.length, total_document_count: docs.length } } })
    if (path.startsWith(`/api/v1/knowledge-bases/${kb.id}/`)) return route.fulfill({ json: { success: true, data: [], total: 0 } })
    return route.fallback()
  })
  await page.goto('/platform/knowledge-bases/local-kb', { waitUntil: 'domcontentloaded' })
  await expect(page.locator('.doc-filter-toggle')).toBeVisible({ timeout: 30000 })
  return { api, get uploads() { return uploads }, get listReads() { return listReads }, get reparses() { return reparses }, docs, events }
}

function files(total: number, good = total, skipped = 0) {
  return Array.from({ length: total }, (_, i) => ({
    name: i >= total - skipped ? `skip-${i}.pdf` : `${i < good ? 'ok' : 'bad'}-${i}.txt`,
    mimeType: 'text/plain', buffer: Buffer.from(`document ${i}: ${'x'.repeat(100 + i)}`),
  }))
}
async function select(page: Page, selection: ReturnType<typeof files>) {
  await page.locator('.doc-filter-actions input[type=file]').first().setInputFiles(selection)
  await expect(page.locator('.upload-confirm-modal')).toBeVisible()
}
async function confirm(page: Page) {
  await page.locator('.upload-confirm-modal .modal-footer .t-button--theme-primary').click()
  await expect(page.locator('.upload-tasks-panel')).toBeVisible()
}

for (const [total, good] of [[11, 10], [67, 66], [67, 5]]) {
  test(`${total} files: ${good} succeed and ${total - good} failures are fully visible without reload`, async ({ page }, info) => {
    const state = await setup(page)
    await select(page, files(total, good))
    await expect(page.locator('.preflight-summary')).toContainText(`原始选择 ${total}`)
    await confirm(page)
    await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(good, { timeout: 60000 })
    const failed = page.locator('.upload-task-row.is-upload_failed')
    await expect(failed).toHaveCount(total - good)
    expect(state.uploads).toBe(total)
    for (const row of await failed.all()) {
      await expect(row).toContainText('Storage unavailable')
      await expect(row).toContainText('HTTP 500')
      await expect(row).toContainText('storage_error')
      await expect(row).toContainText('request-bad-')
    }
    await expect(page.locator('.doc-folder-path__count')).toContainText(`当前文件夹 ${good + 1} 篇`)
    await expect.poll(() => page.evaluate(() => (window as any).uploadRefreshEvents.some((event: any) => event.settled))).toBe(true)
    expect(state.listReads).toBeGreaterThan(1)
    await page.locator('.panel-filter button').nth(1).click()
    await expect(page.locator('.upload-task-row')).toHaveCount(total - good)
    await page.screenshot({ path: info.outputPath(`${total}-${good}-failures.png`), fullPage: true })
    await page.locator('.panel-header-actions button').last().click()
    await expect(page.locator('.panel-body')).toBeHidden()
    await page.locator('.panel-header-actions button').first().click()
    await expect(page.locator('.upload-task-row')).toHaveCount(total - good)
    expect(state.api.pageErrors).toEqual([])
  })
}

for (const [total, eligible] of [[67, 54], [219, 190], [13, 0]]) {
  test(`${total} original files preserve all ${total - eligible} preflight exclusions`, async ({ page }, info) => {
    const state = await setup(page)
    await select(page, files(total, eligible, total - eligible))
    await expect(page.locator('.preflight-summary')).toHaveText(`原始选择 ${total} · 可上传 ${eligible} · 预检跳过 ${total - eligible} · 已移除 0`)
    await expect(page.locator('.preflight-rejection')).toHaveCount(total - eligible)
    for (const row of await page.locator('.preflight-rejection').all()) await expect(row).toContainText('无可用解析引擎')
    await page.screenshot({ path: info.outputPath(`${total}-preflight.png`), fullPage: true })
    await confirm(page)
    await expect(page.locator('.upload-task-row.is-skipped')).toHaveCount(total - eligible)
    await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(eligible, { timeout: 60000 })
    expect(state.uploads).toBe(eligible)
    await expect(page.getByTestId('upload-statistics')).toContainText(`原始选择 ${total}`)
    await page.screenshot({ path: info.outputPath(`${total}-result.png`), fullPage: true })
    expect(state.api.pageErrors).toEqual([])
  })
}

test('engine request failure preserves all files as explicitly unavailable', async ({ page }) => {
  const state = await setup(page, { engineFailure: true })
  await select(page, files(11))
  await expect(page.locator('.preflight-rejection')).toHaveCount(11)
  await expect(page.locator('.preflight-rejection').first()).toContainText('解析引擎列表加载失败')
  await confirm(page)
  await expect(page.locator('.upload-task-row.is-skipped')).toHaveCount(11)
  expect(state.uploads).toBe(0)
})

test('parse failure counts as uploaded and offers reparse on the existing record', async ({ page }) => {
  const state = await setup(page, { parseFailure: true })
  await select(page, files(1))
  await confirm(page)
  const row = page.locator('.upload-task-row.is-parse_failed')
  await expect(row).toContainText('Parser refused this document')
  await expect(page.getByTestId('upload-statistics')).toContainText('已上传 1')
  await expect(page.getByTestId('upload-statistics')).toContainText('上传失败 0 · 解析失败 1')
  await row.getByRole('button', { name: '重新解析' }).click()
  await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(1, { timeout: 20000 })
  expect(state.reparses).toBe(1)
  expect(state.uploads).toBe(1)
})

test('explicit upload retry preserves the batch and new batches retain history', async ({ page }) => {
  const state = await setup(page, { failOnce: true })
  await select(page, files(2, 1))
  await confirm(page)
  const failure = page.locator('.upload-task-row.is-upload_failed')
  await expect(failure).toHaveCount(1)
  await failure.hover()
  await failure.locator('.row-action').click()
  await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(2, { timeout: 20000 })
  expect(state.uploads).toBe(3)
  await select(page, [{ name: 'next.txt', mimeType: 'text/plain', buffer: Buffer.from('next batch') }])
  await confirm(page)
  await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(3, { timeout: 20000 })
  await expect(page.locator('.panel-group')).toHaveCount(2)
  await page.getByRole('button', { name: '清空已成功任务' }).click()
  await expect(page.locator('.upload-tasks-panel')).toBeHidden()
})

test('413, 500, offline and duplicate outcomes stay distinct', async ({ page }) => {
  const state = await setup(page, { faults: { 'ok-0.txt': 413, 'ok-1.txt': 500, 'ok-2.txt': 'offline', 'ok-3.txt': 'duplicate' } })
  await select(page, files(5))
  await confirm(page)
  await expect(page.locator('.upload-task-row.is-upload_failed')).toHaveCount(3)
  await expect(page.locator('.upload-task-row.is-duplicate')).toHaveCount(1)
  await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(1, { timeout: 20000 })
  await expect(page.locator('.upload-task-row.is-upload_failed').filter({ hasText: 'ok-0.txt' })).toContainText('HTTP 413')
  await expect(page.locator('.upload-task-row.is-upload_failed').filter({ hasText: 'ok-1.txt' })).toContainText('HTTP 500')
  expect(state.uploads).toBe(5)
})

test('removing a selected file keeps the original count and a cancelled audit row', async ({ page }) => {
  const state = await setup(page)
  await select(page, files(2))
  await page.locator('.upload-confirm-modal .file-remove').first().click()
  await expect(page.locator('.preflight-summary')).toHaveText('原始选择 2 · 可上传 1 · 预检跳过 0 · 已移除 1')
  await confirm(page)
  await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(1, { timeout: 20000 })
  await expect(page.locator('.upload-task-row.is-cancelled')).toHaveCount(1)
  await expect(page.getByTestId('upload-statistics')).toContainText('原始选择 2')
  expect(state.uploads).toBe(1)
})

test('active uploads and their history remain visible when navigating to the portal', async ({ page }) => {
  let releaseUpload!: () => void
  const uploadGate = new Promise<void>(resolve => { releaseUpload = resolve })
  const state = await setup(page, { uploadGate })
  const before = await page.evaluate(() => performance.timeOrigin)
  try {
    await select(page, files(1))
    await confirm(page)
    await expect(page.locator('.upload-task-row.is-uploading, .upload-task-row.is-saving')).toHaveCount(1)
    await page.getByRole('button', { name: '首页', exact: true }).click()
    await expect(page).toHaveURL(/\/portal(?:\?|$)/)
    await expect(page.locator('.upload-tasks-panel')).toHaveCount(1)
    await expect(page.locator('.upload-task-row.is-uploading, .upload-task-row.is-saving')).toHaveCount(1)
    releaseUpload()
    await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(1, { timeout: 20000 })
    await page.locator('.panel-header-actions button[aria-expanded]').click()
    await expect(page.locator('.panel-body')).toHaveCount(0)
    await page.locator('.panel-header-actions button[aria-expanded]').click()
    await expect(page.locator('.upload-task-row.is-ready')).toHaveCount(1)
    expect(await page.evaluate(() => performance.timeOrigin)).toBe(before)
    expect(state.uploads).toBe(1)
    expect(state.api.pageErrors).toEqual([])
  } finally { releaseUpload() }
})
