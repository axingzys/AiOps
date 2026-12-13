import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { expect, test } from '@playwright/test'

test('桌面审计列表绕过浏览器缓存的旧代理重定向环路', async ({ page, baseURL }) => {
  const collection = '/api/v1/desktop-sessions'
  const oldQuery = '?page=1&pageSize=10&scope=all'
  let fixed = false
  let readsAfterFix = 0
  const server = createServer((request, response) => {
    if (!request.url?.startsWith(collection)) {
      response.setHeader('Content-Type', 'text/html')
      response.end('<!doctype html><title>Desktop audit redirect cache</title>')
      return
    }
    if (!fixed) {
      response.statusCode = 301
      response.setHeader('Location', request.url.includes('/?')
        ? request.url.replace('/?', '?') : request.url.replace('?', '/?'))
      response.end()
      return
    }
    readsAfterFix++
    response.setHeader('Content-Type', 'application/json')
    response.end(JSON.stringify({ code: 0, data: { list: [{ id: 42 }], total: 1 } }))
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  try {
    // Playwright route interception disables the HTTP cache; use a real server
    // so Chromium retains both redirects even after the proxy is repaired.
    await page.goto(`http://127.0.0.1:${(server.address() as AddressInfo).port}`)
    const readOldURL = () => page.evaluate(async path => {
      try { await fetch(path); return true } catch { return false }
    }, collection + oldQuery)
    expect(await readOldURL()).toBe(false)
    fixed = true
    expect(await readOldURL()).toBe(false)
    expect(readsAfterFix).toBe(0)

    const result = await page.evaluate(async moduleURL => {
      const { getDesktopSessions } = await import(/* @vite-ignore */ moduleURL)
      return getDesktopSessions({ page: 1, pageSize: 10, scope: 'all' })
    }, `${baseURL}/src/api/host.ts`)
    expect(result).toEqual({ list: [{ id: 42 }], total: 1 })
    expect(readsAfterFix).toBe(1)
  } finally {
    server.closeAllConnections()
    await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()))
  }
})
