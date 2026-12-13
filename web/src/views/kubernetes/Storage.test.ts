import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Storage from './Storage.vue'

const mocks = vi.hoisted(() => ({
  getClusterList: vi.fn(),
  getStorageCapabilities: vi.fn(),
  getStorageSnapshots: vi.fn(),
  getStorageWorkbenchVolumes: vi.fn(),
  getStorageWorkbenchPolicies: vi.fn(),
  getStorageResourceDetail: vi.fn(),
  getStorageResourceEvents: vi.fn(),
  getStorageCSI: vi.fn()
}))

vi.mock('@/api/kubernetes', () => ({ getClusterList: mocks.getClusterList }))
vi.mock('@/api/storagePlans', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/storagePlans')>()
  return { ...actual, getStorageCapabilities: mocks.getStorageCapabilities }
})
vi.mock('@/api/storageSnapshots', () => ({ getStorageSnapshots: mocks.getStorageSnapshots }))
vi.mock('@/api/storageCSI', () => ({ getStorageCSI: mocks.getStorageCSI }))
vi.mock('@/api/storageWorkbench', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/storageWorkbench')>()
  return {
    ...actual,
    getStorageWorkbenchVolumes: mocks.getStorageWorkbenchVolumes,
    getStorageWorkbenchPolicies: mocks.getStorageWorkbenchPolicies,
    getStorageResourceDetail: mocks.getStorageResourceDetail,
    getStorageResourceEvents: mocks.getStorageResourceEvents
  }
})

const volumePage = {
  snapshotAt: new Date().toISOString(),
  summary: { total: 1, attention: 0, pending: 0, lost: 0, released: 0, failed: 0, usageCollected: 0, usageTotal: 0 },
  dataStatus: { kubernetesApi: 'ok', prometheus: 'ok', metrics: 'not_collected', consumers: 'collected' },
  facets: {
    namespaces: [{ value: 'ids-service-dev', count: 1 }],
    storageClasses: [{ value: 'managed-nfs-storage23', count: 1 }],
    statuses: [{ value: 'Bound', count: 1 }]
  },
  items: [
    {
      ref: {
        clusterId: 1,
        apiGroup: '',
        version: 'v1',
        resource: 'persistentvolumeclaims',
        kind: 'PersistentVolumeClaim',
        namespace: 'ids-service-dev',
        name: 'opscenter-apm-pilot-tempo',
        uid: 'pvc-uid-1',
        resourceVersion: '1'
      },
      id: 'claim:opscenter-apm-pilot-tempo',
      kind: 'claim',
      name: 'opscenter-apm-pilot-tempo',
      namespace: 'ids-service-dev',
      pvcName: 'opscenter-apm-pilot-tempo',
      pvName: 'pvc-32a98c52-1e14-4660-88a4-d7ce51fabdbd',
      phase: 'Bound',
      relationStatus: 'bound',
      storageClass: 'managed-nfs-storage23',
      requestedBytes: String(4 * 1024 ** 3),
      capacityBytes: String(4 * 1024 ** 3),
      usage: { status: 'collected', scope: 'backend', sharedBackend: true },
      consumerStatus: 'collected',
      consumerCount: 1,
      consumerNames: ['ids-service-dev/ReplicaSet/opscenter-apm-pilot-56959bd99d (Pod/opscenter-apm-pilot-56959bd99d-76qrv)'],
      findings: []
    }
  ],
  page: 1,
  pageSize: 20,
  total: 1
}

async function mountStorage(path = '/kubernetes/storage') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/kubernetes/storage', component: Storage }]
  })
  await router.push(path)
  await router.isReady()

  const wrapper = mount(Storage, {
    global: {
      plugins: [createPinia(), router, ElementPlus],
      stubs: {
        StorageMutationWizard: true,
        StorageActionPolicies: true,
        ResourceOperationsDrawer: true,
        ClusterDatasourceDialog: true,
        StorageUsageHistoryPanel: true,
        StorageResourceDetail: true
      }
    }
  })
  await flushPromises()
  await new Promise((r) => setTimeout(r, 10))
  await flushPromises()
  return wrapper
}

