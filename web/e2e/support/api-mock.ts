import type { Page } from '@playwright/test'

export async function seedReadOnlySession(page: Page, token = 'e2e-read-only-token') {
  await page.addInitScript(token => {
    window.localStorage.setItem('token', token)
    window.localStorage.removeItem('mfa_setup_required')
    window.localStorage.removeItem('opshub.layout.sidebarCollapsed')
  }, token)
}
