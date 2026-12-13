import { describe, expect, it } from 'vitest'
import type { ResourceRef } from '@/api/resourceExplorer'
import { parseClusterIds, resourceIdentity, resourceLocation, searchSignature, explorerView } from './resourceExplorerModel'

const resource: ResourceRef = { clusterId: 7, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'prod', name: 'api', uid: 'uid-a', resourceVersion: '10' }

describe('resource explorer identity and restored scope', () => {
  it('discards unauthorized, invalid and duplicate clusters from shared links', () => {
    expect(parseClusterIds('7,8,9,7,0,-1,foo,7.5', [7, 9])).toEqual([7, 9])
    expect(parseClusterIds(['7'], [7])).toEqual([])
    expect(explorerView('arbitrary-view')).toBe('search')
  })
  it('distinguishes recreated objects and clusters but not API-version aliases', () => {
    expect(resourceIdentity(resource)).not.toBe(resourceIdentity({ ...resource, uid: 'uid-b' }))
    expect(resourceIdentity(resource)).not.toBe(resourceIdentity({ ...resource, clusterId: 9 }))
    expect(resourceIdentity(resource)).toBe(resourceIdentity({ ...resource, version: 'v1beta1' }))
  })
  it('changes the pagination scope when filters change, not when order changes', () => {
    const query = { clusterIds: [7, 9], kinds: ['Deployment', 'Pod'], namespace: 'prod', q: 'api' }
    expect(searchSignature(query)).toBe(searchSignature({ ...query, clusterIds: [9, 7], kinds: ['Pod', 'Deployment'] }))
    expect(searchSignature(query)).not.toBe(searchSignature({ ...query, namespace: 'other' }))
  })
  it('deep links workload details with the exact cluster, namespace and UID', () => {
    expect(resourceLocation(resource)).toEqual({ path: '/kubernetes/workloads', query: { clusterId: '7', namespace: 'prod', tab: 'deployments', name: 'api', uid: 'uid-a', open: 'detail' } })
    expect(resourceLocation({ ...resource, kind: 'UnknownKind' })).toBeNull()
  })
})
