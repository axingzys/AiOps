import { beforeEach, describe, expect, it, vi } from 'vitest'
const request = vi.hoisted(() => vi.fn())
vi.mock('@/utils/request', () => ({ default: request }))
import { createApplication, createApplicationBinding, createApplicationNote, deleteApplicationBinding, getApplicationTimeline, previewApplicationBinding } from './applications'
describe('private application API requests', () => {
  beforeEach(() => request.mockReset())
  it('keeps explicit identities, app fields, fixed windows and user note category in request bodies', async () => {
    const external = { kind: 'external' as const, externalRef: { kind: 'database' as const, id: 7, identity: 'resolved-identity' } }
    await createApplication({ name: 'checkout', owner: 'ops', environment: 'staging', businessSystem: 'shop', description: 'app' })
    await previewApplicationBinding('app-id', { ...external, externalRef: { ...external.externalRef, identity: '' } })
    await createApplicationBinding('app-id', external)
    await deleteApplicationBinding('app-id', 'binding-id')
    await getApplicationTimeline('app-id', { from: '2026-10-03T00:00:00Z', to: '2026-10-03T01:00:00Z' })
    await createApplicationNote('app-id', 'assessment', 'This is a user assessment')
    expect(request.mock.calls[0][0].data).toMatchObject({ owner: 'ops', environment: 'staging', businessSystem: 'shop' })
    expect(request.mock.calls[1][0]).toMatchObject({ url: expect.stringContaining('/bindings/preview'), method: 'post', data: { externalRef: { identity: '' } } })
    expect(request.mock.calls[2][0]).toMatchObject({ data: external })
    expect(request.mock.calls[3][0]).toMatchObject({ url: expect.stringContaining('/applications/app-id/bindings/binding-id'), method: 'delete' })
    expect(request.mock.calls[4][0].params).toEqual({ from: '2026-10-03T00:00:00Z', to: '2026-10-03T01:00:00Z' })
    expect(request.mock.calls[5][0].data).toEqual({ category: 'assessment', text: 'This is a user assessment' })
  })
})
