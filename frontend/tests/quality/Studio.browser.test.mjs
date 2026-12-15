// From frontend/ with Playwright installed outside the project:
// BROWSERSKILL_TEST_CHROMIUM=/path/to/chrome BROWSERSKILL_TEST_PLAYWRIGHT=/path/to/playwright-core/index.mjs \
//   node --test tests/quality/Studio.browser.test.mjs
import assert from 'node:assert/strict'
import { after, before, beforeEach, describe, test } from 'node:test'
import { fileURLToPath, pathToFileURL } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { createServer } from 'vite'

const { BROWSERSKILL_TEST_CHROMIUM: executablePath, BROWSERSKILL_TEST_PLAYWRIGHT: playwright } = process.env
const skip = !(executablePath && playwright) && 'Set BROWSERSKILL_TEST_CHROMIUM and BROWSERSKILL_TEST_PLAYWRIGHT'
const question = '用户分享的问题 🏨 住宿差额由谁承担？'
const caseID = '61ac7eef-4a8e-40ea-a979-97f6a0cfe5ab'
const sourceID = 'f711a920-fbf8-47fe-ae74-c33762aff9a0'
const anchor = chunk_id => ({ knowledge_id: 'doc', chunk_id })
const passage = id => ({ id, knowledge_base_id: 'kb', ...anchor(id), content: '条款原文 ' + id })

// Only intercept HTTP. Studio, its router and store, and the request interceptors run in Chrome.
function serveAPI(page, errors) {
  const run = {
    id: 'run-A', version: 1, created_at: '2026-12-01', profile: 'quick', mode: 'retrieval',
    purpose: 'verify', status: 'succeeded', verdict: 'passed', manifest: { ready: true },
  }
  const original = { id: 'test-A', version: 2, current_rev: 2, state: 'approved', case_id: caseID }
  const spec = {
    question, severity: 'high', cohort: 'incident', scope: { knowledge_base_ids: ['kb'] },
    expect: { behavior: 'answer', evidence: { all_of: [{ any_of: [anchor('clauseA')] }] } },
    retrieval_assertion: { stage: 'final', k: 5, match: 'all_groups' },
  }
  const nodes = ['clauseA', 'clauseB'].map((id, i) => ({ id: i + 1, rank_out: i + 1, ...anchor(id) }))
  const stage = { kind: 'final', status: 'ok', branch_id: 1, input_count: 2, output_count: 2, nodes }
  const reads = {
    '/knowledge-bases': [{ id: 'kb', name: '差旅资料库', tenant_id: 42, type: 'document' }],
    '/knowledge-bases/kb/knowledge': [{ id: 'doc', title: '差旅规定 📄' }],
    '/knowledge-bases/kb/tags': [],
    '/chunks/by-id/clauseA': passage('clauseA'),
    '/chunks/by-id/clauseB': passage('clauseB'),
    '/quality/features': { studio: true, evaluation: true },
    '/quality/runs': { rows: [run] },
    '/quality/runs/run-A': { run, counts: { succeeded: 1 } },
    '/quality/runs/run-A/items': { rows: [{
      id: 'item-A', arm: 'baseline', repeat_no: 1, status: 'succeeded', test_id: original.id,
      test_rev: 1, result: { score: { verdict: 'pass', k: 5 } },
    }] },
    '/quality/tests': { rows: [original] },
    '/quality/tests/test-A?rev=1': { test: original, snapshot: { rev: 1, source_id: sourceID, spec } },
    '/quality/suites': { rows: [] },
  }
  return page.route('**/api/v1/**', route => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.slice('/api/v1'.length)
    const ok = data => route.fulfill({ json: { success: true, data } })
    if (req.method() === 'GET') {
      const data = reads[path + url.search] ?? reads[path]
      if (data) return ok(data)
    }
    if (req.method() === 'POST') {
      const input = req.postDataJSON()
      if (path === '/quality/probes') return ok({
        executed_profile: input.profile, config_hash: 'hash', effective: {},
        trace: { coverage: 'detail', invocations: [{ stages: [stage] }] },
        results: nodes.map(n => ({ ...n, excerpt: '摘要 ' + n.chunk_id })),
      })
      if (path === '/quality/tests') {
        const id = 'saved-' + reads[path].rows.length
        reads[path].rows.push({ id, current_rev: 1, version: 1, state: 'approved', case_id: input.case_id })
        return ok({ id, version: 1 })
      }
      if (path === '/quality/suites') {
        const suite = { id: 'suite-B', version: 1, current_rev: 1, name: input.name }
        reads[path].rows.push(suite)
        reads[path + '/' + suite.id] = { suite, snapshot: { rev: 1, members: input.members } }
        return ok({ id: suite.id, version: 1 })
      }
      if (path === '/quality/runs') return ok({ id: run.id, version: 1 })
    }
    errors.push('Unexpected request ' + req.method() + ' ' + url.pathname + url.search)
    return route.fulfill({ status: 404, json: { success: false } })
  })
}

