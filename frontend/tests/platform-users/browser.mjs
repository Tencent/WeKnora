import { chromium, expect } from '@playwright/test'
import { spawn } from 'node:child_process'
import { mkdir } from 'node:fs/promises'
import path from 'node:path'
import XLSX from 'xlsx'
const vite = spawn(process.execPath, ['tests/platform-users/server.mjs'], { env: process.env, stdio: 'pipe' })
let browser
let page
const logs = []
vite.stderr.on('data', chunk => logs.push(chunk.toString()))
try {
  const deadline = Date.now() + 30000
  for (;;) {
    try { if ((await fetch('http://127.0.0.1:18963/tests/platform-users/index.html')).ok) break } catch {}
    if (Date.now() > deadline || vite.exitCode !== null) throw new Error(`Vite unavailable: ${logs.join('')}`)
    await new Promise(resolve => setTimeout(resolve, 200))
  }
  browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || '/usr/bin/google-chrome', headless: true, args: ['--no-sandbox', '--disable-dev-shm-usage'] })
  page = await browser.newPage({ viewport: { width: 1440, height: 1100 } })
  page.on('pageerror', error => console.error('PLATFORM_PAGE_ERROR:', error.message))
  await page.route('**/*', route => new URL(route.request().url()).hostname === '127.0.0.1' ? route.continue() : route.abort())
  await page.goto('http://127.0.0.1:18963/tests/platform-users/index.html')
  await page.getByLabel('Password', { exact: true }).fill(process.env.PLATFORM_USER_PASSWORD)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  const table = page.locator('.user-management__table')
  await expect(table).toBeVisible()
  await expect(table.locator('tbody tr')).toHaveCount(20)
  const verifyActionLayout = async () => {
    const layout = await page.locator('.user-management__actions').evaluateAll(rows => {
      const localRows = rows.filter(row => row.querySelectorAll('button').length >= 3)
      const clipped = localRows.flatMap(row => [...row.querySelectorAll('button')].filter(button => {
        const text = button.querySelector('.t-button__text')
        const cell = button.closest('td').getBoundingClientRect()
        const viewport = button.closest('.t-table__content').getBoundingClientRect()
        const bounds = button.getBoundingClientRect()
        return (text && text.scrollWidth > text.clientWidth + 1) || bounds.right > cell.right + 1 || bounds.left < cell.left - 1 || bounds.right > viewport.right + 1 || bounds.left < viewport.left - 1
      }).map(button => button.textContent.trim()))
      return { checkedRows: localRows.length, clipped }
    })
    expect(layout.checkedRows).toBeGreaterThan(0)
    expect(layout.clipped).toEqual([])
  }
  await verifyActionLayout()
  await page.setViewportSize({ width: 860, height: 1100 })
  await verifyActionLayout()
  await page.setViewportSize({ width: 1440, height: 1100 })
  const label = key => page.evaluate(key => window.__platformFixture.t(`system.globalSettings.userList.${key}`), key)
  await page.getByRole('button', { name: await label('next'), exact: true }).click()
  await expect(page.locator('.user-management__page')).toHaveText('2')
  const search = page.locator('.user-management__search input')
  await search.fill('employee-26')
  await expect(table.locator('tbody tr')).toHaveCount(1)
  await expect(page.locator('.user-management__page')).toHaveText('1')
  const row = table.locator('tbody tr').filter({ hasText: 'employee-26' })
  await expect(row).toContainText('OA')
  await row.getByRole('button', { name: await label('disable'), exact: true }).click()
  await page.locator('.user-management-confirm-popup').getByRole('button', { name: await label('disable'), exact: true }).click()
  await expect(row.locator('.user-management__status')).toHaveText(await label('inactive'))
  await expect(page.locator('.user-management-confirm-popup:visible')).toHaveCount(0)
  await expect(row.getByRole('button', { name: await label('enable'), exact: true })).toBeEnabled()
  await row.getByRole('button', { name: await label('enable'), exact: true }).click()
  await page.locator('.user-management-confirm-popup').getByRole('button', { name: await label('enable'), exact: true }).click()
  await expect(row.locator('.user-management__status')).toHaveText(await label('active'))
  const evidence = path.resolve('tests/platform-users/evidence')
  await mkdir(evidence, { recursive: true })
  await expect(page.locator('.t-message')).toHaveCount(0, { timeout: 10000 })
  await page.mouse.move(0, 0)
  await page.screenshot({ path: path.join(evidence, 'real-admin-directory.png'), fullPage: true, animations: 'disabled' })
  await page.evaluate(() => window.__platformFixture.setTheme('dark'))
  await page.screenshot({ path: path.join(evidence, 'real-admin-directory-dark.png'), fullPage: true, animations: 'disabled' })
  await page.evaluate(() => window.__platformFixture.setTheme('light'))
  await page.getByRole('button', { name: '企业档案', exact: true }).click()
  await page.getByPlaceholder('搜索姓名、工号、部门或账号').fill('张三')
  await page.locator('.enterprise-users').getByRole('button', { name: '查询', exact: true }).click()
  await expect(page.locator('.enterprise-users tbody tr')).toHaveCount(1)
  await expect(page.locator('.enterprise-users tbody')).toContainText('张三1')
  await expect(page.locator('.enterprise-users tbody')).toContainText('001-A')
  await page.screenshot({ path: path.join(evidence, 'real-enterprise-profiles.png'), fullPage: true })
  await page.locator('.enterprise-users').getByRole('button', { name: '关闭', exact: true }).click()
  await row.getByRole('button', { name: await label('details'), exact: true }).click()
  await expect(page.locator('.account-details')).toContainText('个人 MCP Key')
  await expect(page.locator('.account-details')).toContainText('暂无有效空间成员关系')
  await page.screenshot({ path: path.join(evidence, 'real-account-details.png'), fullPage: true })
  await page.locator('.account-details').getByRole('button', { name: '关闭', exact: true }).click()
  await page.getByRole('button', { name: '批量管理', exact: true }).click()
  const workbook = XLSX.utils.book_new()
  XLSX.utils.book_append_sheet(workbook, XLSX.utils.json_to_sheet([
    { employee_no: 'EMP-26', username: 'must-not-overwrite', email: 'unchanged@example.test' },
    { employee_no: 'IMPORT-NEW', username: 'imported-employee', email: 'imported@example.test' },
    { employee_no: 'IMPORT-CONFLICT', username: 'platform-admin', email: 'admin@example.test' },
  ]), 'Employees')
  await page.getByLabel('导入人员 Excel').setInputFiles({
    name: 'employees.xlsx', mimeType: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
    buffer: XLSX.write(workbook, { type: 'buffer', bookType: 'xlsx' }),
  })
  await page.getByPlaceholder('留空则不分配空间').fill('42')
  await page.getByRole('button', { name: '预览 3 行', exact: true }).click()
  await expect(page.locator('.bulk-users tbody tr')).toHaveCount(3)
  await expect(page.locator('.bulk-users tbody')).toContainText('将创建 OA 预登记账号')
  const applyImport = async () => {
    const popup = page.locator('.bulk-users-confirm-popup:visible')
    await expect(popup).toHaveCount(0)
    const trigger = page.getByRole('button', { name: '确认执行', exact: true })
    await expect(trigger).toBeEnabled()
    await trigger.click()
    await expect(popup).toBeVisible()
    await popup
      .getByRole('button', { name: /确定|确认|Confirm/ }).click()
    await expect(popup).toHaveCount(0)
  }
  await applyImport()
  await expect(page.locator('.bulk-users tbody')).toContainText('已创建，待首次 OA 校验')
  await expect(page.locator('.bulk-users tbody')).toContainText('失败')
  await page.getByRole('button', { name: '预览 3 行', exact: true }).click()
  await expect(page.locator('.bulk-users tbody')).toContainText('复用已有账号')
  await applyImport()
  await expect(page.locator('.bulk-users tbody')).not.toContainText('已创建，待首次 OA 校验')
  await page.screenshot({ path: path.join(evidence, 'real-admin-users.png'), fullPage: true })
  console.log('PLATFORM_BROWSER_PASS: real isolated admin login, pagination, search, OA disable/enable, Excel preview/import/dedup/failures')
} catch (error) {
  const evidence = path.resolve('tests/platform-users/evidence')
  await mkdir(evidence, { recursive: true })
  await page?.screenshot({ path: path.join(evidence, 'failed-browser.png'), fullPage: true })
  throw error
} finally { await browser?.close(); vite.kill() }
