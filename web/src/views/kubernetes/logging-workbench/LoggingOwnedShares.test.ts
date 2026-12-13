import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
const api = vi.hoisted(() => ({ listLoggingShares: vi.fn(), revokeLoggingShare: vi.fn() }))
vi.mock('@/api/kubernetes', () => api)
import LoggingOwnedShares from './LoggingOwnedShares.vue'
const item = { queryId: 'q1', shareId: 'share-1', scope: 'namespace', namespace: 'orders', expiresAt: '2099-01-01T00:00:00Z', createdAt: '2026-10-13T00:00:00Z' }
let wrapper: VueWrapper | undefined
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(yes => { resolve = yes }); return { promise, resolve } }
async function render() {
  wrapper = mount(LoggingOwnedShares, { props: { clusterId: 7, linkFor: id => `https://opshub.example/kubernetes/logging?shareId=${id}` } })
  await flushPromises()
  return wrapper
}
beforeEach(() => {
  api.listLoggingShares.mockReset().mockResolvedValue({ items: [item], truncated: false })
  api.revokeLoggingShare.mockReset().mockResolvedValue({ shareId: item.shareId, revoked: true })
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined })
describe('owned logging shares', () => {
  it('revokes only the selected share and cannot be repopulated by an older list response', async () => {
    const viewer = await render()
    const oldList = deferred<{ items: typeof item[]; truncated: boolean }>()
    api.listLoggingShares.mockReturnValueOnce(oldList.promise)
    await viewer.findAll('button').find(button => button.text() === '刷新列表')!.trigger('click')
    await viewer.findAll('button').find(button => button.text() === '撤销链接')!.trigger('click')
    await flushPromises()
    expect(api.revokeLoggingShare).toHaveBeenCalledWith(7, 'share-1')
    expect(viewer.emitted('revoked')).toEqual([['share-1']])
    oldList.resolve({ items: [item], truncated: false })
    await flushPromises()
    expect(viewer.findAll('li')).toHaveLength(0)
    expect(viewer.text()).toContain('分享链接已撤销')
  })

  it('ignores a revoke response after switching away and back to the original cluster', async () => {
    const pending = deferred<{ revoked: boolean }>()
    api.revokeLoggingShare.mockReturnValueOnce(pending.promise)
    const viewer = await render()
    await viewer.findAll('button').find(button => button.text() === '撤销链接')!.trigger('click')
    await viewer.setProps({ clusterId: 8 }); await flushPromises()
    await viewer.setProps({ clusterId: 7 }); await flushPromises()
    pending.resolve({ revoked: true }); await flushPromises()
    expect(viewer.emitted('revoked')).toBeUndefined()
    expect(viewer.findAll('li')).toHaveLength(1)
  })

  it('clears the list and reports authorization loss on revocation', async () => {
    api.revokeLoggingShare.mockRejectedValueOnce({ response: { status: 403 }, message: '日志权限已撤销' })
    const viewer = await render()
    await viewer.findAll('button').find(button => button.text() === '撤销链接')!.trigger('click')
    await flushPromises()
    expect(viewer.findAll('li')).toHaveLength(0)
    expect(viewer.emitted('denied')).toHaveLength(1)
    expect(viewer.text()).toContain('日志权限已撤销')
  })
})
