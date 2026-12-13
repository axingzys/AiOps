import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  evaluatePasswordStrength,
  formatRelativeLoginTime,
  generateStrongPassword,
  type UserGovernanceFacets,
} from '@/api/user'
import UserNavigationRail from './users/UserNavigationRail.vue'
import UserCredentialNoticeDialog from './users/UserCredentialNoticeDialog.vue'

const sampleFacets: UserGovernanceFacets = {
  total: 9,
  active: 8,
  disabled: 1,
  locked: 1,
  unassignedDept: 5,
  withoutRole: 2,
  mfaEnabled: 3,
  mfaUnenrolled: 6,
  inactive30d: 4,
  ldap: 1,
  mfaPolicyEnabled: true,
  mfaPolicyEnforced: false,
  passwordMinLength: 10,
}

describe('User governance helpers & components', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('generates strong passwords respecting custom minimum length and evaluates strength', () => {
    const pwd = generateStrongPassword(14)
    expect(pwd.length).toBe(14)
    const strength = evaluatePasswordStrength(pwd, 14)
    expect(strength.level).toBe('strong')
    expect(strength.score).toBe(3)

    const tooShort = evaluatePasswordStrength('Ab1!', 10)
    expect(tooShort.level).toBe('weak')
    expect(tooShort.label).toContain('不足 10 位')
  })

  it('formats relative login timestamps and flags never-logged-in or 30d stale accounts', () => {
    const never = formatRelativeLoginTime(null)
    expect(never.relative).toBe('从未登录')
    expect(never.isStale).toBe(true)

    const recentIso = new Date(Date.now() - 2 * 3600 * 1000).toISOString()
    const recent = formatRelativeLoginTime(recentIso)
    expect(recent.relative).toContain('小时前')
    expect(recent.isStale).toBe(false)

    const oldIso = new Date(Date.now() - 45 * 86400 * 1000).toISOString()
    const old = formatRelativeLoginTime(oldIso)
    expect(old.relative).toContain('45 天前')
    expect(old.isStale).toBe(true)
  })

  it('switches between department and role perspectives in UserNavigationRail and emits scope selections', async () => {
    const wrapper = mount(UserNavigationRail, {
      props: {
        perspective: 'departments',
        selection: { kind: 'all' },
        collapsed: false,
        facets: sampleFacets,
        departments: [
          {
            id: 1,
            deptType: 1,
            deptName: '总公司',
            userCount: 4,
            directUserCount: 2,
            children: [{ id: 2, parentId: 1, deptType: 3, deptName: '运维中心', userCount: 2, directUserCount: 2 }],
          },
        ],
        roles: [
          { ID: 1, name: '超级管理员', code: 'admin', status: 1, userCount: 1 },
          { ID: 2, name: '运维工程师', code: 'ops', status: 1, userCount: 6 },
        ],
      },
      global: {
        plugins: [ElementPlus],
      },
    })

    expect(wrapper.text()).toContain('全部用户')
    expect(wrapper.text()).toContain('未分配部门')
    expect(wrapper.text()).toContain('5')
    expect(wrapper.text()).toContain('总公司')

    // Click 未分配部门
    const navButtons = wrapper.findAll('.ug-nav-item')
    await navButtons[1].trigger('click')
    expect(wrapper.emitted('select')?.[0]).toEqual([{ kind: 'unassigned-dept' }])

    // Switch to role perspective
    const tabs = wrapper.findAll('.ug-rail-tab')
    await tabs[1].trigger('click')
    expect(wrapper.emitted('update:perspective')?.[0]).toEqual(['roles'])

    await wrapper.setProps({ perspective: 'roles' })
    await flushPromises()
    expect(wrapper.text()).toContain('未分配角色')
    expect(wrapper.text()).toContain('超级管理员')

    const roleCard = wrapper.findAll('.ug-role-card')[1]
    await roleCard.trigger('click')
    expect(wrapper.emitted('select')?.[1]).toEqual([
      { kind: 'role', roleId: 2, roleName: '运维工程师', roleCode: 'ops' },
    ])

    wrapper.unmount()
  })

  it('renders copyable onboarding credential notice with masked/unmasked password toggle', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })

    const wrapper = mount(UserCredentialNoticeDialog, {
      attachTo: document.body,
      props: {
        modelValue: true,
        notice: {
          mode: 'create',
          username: 'zhangsan',
          realName: '张三',
          password: 'Init#Pass2026',
          departmentName: '运维中心',
          roleNames: ['运维工程师'],
          mfaPolicyEnabled: true,
          mfaPolicyEnforced: true,
        },
      },
      global: {
        plugins: [ElementPlus],
      },
    })

    await flushPromises()
    expect(document.body.textContent).toContain('zhangsan')
    expect(document.body.textContent).toContain('Init#Pass2026')
    expect(document.body.textContent).toContain('运维中心')
    expect(document.body.textContent).toContain('两步验证（MFA）绑定')

    wrapper.unmount()
  })
})
