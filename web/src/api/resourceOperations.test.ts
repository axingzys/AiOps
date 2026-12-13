import { beforeEach, describe, expect, it, vi } from 'vitest'
const request = vi.hoisted(() => vi.fn())
vi.mock('@/utils/request', () => ({ default: request }))
import { cancelResourceOperation, createInspectionBatch, getResourceOperationEvents, submitResourceAction } from './resourceOperations'
import { createHelmPlan, submitHelmPlan } from './helmChanges'
describe('durable resource operation contracts', () => {
  beforeEach(() => request.mockReset().mockResolvedValue({}))
  it('binds destructive submissions to cluster, UID, resourceVersion and idempotency key', async () => {
    const target = { clusterId: 2, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'prod', name: 'api', uid: 'uid-current', resourceVersion: '10' }
    await submitResourceAction(2, { action: 'deployment-rollback', target, parameters: { revision: '3' }, idempotencyKey: 'same-on-retry' })
    expect(request).toHaveBeenCalledWith(expect.objectContaining({ url: '/api/v1/plugins/kubernetes/clusters/2/resource-actions', method: 'post', data: { action: 'deployment-rollback', target, parameters: { revision: '3' }, idempotencyKey: 'same-on-retry' } }))
    await getResourceOperationEvents('op-1', 13)
    expect(request.mock.calls[1][0]).toMatchObject({ method: 'get', params: { after: 13 } })
    await cancelResourceOperation('op-1')
    expect(request.mock.calls[2][0]).toMatchObject({ method: 'post', url: '/api/v1/plugins/kubernetes/resource-operations/op-1/cancel' })
  })
  it('separates Helm plan generation from execution and preserves all inspection targets', async () => {
    await createHelmPlan(2, { action: 'install', namespace: 'prod', releaseName: 'api', chartArchive: 'chart', valuesYaml: 'key: secret' })
    await submitHelmPlan(2, { planId: 'plan-1', planDigest: 'digest', idempotencyKey: 'retry-key' })
    expect(request.mock.calls[1][0].data).toEqual({ planId: 'plan-1', planDigest: 'digest', idempotencyKey: 'retry-key' })
    expect(JSON.stringify(request.mock.calls[1][0])).not.toContain('secret')
    await createInspectionBatch({ clusterIds: [2, 3], options: { checkCluster: true } as any, idempotencyKey: 'batch-key' })
    expect(request.mock.calls[2][0].data.clusterIds).toEqual([2, 3])
  })
})
