import AxeBuilder from '@axe-core/playwright'
import { expect, type Locator, type Page, type TestInfo } from '@playwright/test'

type BrowserIssue = {
  kind: 'console' | 'pageerror' | 'requestfailed' | 'response'
  message: string
}

export class BrowserDiagnostics {
  readonly issues: BrowserIssue[] = []

  install(page: Page) {
    page.on('console', message => {
      if (message.type() === 'error') {
        this.issues.push({ kind: 'console', message: message.text() })
      }
    })
    page.on('pageerror', error => {
      this.issues.push({ kind: 'pageerror', message: error.message })
    })
    page.on('requestfailed', request => {
      // Switching clusters intentionally aborts the superseded catalog read.
      // Treat browser-level cancellation as expected, while retaining every
      // actual DNS/transport/TLS failure as a gate violation.
      if (/ERR_ABORTED|NS_BINDING_ABORTED/i.test(request.failure()?.errorText || '')) return
      this.issues.push({
        kind: 'requestfailed',
        message: `${request.method()} ${request.url()}: ${request.failure()?.errorText || 'unknown failure'}`,
      })
    })
    page.on('response', response => {
      if (response.status() >= 400) {
        this.issues.push({
          kind: 'response',
          message: `${response.status()} ${response.request().method()} ${response.url()}`,
        })
      }
    })
  }

  assertClean() {
    expect(this.issues, 'browser console/network diagnostics').toEqual([])
  }
}

export async function assertNoSeriousAccessibilityViolations(page: Page) {
  // Sample settled dialog colours. Element Plus keeps its entrance transition
  // even with reduced motion, so an immediate audit measures blended text.
  await page.evaluate(async () => {
    await Promise.all(document.getAnimations()
      .filter(animation => Number.isFinite(animation.effect?.getComputedTiming().endTime))
      .map(animation => animation.finished.catch(() => undefined)))
  })
  const results = await new AxeBuilder({ page })
    .analyze()
  const blocking = results.violations.filter(violation => (
    violation.impact === 'serious' || violation.impact === 'critical'
  ))
  expect(blocking, 'serious or critical axe violations').toEqual([])
}

export async function assertNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(() => ({
    viewport: document.documentElement.clientWidth,
    document: document.documentElement.scrollWidth,
    body: document.body.scrollWidth,
  }))
  expect(overflow.document, `document is wider than viewport: ${JSON.stringify(overflow)}`)
    .toBeLessThanOrEqual(overflow.viewport + 1)
  expect(overflow.body, `body is wider than viewport: ${JSON.stringify(overflow)}`)
    .toBeLessThanOrEqual(overflow.viewport + 1)
}

export async function assertNotObscured(locator: Locator) {
  await expect(locator).toBeVisible()
  await locator.scrollIntoViewIfNeeded()
  const unobscured = await locator.evaluate(element => {
    const rect = element.getBoundingClientRect()
    const x = Math.min(window.innerWidth - 1, Math.max(0, rect.left + rect.width / 2))
    const y = Math.min(window.innerHeight - 1, Math.max(0, rect.top + rect.height / 2))
    const hit = document.elementFromPoint(x, y)
    return Boolean(hit && (hit === element || element.contains(hit) || hit.contains(element)))
  })
  expect(unobscured, 'critical action is obscured at its centre point').toBe(true)
}

export async function assertWithinViewport(locator: Locator) {
  await expect(locator).toBeVisible()
  const position = await locator.evaluate(element => {
    const rect = element.getBoundingClientRect()
    return {
      top: rect.top,
      right: rect.right,
      bottom: rect.bottom,
      left: rect.left,
      viewportWidth: window.innerWidth,
      viewportHeight: window.innerHeight,
    }
  })
  expect(position.left, 'element starts outside the viewport').toBeGreaterThanOrEqual(-1)
  expect(position.top, 'element starts above the viewport').toBeGreaterThanOrEqual(-1)
  expect(position.right, 'element ends outside the viewport').toBeLessThanOrEqual(position.viewportWidth + 1)
  expect(position.bottom, 'element is below the first viewport').toBeLessThanOrEqual(position.viewportHeight + 1)
}

export async function assertNotOverlapping(first: Locator, second: Locator) {
  await expect(first).toBeVisible()
  await expect(second).toBeVisible()
  const firstBox = await first.boundingBox()
  const secondBox = await second.boundingBox()
  expect(firstBox, 'first element has no layout box').not.toBeNull()
  expect(secondBox, 'second element has no layout box').not.toBeNull()
  if (!firstBox || !secondBox) return

  const overlaps = !(
    firstBox.x + firstBox.width <= secondBox.x
    || secondBox.x + secondBox.width <= firstBox.x
    || firstBox.y + firstBox.height <= secondBox.y
    || secondBox.y + secondBox.height <= firstBox.y
  )
  expect(overlaps, 'critical controls overlap').toBe(false)
}

export async function assertKeyboardEntry(page: Page) {
  await page.locator('body').click({ position: { x: 1, y: 1 } })
  await page.keyboard.press('Tab')
  const focus = await page.evaluate(() => {
    const element = document.activeElement as HTMLElement | null
    return { tag: element?.tagName || '', disabled: Boolean(element?.hasAttribute('disabled')) }
  })
  expect(focus.tag, 'Tab must move focus into an interactive element').not.toBe('BODY')
  expect(focus.disabled, 'keyboard focus must not land on a disabled control').toBe(false)
}

const locatorOwnsFocus = async (locator: Locator): Promise<boolean> => locator.evaluate(element => (
  element === document.activeElement || element.contains(document.activeElement)
))

/**
 * Uses only forward Tab navigation to prove that controls occur in the real
 * document focus order. Direct locator.focus() would hide broken tabindex,
 * inert or overlay behavior.
 */
export async function assertKeyboardSequence(page: Page, targets: readonly Locator[]) {
  await page.locator('body').click({ position: { x: 1, y: 1 } })
  for (const target of targets) {
    await expect(target).toBeVisible()
    let reached = await locatorOwnsFocus(target)
    for (let attempt = 0; !reached && attempt < 40; attempt += 1) {
      await page.keyboard.press('Tab')
      reached = await locatorOwnsFocus(target)
    }
    expect(reached, 'keyboard focus did not reach the expected control in document order').toBe(true)
    await expect(target).toBeEnabled()
  }
}

export async function attachFullPageScreenshot(page: Page, testInfo: TestInfo) {
  const path = testInfo.outputPath(`workbench-${testInfo.project.name}.png`)
  await page.screenshot({ path, fullPage: true, animations: 'disabled' })
  await testInfo.attach('workbench', { path, contentType: 'image/png' })
}
