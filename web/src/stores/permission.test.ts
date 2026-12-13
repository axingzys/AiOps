import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPermissionDirective } from '@/directives/permission'
import { usePermissionStore } from './permission'

const get = vi.hoisted(() => vi.fn())
vi.mock('@/utils/request', () => ({ default: { get } }))

describe('session permission snapshot', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    localStorage.setItem('token', 'reader-session')
    get.mockReset()
  })

  it('shares one request and refreshes invalidated permissions', async () => {
    const store = usePermissionStore()
    get.mockResolvedValueOnce({ codes: ['users'], navigation: ['/users'] })

    expect(await Promise.all([store.load(), store.load()])).toEqual([true, true])
    expect(get).toHaveBeenCalledTimes(1)
    expect(store.has('users')).toBe(true)
    expect(store.allowsNavigation('/users')).toBe(true)
    expect(store.has('platform:administer')).toBe(false)

    get.mockResolvedValueOnce({ codes: [], navigation: [] })
    store.expire()
    expect(await store.load()).toBe(true)
    expect(store.has('users')).toBe(false)
    expect(store.allowsNavigation('/users')).toBe(false)
  })

  it('ignores a previous account response after logout and sign-in', async () => {
    const store = usePermissionStore()
    let resolveOld!: (value: { codes: string[]; navigation: string[] }) => void
    get.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const oldAccount = store.load()

    store.reset()
    localStorage.setItem('token', 'next-session')
    get.mockResolvedValueOnce({ codes: ['profile'], navigation: ['/profile'] })
    expect(await store.load()).toBe(true)
    resolveOld({ codes: ['platform:administer'], navigation: ['/roles'] })

    expect(await oldAccount).toBe(false)
    expect(store.has('platform:administer')).toBe(false)
    expect(store.has('profile')).toBe(true)
  })

  it('updates v-perm when all required permissions are granted and later revoked', async () => {
    const store = usePermissionStore()
    const button = mount({ template: '<button v-perm="[\'users\', \'manage\']">管理</button>' }, {
      global: { directives: { perm: createPermissionDirective(store) } },
    })
    expect(button.attributes()).toHaveProperty('data-permission-denied')

    get.mockResolvedValueOnce({ codes: ['users', 'manage'], navigation: [] })
    await store.load()
    await nextTick()
    expect(button.attributes()).not.toHaveProperty('data-permission-denied')

    get.mockResolvedValueOnce({ codes: ['users'], navigation: [] })
    store.expire()
    await store.load()
    await nextTick()
    expect(button.attributes()).toHaveProperty('data-permission-denied')
    button.unmount()
  })
})
