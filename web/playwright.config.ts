import { defineConfig, devices } from '@playwright/test'

const baseURL = process.env.PLAYWRIGHT_BASE_URL || 'http://127.0.0.1:4173'

const viewportProjects = [
  { name: 'desktop-1920', viewport: { width: 1920, height: 1080 } },
  { name: 'desktop-1440', viewport: { width: 1440, height: 900 } },
  { name: 'tablet-1024', viewport: { width: 1024, height: 768 } },
  { name: 'tablet-768', viewport: { width: 768, height: 1024 } },
  { name: 'mobile-390', viewport: { width: 390, height: 844 } },
]

export default defineConfig({
  testDir: './e2e',
  testMatch: '**/*.mock.spec.ts',
  outputDir: './node_modules/.cache/playwright/test-results',
  snapshotPathTemplate: '{testDir}/snapshots/{testFilePath}/{arg}-{projectName}{ext}',
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 2 : 0,
  workers: process.env.CI ? 2 : undefined,
  reporter: process.env.CI
    ? [
        ['line'],
        ['html', { open: 'never', outputFolder: 'node_modules/.cache/playwright/report' }],
        ['junit', { outputFile: 'node_modules/.cache/playwright/test-results/junit.xml' }],
      ]
    : [['list'], ['html', { open: 'never', outputFolder: 'node_modules/.cache/playwright/report' }]],
  expect: {
    timeout: 8_000,
  },
  use: {
    ...devices['Desktop Chrome'],
    baseURL,
    locale: 'zh-CN',
    timezoneId: 'Asia/Shanghai',
    colorScheme: 'light',
    contextOptions: { reducedMotion: 'reduce' },
    actionTimeout: 8_000,
    navigationTimeout: 15_000,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    video: 'retain-on-failure',
  },
  projects: viewportProjects.map(project => ({
    name: project.name,
    use: { viewport: project.viewport },
  })),
  webServer: {
    command: 'npm run dev:e2e',
    url: baseURL,
    timeout: 120_000,
    reuseExistingServer: !process.env.CI,
  },
})
