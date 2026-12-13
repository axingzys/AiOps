import { expect, test } from '@playwright/test'

test('历史 Guacamole 录像使用本地解码器播放，无旧服务请求', async ({ page }) => {
  const errors: string[] = []
  const oldServiceRequests: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('request', request => {
    if (new URL(request.url()).pathname.startsWith('/guacamole/')) oldServiceRequests.push(request.url())
  })
  const instruction = (...parts: string[]) => parts.map(part => `${part.length}.${part}`).join(',') + ';'
  const fixture = [
    instruction('size', '0', '64', '48'),
    instruction('rect', '0', '0', '0', '64', '48'),
    instruction('cfill', '14', '0', '20', '120', '200', '255'),
    instruction('sync', '0'), instruction('sync', '1000'),
  ].join('')
  await page.route('**/legacy-recording.guac', route => route.fulfill({ contentType: 'text/plain', body: fixture }))
  await page.route('**/legacy-player-fixture', route => route.fulfill({ contentType: 'text/html', body: `
    <html><head><title>Legacy playback fixture</title></head><body><div id="app"></div>
    <script type="module">
      import { createApp } from '/node_modules/.vite/deps/vue.js';
      import ElementPlus from '/node_modules/.vite/deps/element-plus.js';
      import Player from '/src/views/asset/components/GuacamoleRecordingPlayer.vue';
      createApp(Player, { src: '/legacy-recording.guac', autoplay: true }).use(ElementPlus).mount('#app');
    </script></body></html>` }))
  await page.goto('/legacy-player-fixture')
  await expect(page.locator('.guac-player-time').last()).toHaveText('00:01')
  await expect.poll(() => page.locator('.guac-player-display-host canvas').evaluateAll(canvases => canvases.some(element => {
    const canvas = element as HTMLCanvasElement
    if (!canvas.width || !canvas.height) return false
    const color = canvas.getContext('2d')!.getImageData(10, 10, 1, 1).data
    return color[0] === 20 && color[1] === 120 && color[2] === 200 && color[3] === 255
  }))).toBe(true)
  expect(await page.evaluate(() => (window as any).Guacamole.API_VERSION)).toBe('1.6.0')
  expect(oldServiceRequests).toEqual([])
  expect(errors).toEqual([])
})