describe('Storage workbench redesign', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    window.localStorage.clear()
    window.sessionStorage.clear()
    mocks.getClusterList.mockResolvedValue([{ id: 1, name: 'dev', alias: '开发环境' }])
    mocks.getStorageCapabilities.mockResolvedValue({ platformAdmin: true, actions: {} })
    mocks.getStorageWorkbenchVolumes.mockResolvedValue(volumePage)
    mocks.getStorageWorkbenchPolicies.mockResolvedValue({
      snapshotAt: new Date().toISOString(),
      dataStatus: { kubernetesApi: 'ok', metrics: 'not_collected' },
      items: [],
      total: 0
    })
    mocks.getStorageResourceDetail.mockResolvedValue({
      ref: volumePage.items[0].ref,
      observedAt: new Date().toISOString(),
      overview: { phase: 'Bound', storageClass: 'managed-nfs-storage23' },
      yaml: 'kind: PersistentVolumeClaim\nmetadata:\n  name: opscenter-apm-pilot-tempo',
      relations: [],
      consumers: [],
      findings: [],
      dataGaps: [],
      sources: []
    })
    mocks.getStorageResourceEvents.mockResolvedValue({ items: [], truncated: false, observedAt: new Date().toISOString(), identityMode: 'uid' })
    mocks.getStorageCSI.mockResolvedValue({ items: [], total: 0, totalComplete: true, sources: [], observedAt: new Date().toISOString() })
  })

  it('auto-hides snapshot tab when cluster lacks snapshot API and renders clean consumer & shared storage labels', async () => {
    mocks.getStorageSnapshots.mockRejectedValue(new Error('Snapshot API unavailable'))
    const wrapper = await mountStorage()

    const tabLabels = wrapper.findAll('[role="tab"]').map((el) => el.text().replace(/\d+$/, '').trim())
    expect(tabLabels).toEqual(['存储卷', '存储类'])
    expect(wrapper.text()).toContain('opscenter-apm-pilot-tempo')
    expect(wrapper.text()).toContain('opscenter-apm-pilot')
    expect(wrapper.text()).toContain('共享存储后端')
    expect(wrapper.text()).not.toContain('本卷实际占用待采集')
    expect(wrapper.text()).not.toContain('仅共享存储指标')

    wrapper.unmount()
  })

  it('hides snapshot tab when cluster has empty Snapshot CRD (0 classes and 0 snapshots)', async () => {
    mocks.getStorageSnapshots.mockResolvedValue({ items: [], total: 0, totalComplete: true, sources: [] })
    const wrapper = await mountStorage()

    const tabLabels = wrapper.findAll('[role="tab"]').map((el) => el.text().replace(/\d+$/, '').trim())
    expect(tabLabels).toEqual(['存储卷', '存储类'])

    wrapper.unmount()
  })

  it('shows snapshot tab dynamically when cluster has snapshot classes or snapshots', async () => {
    mocks.getStorageSnapshots.mockResolvedValue({
      items: [{ ref: { uid: 'sc-1', name: 'csi-snapclass', kind: 'VolumeSnapshotClass' }, overview: {} }],
      total: 1,
      totalComplete: true,
      sources: []
    })
    const wrapper = await mountStorage()

    const tabLabels = wrapper.findAll('[role="tab"]').map((el) => el.text().replace(/\d+$/, '').trim())
    expect(tabLabels).toEqual(['存储卷', '存储类', '快照'])

    wrapper.unmount()
  })

  it('does not leak stale snapshotId when changing filters or switching to unpaired-pv, and omits namespace for unpaired-pv', async () => {
    mocks.getStorageSnapshots.mockRejectedValue(new Error('404'))
    mocks.getStorageWorkbenchVolumes.mockResolvedValue({ ...volumePage, snapshotId: 'snap-123' })
    const wrapper = await mountStorage('/kubernetes/storage?tab=volumes&namespace=ids-service-dev')

    expect(mocks.getStorageWorkbenchVolumes).toHaveBeenCalledWith(
      1,
      expect.objectContaining({ namespace: 'ids-service-dev', volumeType: 'pvc', snapshotId: undefined }),
      expect.anything()
    )

    // Switch to unpaired-pv: must clear namespace and NOT send stale snapshotId
    const unpairedBtn = wrapper.findAll('.storage-segmented-btn').find((b) => b.text().includes('未配对 PV'))
    expect(unpairedBtn).toBeDefined()
    await unpairedBtn!.trigger('click')
    await flushPromises()
    await new Promise((r) => setTimeout(r, 10))
    await flushPromises()

    const calls = mocks.getStorageWorkbenchVolumes.mock.calls
    const lastCall = calls[calls.length - 1]
    expect(lastCall?.[1]).toEqual(
      expect.objectContaining({
        volumeType: 'unpaired-pv',
        namespace: undefined,
        snapshotId: undefined
      })
    )

    wrapper.unmount()
  })

  it('ignores stale localStorage attention=true on StorageClass tab so all classes load cleanly', async () => {
    mocks.getStorageSnapshots.mockRejectedValue(new Error('404'))
    window.localStorage.setItem(
      'opshub.k8s.pref.v1:default:page:storage-policies:1',
      JSON.stringify({ attention: true })
    )
    mocks.getStorageWorkbenchPolicies.mockResolvedValue({
      snapshotAt: new Date().toISOString(),
      dataStatus: { kubernetesApi: 'ok', metrics: 'not_collected' },
      items: [
        {
          name: 'managed-nfs-storage23',
          isDefault: true,
          provisioner: 'fuseim.pri/ifs',
          allowExpansion: false,
          volumeCount: 5,
          attentionCount: 0,
          relatedVolumesStatus: 'complete',
          attentionStatus: 'complete',
          findings: []
        }
      ],
      total: 1
    })

    const wrapper = await mountStorage('/kubernetes/storage?tab=policies')
    expect(mocks.getStorageWorkbenchPolicies).toHaveBeenCalledWith(
      1,
      expect.objectContaining({ attention: undefined }),
      expect.anything()
    )
    expect(wrapper.text()).toContain('managed-nfs-storage23')

    wrapper.unmount()
  })
})
