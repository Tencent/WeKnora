import { defineConfig } from '@playwright/test'
export default defineConfig({
  testDir: '.', testMatch: '*.spec.ts', workers: 1, timeout: 120000,
  outputDir: '../../test-results/upload-reliability', reporter: [['list'], ['json', { outputFile: '../../test-results/upload-reliability/results.json' }]],
  use: {
    baseURL: 'http://127.0.0.1:4239', viewport: { width: 1600, height: 1000 }, headless: true,
    launchOptions: process.platform === 'win32' ? { executablePath: 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe', args: ['--no-proxy-server'] } : {},
    screenshot: 'only-on-failure', trace: 'retain-on-failure',
  },
  webServer: {
    command: 'npm run preview -- --host 127.0.0.1 --port 4239 --strictPort',
    url: 'http://127.0.0.1:4239', reuseExistingServer: !process.env.CI, timeout: 120000,
  },
})
