import { chromium, expect } from '@playwright/test'
import { spawn } from 'node:child_process'
import { existsSync } from 'node:fs'
import { mkdir } from 'node:fs/promises'
import path from 'node:path'

const vite = spawn(process.execPath, ['tests/tenant-members/server.mjs'], { env: process.env, stdio: 'pipe' })
let browser
const logs = []
vite.stderr.on('data', (chunk) => logs.push(chunk.toString()))
vite.stdout.on('data', (chunk) => logs.push(chunk.toString()))

async function launchBrowser() {
  const candidates = [
    process.env.CHROME_PATH,
    '/usr/bin/google-chrome',
    'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  ].filter(Boolean)
  const executablePath = candidates.find((p) => existsSync(p))
  return chromium.launch({
    ...(executablePath ? { executablePath } : {}),
    headless: true,
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
  })
}

async function checkPopupWithinViewport(page, label) {
  const popup = page.locator('.member-invite-popup-overlay .t-popup__content:visible')
  await expect(popup).toBeVisible()
  const metrics = await popup.evaluate((el) => {
    const rect = el.getBoundingClientRect()
    return {
      left: rect.left,
      top: rect.top,
      right: rect.right,
      bottom: rect.bottom,
      width: rect.width,
      height: rect.height,
      vw: window.innerWidth,
      vh: window.innerHeight,
    }
  })
  expect(metrics.left, `${label} left clipped: ${JSON.stringify(metrics)}`).toBeGreaterThanOrEqual(-1)
  expect(metrics.right, `${label} right clipped: ${JSON.stringify(metrics)}`).toBeLessThanOrEqual(metrics.vw + 1)
  expect(metrics.top, `${label} top clipped: ${JSON.stringify(metrics)}`).toBeGreaterThanOrEqual(-1)
  expect(metrics.bottom, `${label} bottom clipped: ${JSON.stringify(metrics)}`).toBeLessThanOrEqual(metrics.vh + 1)
}

try {
  const deadline = Date.now() + 30000
  for (;;) {
    try {
      if ((await fetch('http://127.0.0.1:18964/tests/tenant-members/index.html')).ok) break
    } catch {}
    if (Date.now() > deadline || vite.exitCode !== null) {
      throw new Error(`Vite unavailable: ${logs.join('')}`)
    }
    await new Promise((resolve) => setTimeout(resolve, 200))
  }

  browser = await launchBrowser()
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } })
  const pageErrors = []
  page.on('pageerror', (err) => pageErrors.push(err.message))
  page.on('console', (msg) => {
    if (msg.type() === 'error') console.error('BROWSER_CONSOLE_ERR:', msg.text())
  })
  await page.route('**/*', (route) =>
    new URL(route.request().url()).hostname === '127.0.0.1' ? route.continue() : route.abort(),
  )

  const evidence = path.resolve('tests/tenant-members/evidence')
  await mkdir(evidence, { recursive: true })

  // 1. Owner logs in with real email & password -> opens TenantMembers.
  await page.goto('http://127.0.0.1:18964/tests/tenant-members/index.html', { timeout: 60000 })
  await page.getByTestId('login-email').fill('owner@corp.test')
  await page.getByTestId('login-password').fill(process.env.INVITE_PASSWORD || '')
  await page.getByTestId('login-submit').click()
  await expect(page.getByTestId('session-user')).toContainText('owner@corp.test')

  // Explicit member search placeholder label check.
  await expect(page.getByPlaceholder('搜索当前空间成员')).toBeVisible()

  // 2. Click add (+) -> open picker -> default list shows 8 items without typing keyword.
  await page.getByRole('button', { name: '邀请成员' }).click()
  const picker = page.getByTestId('tenant-member-picker')
  await expect(picker).toBeVisible()
  await expect(page.getByPlaceholder('搜索姓名、OA账号、工号或邮箱')).toBeVisible()
  await expect(picker.locator('.tenant-member-picker__row')).toHaveCount(8)
  await expect(picker).not.toContainText('disabled.oa')
  await expect(picker).not.toContainText('deleted.oa')
  await checkPopupWithinViewport(page, 'desktop-1440x900')
  await page.screenshot({ path: path.join(evidence, '01-picker-default-list.png'), fullPage: true })

  // 3. Cross-page selection & search by Chinese XM, OA account, RJGH employee no, partial email.
  // Page 1 has sorted usernames: cand04.oa .. cand11.oa (since cand04 < limin < ...).
  await page.getByTestId('picker-row-u-cand-04').click()
  await expect(page.getByTestId('picker-selected')).toContainText('已选择 1 人')

  // Navigate to page 2 & verify selection preserved.
  await page.getByTestId('picker-pagination').locator('.t-pagination__btn-next').click()
  await expect(picker.locator('.tenant-member-picker__row').first()).toBeVisible()
  await expect(page.getByTestId('picker-selected')).toContainText('已选择 1 人')

  // Search Chinese XM ("张伟").
  const searchInput = page.getByTestId('picker-search').locator('input')
  await searchInput.fill('张伟')
  await expect(page.getByTestId('picker-row-u-cand-01')).toBeVisible()
  await expect(page.getByTestId('picker-row-u-cand-01')).toContainText('WeiZhang')
  await expect(page.getByTestId('picker-row-u-cand-01')).toContainText('GH0088')
  await page.getByTestId('picker-row-u-cand-01').click()
  await expect(page.getByTestId('picker-selected')).toContainText('已选择 2 人')

  // Search OA username ("limin_oa") then RJGH ("GH0103") then LIKE special char ("%").
  await searchInput.fill('limin_oa')
  await expect(page.getByTestId('picker-row-u-cand-02')).toBeVisible()
  await page.getByTestId('picker-row-u-cand-02').click()
  await expect(page.getByTestId('picker-selected')).toContainText('已选择 3 人')

  await searchInput.fill('GH0103')
  await expect(page.getByTestId('picker-row-u-cand-03')).toBeVisible()
  await searchInput.fill('%')
  await expect(page.getByTestId('picker-row-u-cand-03')).toBeVisible()
  await expect(picker.locator('.tenant-member-picker__row')).toHaveCount(1)

  // Verify pending row ("赵磊") is disabled and cannot be selected even if clicked.
  await searchInput.fill('赵磊')
  await expect(page.getByTestId('picker-row-u-pending')).toContainText('待接受')
  await expect(page.getByTestId('picker-row-u-pending')).toHaveAttribute('aria-disabled', 'true')
  await page.getByTestId('picker-row-u-pending').click({ force: true })
  await expect(page.getByTestId('picker-selected')).toContainText('已选择 3 人')

  // Remove one chip (u-cand-04) so final batch invites Zhang Wei & Li Min.
  await page.getByTestId('picker-selected').locator('.t-tag__icon-close').first().click()
  await expect(page.getByTestId('picker-selected')).toContainText('已选择 2 人')
  await page.screenshot({ path: path.join(evidence, '02-picker-crosspage-search.png'), fullPage: true })

  // 4. Submit batch invite (confirm -> clean batch closes popup, shows toast, updates pending table).
  await page.getByTestId('invite-submit').click()
  await page.getByTestId('invite-submit').click()
  await expect(page.locator('.t-message')).toContainText('已发出 2 条邀请')
  await expect(picker).toBeHidden()
  await expect(page.locator('.invite-fixture__workspace')).toContainText('zhangwei@corp.test')
  await expect(page.locator('.invite-fixture__workspace')).toContainText('limin@corp.test')
  await page.screenshot({ path: path.join(evidence, '03-batch-invite-pending-table.png'), fullPage: true })

  // 5. Multi-viewport popup boundary check (1280x720 & 390x844) with trigger pushed to mid-screen,
  //    mirroring real Settings modal when pending invitations sit above the + trigger.
  await page.evaluate(() => {
    const ws = document.querySelector('.invite-fixture__workspace')
    if (ws instanceof HTMLElement) ws.style.marginTop = '260px'
  })
  const openPickerBtn = page.getByRole('button', { name: '邀请成员' })
  await page.setViewportSize({ width: 1280, height: 720 })
  await page.waitForTimeout(350)
  await openPickerBtn.scrollIntoViewIfNeeded()
  await openPickerBtn.click()
  await expect(picker).toBeVisible()
  await page.waitForTimeout(200)
  await checkPopupWithinViewport(page, 'laptop-1280x720-mid')
  await page.screenshot({ path: path.join(evidence, '06-popup-1280x720.png'), fullPage: true })
  await page.locator('.invite-popup-footer .t-button:visible').first().click()
  await expect(picker).toBeHidden()

  await page.setViewportSize({ width: 390, height: 844 })
  await page.waitForTimeout(350)
  await openPickerBtn.scrollIntoViewIfNeeded()
  await openPickerBtn.click()
  await expect(picker).toBeVisible()
  await page.waitForTimeout(200)
  await checkPopupWithinViewport(page, 'mobile-390x844-mid')
  await page.screenshot({ path: path.join(evidence, '07-popup-390x844.png'), fullPage: true })
  await page.locator('.invite-popup-footer .t-button:visible').first().click()
  await expect(picker).toBeHidden()

  await page.evaluate(() => {
    const ws = document.querySelector('.invite-fixture__workspace')
    if (ws instanceof HTMLElement) ws.style.marginTop = ''
  })
  await page.setViewportSize({ width: 1440, height: 900 })

  // 6. Switch to invited user ("zhangwei@corp.test"), accept pending invite via real inbox UI.
  await page.getByTestId('switch-account-btn').click()
  await page.getByTestId('login-email').fill('zhangwei@corp.test')
  await page.getByTestId('login-password').fill(process.env.INVITE_PASSWORD || '')
  await page.getByTestId('login-submit').click()
  await expect(page.getByTestId('my-invitations-panel')).toContainText('研发协同空间')
  await page.locator('[data-testid^="accept-inv-"]').first().click()
  await expect(page.getByTestId('my-invites-empty')).toBeVisible()
  await page.screenshot({ path: path.join(evidence, '04-invitee-accept.png'), fullPage: true })

  // 7. Switch back to Owner -> confirm Zhang Wei appears in active members list.
  await page.getByTestId('switch-account-btn').click()
  await page.getByTestId('login-email').fill('owner@corp.test')
  await page.getByTestId('login-password').fill(process.env.INVITE_PASSWORD || '')
  await page.getByTestId('login-submit').click()
  await expect(page.locator('.data-table-shell')).toContainText('zhangwei@corp.test')
  await page.screenshot({ path: path.join(evidence, '05-owner-members-joined.png'), fullPage: true })

  expect(pageErrors).toEqual([])
  console.log(`INVITE_FULLSTACK_BROWSER_PASS pg=${process.env.INVITE_PG || 'false'}`)
} finally {
  if (browser) await browser.close()
  vite.kill()
}
