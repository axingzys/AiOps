import { beforeEach, describe, expect, it, vi } from 'vitest'

const requestMock = vi.hoisted(() => vi.fn())

vi.mock('@/utils/request', () => ({ default: requestMock }))

import {
  getStorageWorkbenchPolicies,
  getStorageWorkbenchVolumes,
  type StorageWorkbenchPolicyPage,
  type StorageWorkbenchVolume
} from './storageWorkbench'

describe('storage workbench API client', () => {
  beforeEach(() => {
    requestMock.mockReset()
    requestMock.mockResolvedValue({})
  })

  it('loads volumes from the canonical GET endpoint and forwards query cancellation', async () => {
    const controller = new AbortController()
    const params = {
      q: 'mysql',
      namespace: 'apps',
      status: 'Pending',
      attention: true,
      storageClass: 'fast',
      page: 2,
      pageSize: 25
    }

    await getStorageWorkbenchVolumes(20, params, { signal: controller.signal })

    expect(requestMock).toHaveBeenCalledOnce()
    expect(requestMock).toHaveBeenCalledWith({
      url: '/api/v1/plugins/kubernetes/clusters/20/storage/v3/volumes',
      method: 'get',
      params,
      signal: controller.signal,
      skipErrorMessage: true
    })
  })

  it('loads policies from the canonical GET endpoint and forwards query cancellation', async () => {
    const controller = new AbortController()
    const params = {
      q: 'nfs',
      attention: true
    }

    await getStorageWorkbenchPolicies(20, params, { signal: controller.signal })

    expect(requestMock).toHaveBeenCalledOnce()
    expect(requestMock).toHaveBeenCalledWith({
      url: '/api/v1/plugins/kubernetes/clusters/20/storage/v3/classes',
      method: 'get',
      params,
      signal: controller.signal,
      skipErrorMessage: true
    })
  })

  it('keeps collection visibility and usage scope in the response contract', () => {
    const volume: StorageWorkbenchVolume = {
      id: 'claim:apps/data',
      kind: 'claim',
      name: 'data',
      phase: 'Bound',
      usage: {
        status: 'collected',
        scope: 'backend',
        sharedBackend: true
      },
      consumerStatus: 'denied',
      consumerCount: 0,
      findings: []
    }
    const policies: StorageWorkbenchPolicyPage = {
      snapshotAt: '2026-09-05T00:00:00Z',
      dataStatus: {
        kubernetesApi: 'partial',
        metrics: 'not_collected',
        consumers: 'denied'
      },
      items: [{
        name: 'shared',
        isDefault: true,
        provisioner: 'example.io/shared',
        allowExpansion: true,
        volumeCount: 0,
        attentionCount: 0,
        relatedVolumesStatus: 'partial',
        attentionStatus: 'partial',
        findings: []
      }],
      total: 1
    }

    expect(volume.usage).toMatchObject({ scope: 'backend', sharedBackend: true })
    expect(volume.consumerStatus).toBe('denied')
    expect(policies.dataStatus.kubernetesApi).toBe('partial')
    expect(policies.items[0].relatedVolumesStatus).toBe('partial')
  })
})