describe('Retrieval studio', { skip }, () => {
  let server, browser, page
  before(async () => {
    const { chromium } = await import(pathToFileURL(playwright).href)
    const root = fileURLToPath(new URL('../../', import.meta.url))
    server = await createServer({
      root, cacheDir: 'node_modules/.vite-quality-browser-test', configFile: false, plugins: [vue()],
      resolve: { alias: { '@': root + 'src' } }, optimizeDeps: { entries: ['tests/quality/index.html'] },
      server: { host: '127.0.0.1', port: 0 },
    })
    await server.listen()
    browser = await chromium.launch({ executablePath, headless: true })
  })
  after(async () => {
    await browser?.close()
    await server?.close()
  })

  const button = name => page.getByRole('button', { name, exact: true })
  const click = name => button(name).click()
  async function post(name, path) {
    const [request] = await Promise.all([
      page.waitForRequest(req => req.method() === 'POST' && new URL(req.url()).pathname === '/api/v1/quality/' + path),
      click(name),
    ])
    return request
  }
  const save = () => post('确认并保存为新版本', 'tests')

  beforeEach(async t => {
    page = await browser.newPage({ viewport: { width: 1370, height: 930 } })
    const errors = []
    t.after(async () => {
      await page.close()
      assert.deepEqual(errors, [])
    })
    page.setDefaultTimeout(5000)
    page.on('pageerror', error => errors.push(error.message))
    await serveAPI(page, errors)
    await page.goto(server.resolvedUrls.local[0] + 'tests/quality/index.html')
    await click('回归评测')
    await page.getByRole('button', { name: /基线方案.*test-A/ }).click()
    await click('用当前配置调试')
    assert.equal(await page.getByLabel('检索问题').inputValue(), question)
  })

  test('saving from a report preserves the source, case and severity of the reviewed revision', async () => {
    await click('运行检索')
    await click('保存为回归题')
    const saved = (await save()).postDataJSON()
    assert.deepEqual(
      [saved.question, saved.case_id, saved.source_id, saved.severity, saved.cohort],
      [question, caseID, sourceID, 'high', 'incident'],
    )
    assert.deepEqual(saved.derived_from, { test_id: 'test-A', rev: 1 })
    assert.ok(!saved.independently_rewritten)
  })

  test('a fresh test after saving a report-derived test starts unlinked', async () => {
    await click('运行检索')
    await click('保存为回归题')
    await save()
    await page.getByLabel('套件名称').waitFor()
    await click('题目')
    await click('+ 新建题目')
    const field = page.getByRole('textbox', { name: '问题', exact: true })
    assert.equal(await field.inputValue(), '')
    const doc = page.getByRole('textbox', { name: '文档 ID', exact: true })
    assert.equal(await doc.inputValue(), '')
    await field.fill('独立问题 🚅')
    await doc.fill('doc')
    const fresh = (await save()).postDataJSON()
    assert.ok(!fresh.case_id && !fresh.source_id)
    assert.equal(fresh.cohort, 'control')
    assert.equal(fresh.severity, 'normal')
  })

  test('switching chunks in one document ignores a late reply for the previous selection', async () => {
    const release = Promise.withResolvers()
    const first = '**/api/v1/chunks/by-id/clauseA'
    await page.route(first, async route => {
      await release.promise
      await route.fallback()
    })
    await click('运行检索')
    const [a] = await Promise.all([page.waitForRequest(first), click('#1 · clauseA')])
    try {
      await click('#2 · clauseB')
      await page.getByText('doc / clauseB', { exact: true }).waitFor()
      await page.getByText(passage('clauseB').content, { exact: true }).waitFor()
    } finally {
      release.resolve()
    }
    // A may have been cancelled. Otherwise let its response reach Vue before checking B again.
    const response = await a.response()
    await response?.finished()
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    assert.deepEqual(await page.locator('.quote').allTextContents(), [passage('clauseB').content])
  })

  test('changing expected evidence keeps the current retrieval and saves the selected chunk', async () => {
    await click('运行检索')
    const row = page.getByRole('article').filter({ hasText: '摘要 clauseB' })
    await row.getByRole('button', { name: '设为期望证据' }).click()
    assert.ok(await row.isVisible(), 'The completed retrieval must stay visible')
    await click('保存为回归题')
    const saved = (await save()).postDataJSON()
    assert.deepEqual(saved.expect.evidence.all_of, [{ any_of: [anchor('clauseB')] }])
  })

  test('agent_tool settings survive test creation, suite selection and run launch', async () => {
    await page.getByLabel('执行入口').selectOption('agent_tool')
    await page.getByLabel('模式').selectOption('keyword')
    await page.getByLabel('返回数').fill('3')
    const probe = (await post('运行检索', 'probes')).postDataJSON()
    assert.deepEqual([probe.profile, probe.mode, probe.limit], ['agent_tool', 'keyword', 3])
    await click('保存为回归题')
    await save()
    await page.getByLabel('套件名称').fill('差旅对照套件 🧳')
    const suite = (await post('保存版本并配置评测', 'suites')).postDataJSON()
    assert.deepEqual(suite.members, [{ test_id: 'saved-1', rev: 1, required: true }])
    const run = (await post('确认并启动', 'runs')).postDataJSON()
    assert.equal(run.suite_id, 'suite-B')
    assert.deepEqual([run.profile, run.candidate.mode, run.candidate.limit], [probe.profile, probe.mode, probe.limit])
  })

  for (const status of [403, 404, 410]) test(status + ' clears the workspace without restoring private content', async () => {
    await click('运行检索')
    await click('#1 · clauseA')
    await page.getByText(passage('clauseA').content, { exact: true }).waitFor()
    await page.route('**/api/v1/quality/probes', route => route.fulfill({ status, json: { success: false } }))
    await click('运行检索')
    await button('重新加载').waitFor()
    assert.equal(await page.getByLabel('检索问题').count(), 0)
    assert.equal(await page.getByLabel('知识库').count(), 0)
    assert.equal(await page.getByText(passage('clauseA').content).count(), 0)
    assert.equal(await button('回归评测').count(), 0)
    await click('重新加载')
    assert.equal(await page.getByLabel('检索问题').inputValue(), '')
    assert.equal(await button('保存为回归题').count(), 0)
  })

  test('the evidence picker pins revision zero and adds a second mandatory group', async () => {
    await page.route('**/api/v1/chunks/doc?*', route => route.fulfill({
      json: { success: true, total: 1, data: [{ ...passage('clauseB'), content_revision: 0, chunk_index: 1, index_status: 'ready' }] },
    }))
    await click('运行检索')
    await click('保存为回归题')
    await click('从知识库选择证据')
    await click('差旅规定 📄')
    await click('新增必需组')
    const saved = (await save()).postDataJSON()
    assert.deepEqual(saved.expect.evidence.all_of, [
      { any_of: [anchor('clauseA')] },
      { any_of: [{ ...anchor('clauseB'), revision: 0 }] },
    ])
  })

  test('checking a pair beyond the first page targets both arms of one repeat and forgets revoked results', async () => {
    const pair = { test_id: 'test-101', rev: 2, repeat: 3, baseline: 'pass', candidate: 'fail', regression: true, required: true }
    const label = '第 101 题的授权摘要'
    await page.route('**/api/v1/quality/runs/run-A', route => route.fulfill({ json: { success: true, data: {
      counts: {}, questions: { 'test-101': label }, run: { id: 'run-A', status: 'succeeded', purpose: 'compare',
        profile: 'quick', mode: 'retrieval', manifest: { ready: true }, report: { pairs: [pair], ranking: {} } },
    } } }))
    let revoked = false
    await page.route('**/api/v1/quality/runs/run-A/items?*', route => {
      const params = new URL(route.request().url()).searchParams
      if (!params.has('test_id')) return route.fallback()
      assert.equal(params.get('test_id'), pair.test_id)
      assert.equal(params.get('repeat_no'), String(pair.repeat))
      const rows = ['candidate', 'baseline'].map(arm => ({
        arm, id: arm, test_id: pair.test_id, test_rev: pair.rev, repeat_no: pair.repeat, status: 'succeeded',
        ...revoked ? { error_code: 'unavailable' } : { result: { score: { verdict: pair[arm], recall: 0.5 }, rows: [[anchor(arm)]] } },
      }))
      return route.fulfill({ json: { success: true, data: { rows } } })
    })
    await click('回归评测')
    const open = page.getByRole('button', { name: new RegExp(label) })
    await open.click()
    await page.getByText('#1 · candidate', { exact: true }).waitFor()
    await page.getByText('#1 · baseline', { exact: true }).waitFor()
    revoked = true
    await open.click()
    await button('重新加载').waitFor()
    assert.equal(await open.count(), 0)
    assert.equal(await page.getByText('#1 · baseline', { exact: true }).count(), 0)
  })

  test('review conflict refreshes only the same authorized answer and keeps the draft', async () => {
    const root = '**/api/v1/quality/runs/run-A/items'
    let version = 2
    await page.route(root + '?*', route => route.fulfill({ json: { success: true, data: { rows: [{
      id: 'item-A', arm: 'baseline', repeat_no: 1, test_id: 'test-A', test_rev: 1, version, status: 'succeeded',
      result: { score: { verdict: 'pass' }, answer: { text: '合成回答' } },
    }] } } }))
    const reviews = []
    await page.route(root + '/item-A/reviews', route => {
      reviews.push(route.request().postDataJSON())
      if (version++ === 2) return route.fulfill({ status: 412, json: { success: false } })
      return route.fulfill({ json: { success: true, data: { id: 'ok', version } } })
    })
    await click('回归评测')
    await page.getByRole('button', { name: /基线方案.*test-A/ }).click()
    const choice = page.getByLabel('实际行为')
    await choice.selectOption('clarify')
    await click('提交人工评审')
    await page.getByText(/已重新核对来源/).waitFor()
    assert.equal(await choice.inputValue(), 'clarify')
    await click('提交人工评审')
    await choice.waitFor({ state: 'detached' })
    assert.deepEqual(reviews.map(v => [v.behavior, v.item_version]), [['clarify',2],['clarify',3]])
  })

  test('retrying a timed-out write sends the same body and idempotency key', async () => {
    await click('运行检索')
    await click('保存为回归题')
    await page.route('**/api/v1/quality/tests', route => route.abort('timedout'), { times: 1 })
    const failed = await save()
    await page.getByRole('alert').waitFor()
    const retry = await save()
    await page.getByLabel('套件名称').waitFor()
    assert.deepEqual(retry.postDataJSON(), failed.postDataJSON())
    const key = failed.headers()['idempotency-key']
    assert.match(key, /^[!-~]{1,96}$/)
    assert.equal(retry.headers()['idempotency-key'], key)
  })

  test('editing query after a probe keeps prior results behind a stale-settings banner until rerun', async () => {
    await click('运行检索')
    await page.getByText('摘要 clauseA').waitFor()
    await page.getByLabel('检索问题').fill('修改后的新问题')
    await page.getByText('左侧检索条件已变更，下方仍为上一次结果。').waitFor()
    assert.ok(await page.getByText('摘要 clauseA').isVisible())
    assert.equal(await button('保存为回归题').count(), 0)
    await click('重新运行')
    await page.getByText('摘要 clauseA').waitFor()
    assert.equal(await page.getByText('左侧检索条件已变更，下方仍为上一次结果。').count(), 0)
    assert.equal(await button('保存为回归题').count(), 1)
  })

  test('report retry uses ConfirmDialog instead of window.confirm and starts a new run', async () => {
    let confirmed = false
    page.on('dialog', () => { confirmed = true })
    await page.route('**/api/v1/quality/runs/run-A', route => route.fulfill({ json: { success: true, data: {
      counts: { failed: 1 },
      run: { id: 'run-A', version: 2, status: 'failed', verdict: 'failed', purpose: 'compare',
        profile: 'quick', mode: 'retrieval', manifest: { ready: true } },
    } } }))
    await page.route('**/api/v1/quality/runs/run-A/retry', route => route.fulfill({ json: { success: true, data: { id: 'run-A', version: 3 } } }))
    await click('回归评测')
    await click('重新运行')
    const modal = page.getByRole('dialog', { name: '重新运行全部题目' })
    await modal.waitFor()
    const [req] = await Promise.all([
      page.waitForRequest(r => r.method() === 'POST' && r.url().endsWith('/api/v1/quality/runs/run-A/retry')),
      modal.getByRole('button', { name: '确认重试', exact: true }).click(),
    ])
    assert.equal(req.headers()['if-match'], '"2"')
    assert.equal(confirmed, false, 'Must not invoke browser native window.confirm')
  })

  test('entering without a kb query preserves probe seed on first transition to regression test', async () => {
    await page.goto(server.resolvedUrls.local[0] + 'tests/quality/index.html')
    await page.getByLabel('检索问题').fill('默认知识库首进测试')
    await click('运行检索')
    await page.getByRole('article').first().getByRole('button', { name: '设为期望证据' }).click()
    await click('保存为回归题')
    const saved = (await save()).postDataJSON()
    assert.equal(saved.question, '默认知识库首进测试')
    assert.deepEqual(saved.expect.evidence.all_of, [{ any_of: [anchor('clauseA')] }])
  })

  test('drawer expected-evidence action pins content_revision zero from loaded passage', async () => {
    await page.route('**/api/v1/chunks/by-id/clauseB', route => route.fulfill({
      json: { success: true, data: { ...passage('clauseB'), content_revision: 0 } },
    }))
    await click('运行检索')
    await click('#2 · clauseB')
    const drawer = page.getByRole('dialog', { name: '差旅规定 📄' })
    await drawer.getByText(passage('clauseB').content, { exact: true }).waitFor()
    await drawer.getByRole('button', { name: '设为期望证据', exact: true }).click()
    await drawer.getByRole('button', { name: '关闭抽屉', exact: true }).click()
    await click('保存为回归题')
    const saved = (await save()).postDataJSON()
    assert.deepEqual(saved.expect.evidence.all_of, [{ any_of: [{ ...anchor('clauseB'), revision: 0 }] }])
  })

  test('report response from a different knowledge base invalidates the workspace', async () => {
    await page.route('**/api/v1/quality/runs/run-A', route => route.fulfill({ json: { success: true, data: {
      counts: {},
      run: { id: 'run-A', kb_id: 'other-kb', version: 1, status: 'succeeded', verdict: 'passed',
        purpose: 'compare', profile: 'quick', mode: 'retrieval', manifest: { ready: true } },
    } } }))
    await click('回归评测')
    await button('重新加载').waitFor()
    assert.equal(await page.getByText('运行报告').count(), 0)
  })
})
