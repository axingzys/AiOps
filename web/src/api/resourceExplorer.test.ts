import { beforeEach, describe, expect, it, vi } from 'vitest'
const request = vi.hoisted(() => vi.fn())
vi.mock('@/utils/request', () => ({ default: request }))
import { getHelmRelease, getHelmReleaseHistory, getResourceGraph, listHelmReleases, searchResources } from './resourceExplorer'

describe('read-only explorer API contracts', () => {
  beforeEach(() => request.mockReset().mockResolvedValue({}))
  it('preserves the search scope on pagination and the UID when reading a graph', async () => {
    await searchResources({ clusterIds: [2, 3], kinds: ['Pod', 'Deployment'], namespace: 'prod', q: 'api', cursor: 'opaque', limit: 50 })
    expect(request.mock.calls[0][0]).toMatchObject({ method: 'get', params: { clusterIds: '2,3', kinds: 'Pod,Deployment', namespace: 'prod', q: 'api', cursor: 'opaque', limit: 50 } })
    await getResourceGraph({ clusterId: 2, apiGroup: '', version: 'v1', resource: 'pods', kind: 'Pod', namespace: 'prod', name: 'api', uid: 'current-uid', resourceVersion: '12' })
    expect(request.mock.calls[1][0]).toMatchObject({ method: 'get', url: '/api/v1/plugins/kubernetes/clusters/2/resource-graph', params: { kind: 'Pod', namespace: 'prod', name: 'api', uid: 'current-uid' } })
  })
  it('requests Helm metadata and history without mutation or unredaction flags', async () => {
    await listHelmReleases(2, 'prod', 'configmaps')
    await getHelmRelease(2, 'prod', 'release', 'configmaps', 3)
    await getHelmReleaseHistory(2, 'prod', 'release', 'configmaps')
    expect(request.mock.calls.every(([config]) => config.method === 'get')).toBe(true)
    expect(request.mock.calls.map(([config]) => config.params)).toEqual([{ namespace: 'prod', storage: 'configmaps' }, { storage: 'configmaps', revision: 3 }, { storage: 'configmaps' }])
  })
})
