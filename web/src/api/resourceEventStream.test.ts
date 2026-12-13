import { afterEach, describe, expect, it, vi } from 'vitest'
import { parseResourceStreamBlock, ResourceStreamError, watchResourceEvents } from './resourceEventStream'

describe('resource event stream transport', () => {
  afterEach(() => localStorage.removeItem('token'))
  it('reads split CRLF/UTF-8 records and puts the credential only in the header', async () => {
    localStorage.setItem('token', 'sensitive-token')
    const bytes = new TextEncoder().encode('event: sync-status\r\ndata: {"status":"watching","refreshRequired":true}\r\n\r\nevent: resource-updated\r\ndata: {"status":"运行中"}\r\n\r\n')
    const body = new ReadableStream({ start(controller) { for (let index = 0; index < bytes.length; index += 3) controller.enqueue(bytes.slice(index, index + 3)); controller.close() } })
    const fetchMock = vi.fn().mockResolvedValue(new Response(body, { headers: { 'content-type': 'text/event-stream' } }))
    vi.stubGlobal('fetch', fetchMock)
    const events: unknown[] = []
    await watchResourceEvents({ clusterId: 2, namespace: 'team-a', kinds: ['Pod', 'Deployment'] }, new AbortController().signal, event => events.push(event))
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/plugins/kubernetes/clusters/2/resource-events?namespace=team-a&kinds=Pod%2CDeployment')
    expect(fetchMock.mock.calls[0][1].headers).toEqual({ Accept: 'text/event-stream', Authorization: 'Bearer sensitive-token' })
    expect(events).toEqual([{ event: 'sync-status', data: { status: 'watching', refreshRequired: true } }, { event: 'resource-updated', data: { status: '运行中' } }])
  })
  it('distinguishes permission loss and rejects malformed events', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ message: 'permission denied' }), { status: 403 })))
    await expect(watchResourceEvents({ clusterId: 2, namespace: 'team', kinds: ['Pod'] }, new AbortController().signal, vi.fn())).rejects.toMatchObject({ status: 403, message: 'permission denied' })
    expect(new ResourceStreamError('denied', 403)).toBeInstanceOf(Error)
    expect(parseResourceStreamBlock(': keepalive')).toBeNull()
    expect(() => parseResourceStreamBlock('event: resource-added\ndata: {')).toThrow('实时事件格式无效')
  })
})
