import { chromium, expect } from '@playwright/test'
import { spawn } from 'node:child_process'
import { mkdir } from 'node:fs/promises'
import path from 'node:path'
const vite = spawn(process.execPath, ['tests/platform-users/server.mjs'], { env: process.env, stdio: 'pipe' })
let browser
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
  const page = await browser.newPage({ viewport: { width: 1440, height: 1100 } })
  page.on('pageerror', error => console.error('PLATFORM_PAGE_ERROR:', error.message))
  await page.route('**/*', route => new URL(route.request().url()).hostname === '127.0.0.1' ? route.continue() : route.abort())
  await page.goto('http://127.0.0.1:18963/tests/platform-users/index.html')
  await page.getByLabel('Password', { exact: true }).fill(process.env.PLATFORM_USER_PASSWORD)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  const table = page.locator('.user-management__table')
  await expect(table).toBeVisible()
  await expect(table.locator('tbody tr')).toHaveCount(20)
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
  await row.getByRole('button', { name: await label('enable'), exact: true }).click()
  await page.locator('.user-management-confirm-popup').getByRole('button', { name: await label('enable'), exact: true }).click()
  await expect(row.locator('.user-management__status')).toHaveText(await label('active'))
  const evidence = path.resolve('tests/platform-users/evidence')
  await mkdir(evidence, { recursive: true })
  await page.screenshot({ path: path.join(evidence, 'real-admin-users.png'), fullPage: true })
  console.log('PLATFORM_BROWSER_PASS: real isolated admin login, backend pagination, cross-page search, OA disable/enable')
} finally { await browser?.close(); vite.kill() }
