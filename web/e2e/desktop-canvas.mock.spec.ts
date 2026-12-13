import { expect, test } from '@playwright/test'

test('真实 IronRDP 画布初始化后可见并可获得输入焦点', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.route('**/desktop-canvas-fixture', route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><html><head><style>
      body { margin: 0; height: 100vh; display: flex; flex-direction: column; }
      header { height: 64px; flex-shrink: 0; }
      #surface { flex: 1; min-height: 0; overflow: hidden; }
    </style></head><body><header>Desktop canvas</header><div id="surface"></div>
    <script type="module">
      import { createIronRdpClient } from '/src/components/desktop/ironRdpClient.ts';
      const controller = new AbortController();
      const client = await createIronRdpClient(document.querySelector('#surface'), controller.signal, () => {});
      const canvas = client.canvas();
      canvas.getContext('2d').fillStyle = '#1478c8';
      canvas.getContext('2d').fillRect(0, 0, canvas.width, canvas.height);
      window.disposeDesktop = () => { controller.abort(); client.dispose(); };
      document.body.dataset.ready = 'true';
    </script></body></html>`,
  }))
  await page.goto('/desktop-canvas-fixture')
  await expect(page.locator('body')).toHaveAttribute('data-ready', 'true')

  // Use the published SDK, not a canvas stub: its screen starts hidden even
  // while RDP decoding and canvas recording continue normally.
  const canvas = page.locator('iron-remote-desktop canvas')
  await expect(canvas).toBeVisible()
  const surface = (await page.locator('#surface').boundingBox())!
  const bounds = (await canvas.boundingBox())!
  expect(bounds.width).toBeGreaterThan(0)
  expect(bounds.height).toBeGreaterThan(0)
  expect(bounds.x).toBeGreaterThanOrEqual(surface.x)
  expect(bounds.y).toBeGreaterThanOrEqual(surface.y)
  expect(bounds.x + bounds.width).toBeLessThanOrEqual(surface.x + surface.width + 1)
  expect(bounds.y + bounds.height).toBeLessThanOrEqual(surface.y + surface.height + 1)
  await canvas.hover()
  await expect(canvas).toBeFocused()
  await page.evaluate(() => (window as any).disposeDesktop())
  await expect(page.locator('iron-remote-desktop')).toHaveCount(0)
  expect(errors).toEqual([])
})
