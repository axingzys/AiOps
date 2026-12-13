import { beforeEach, describe, expect, it } from 'vitest'
import {
  TAB_ID,
  cacheTransferFile,
  claimDesktopSessionLease,
  clearFinishedPersistedTasks,
  clearTransferMemoryFallbackForTests,
  consumeDesktopReloadState,
  countUnfinishedPersistedTasks,
  deleteCachedTransferFile,
  isDesktopSessionOwnedByAnotherTab,
  isTaskOwnedByAnotherTab,
  listPersistedTasks,
  loadCachedTransferFile,
  releaseDesktopSessionLease,
  releaseTabTransferLeases,
  saveDesktopReloadState,
  upsertPersistedTask,
} from './desktopTransferStore'

describe('desktopTransferStore', () => {
  beforeEach(() => {
    localStorage.clear()
    sessionStorage.clear()
    clearTransferMemoryFallbackForTests()
  })

  it('isolates desktop session leases across cloned tabs and consumes F5 reload state once', () => {
    claimDesktopSessionLease(56, 'tab-original')
    expect(isDesktopSessionOwnedByAnotherTab(56, 'tab-cloned')).toBe(true)
    expect(isDesktopSessionOwnedByAnotherTab(56, 'tab-original')).toBe(false)

    // While original tab still holds lease, reloadState cannot falsely trigger in a cloned tab
    saveDesktopReloadState({ sessionId: 56, hostId: 100, drawerOpen: true })
    expect(consumeDesktopReloadState(56)).toBeNull()

    // Once original tab releases lease on unload, F5 reload consumes reloadState cleanly once
    releaseDesktopSessionLease(56, 'tab-original')
    expect(isDesktopSessionOwnedByAnotherTab(56, 'tab-reloaded')).toBe(false)
    saveDesktopReloadState({ sessionId: 56, hostId: 100, drawerOpen: true })
    const reloaded = consumeDesktopReloadState(56)
    expect(reloaded).toMatchObject({ sessionId: 56, hostId: 100, drawerOpen: true })
    expect(consumeDesktopReloadState(56)).toBeNull()
  })

  it('persists unfinished tasks per (userId, hostId), tracks tab leases, and cleans finished tasks', () => {
    const now = Date.now()
    upsertPersistedTask({
      id: '11111111-1111-4111-8111-111111111111',
      userId: 7,
      hostId: 100,
      fileName: 'release.zip',
      remoteName: 'release.zip',
      fileSize: 10 * 1024 * 1024,
      lastModified: 1700000000,
      targetPath: 'C:\\Users\\admin',
      conflictPolicy: 'rename',
      progress: 45,
      offset: 4_718_592,
      status: 'uploading',
      ownerTabId: 'other-tab',
      ownerLeaseAt: now,
    })
    upsertPersistedTask({
      id: '22222222-2222-4222-8222-222222222222',
      userId: 8,
      hostId: 100,
      fileName: 'other-user.zip',
      remoteName: 'other-user.zip',
      fileSize: 1024,
      lastModified: 1700000000,
      targetPath: 'C:\\Users\\admin',
      conflictPolicy: 'rename',
      progress: 20,
      offset: 200,
      status: 'uploading',
    })

    expect(countUnfinishedPersistedTasks(7, 100)).toBe(1)
    expect(countUnfinishedPersistedTasks(7, 999)).toBe(0)
    const tasks = listPersistedTasks(7, 100)
    expect(tasks).toHaveLength(1)
    expect(isTaskOwnedByAnotherTab(tasks[0]!, TAB_ID)).toBe(true)

    releaseTabTransferLeases('other-tab')
    const afterRelease = listPersistedTasks(7, 100)[0]!
    expect(isTaskOwnedByAnotherTab(afterRelease, TAB_ID)).toBe(false)
    expect(afterRelease.status).toBe('pending')

    upsertPersistedTask({
      ...afterRelease,
      progress: 100,
      offset: afterRelease.fileSize,
      status: 'success',
    })
    expect(countUnfinishedPersistedTasks(7, 100)).toBe(0)
    clearFinishedPersistedTasks(7, 100)
    expect(listPersistedTasks(7, 100)).toHaveLength(0)
    // Other user's task remains untouched
    expect(listPersistedTasks(8, 100)).toHaveLength(1)
  })

  it('caches and reconstructs <= 512 MiB files for zero-reselect auto-resume and deletes on cleanup', async () => {
    const payload = new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8, 9, 10])
    const file = new File([payload], 'agent-pkg.bin', { type: 'application/octet-stream', lastModified: 123456 })
    const id = '33333333-3333-4333-8333-333333333333'

    const cached = await cacheTransferFile(id, file)
    expect(cached).toBe(true)

    const restored = await loadCachedTransferFile(id)
    expect(restored).not.toBeNull()
    expect(restored!.name).toBe('agent-pkg.bin')
    expect(restored!.size).toBe(10)
    expect(new Uint8Array(await restored!.arrayBuffer())).toEqual(payload)

    await deleteCachedTransferFile(id)
    expect(await loadCachedTransferFile(id)).toBeNull()
  })
})
