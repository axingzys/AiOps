import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { describe, expect, it } from 'vitest'
import { nextTick } from 'vue'
import AssetGroupNavigation from './AssetGroupNavigation.vue'
import AssetGroupScopeBar from './AssetGroupScopeBar.vue'
import AssetPerspectiveNavigation from './AssetPerspectiveNavigation.vue'
import type { AssetGroupNavigation as AssetGroupNavigationData } from '@/api/assetGroup'
import type { HostPerspectives } from '@/api/host'

const sampleNavigation: AssetGroupNavigationData = {
  hostCount: 10,
  ungroupedHostCount: 2,
  canManageGroups: true,
  groups: [
    {
      id: 1,
      parentId: 0,
      name: 'A机柜',
      hostCount: 6,
      directHostCount: 1,
      children: [
        { id: 3, parentId: 1, name: '192.168.169.81', hostCount: 5, directHostCount: 5 }
      ]
    },
    {
      id: 2,
      parentId: 0,
      name: '珠海消防',
      hostCount: 2,
      directHostCount: 2
    }
  ]
}

describe('AssetGroupNavigation & AssetGroupScopeBar', () => {
  it('stays read-only by default when editable is omitted', () => {
    const wrapper = mount(AssetGroupNavigation, {
      props: {
        navigation: sampleNavigation,
        selection: 'all',
        loading: false
      },
      global: {
        plugins: [ElementPlus],
        directives: { loading: {} }
      }
    })

    expect(wrapper.text()).toContain('全部主机')
    expect(wrapper.text()).toContain('未分组')
    expect(wrapper.text()).toContain('A机柜')
    expect(wrapper.find('.asset-group-actions').exists()).toBe(false)
    wrapper.unmount()
  })

  it('exposes inline create-child action when editable is enabled', async () => {
    const wrapper = mount(AssetGroupNavigation, {
      props: {
        navigation: sampleNavigation,
        selection: 1,
        loading: false,
        editable: true
      },
      global: {
        plugins: [ElementPlus],
        directives: { loading: {} }
      }
    })

    const addChildBtn = wrapper.find('button[aria-label="在 A机柜 下新建子分组"]')
    expect(addChildBtn.exists()).toBe(true)
    await addChildBtn.trigger('click')

    const emitted = wrapper.emitted('create-child')
    expect(emitted).toBeTruthy()
    expect((emitted?.[0]?.[0] as any)?.id).toBe(1)
    wrapper.unmount()
  })

  it('places inline actions after count badge in DOM and emits dropdown edit command', async () => {
    const wrapper = mount(AssetGroupNavigation, {
      attachTo: document.body,
      props: {
        navigation: sampleNavigation,
        selection: 'all',
        loading: false,
        editable: true
      },
      global: {
        plugins: [ElementPlus],
        directives: { loading: {} }
      }
    })

    const node = wrapper.find('.asset-group-node.is-editable')
    const countEl = node.find('.asset-group-count').element
    const actionsEl = node.find('.asset-group-actions').element
    expect(countEl.compareDocumentPosition(actionsEl) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

    const moreBtn = wrapper.find('button[aria-label="A机柜 更多操作"]')
    expect(moreBtn.exists()).toBe(true)
    await moreBtn.trigger('click')
    await nextTick()
    await new Promise(resolve => setTimeout(resolve, 20))

    const editItem = Array.from(document.body.querySelectorAll('.el-dropdown-menu__item'))
      .find(el => el.textContent?.includes('编辑分组')) as HTMLElement | undefined
    expect(editItem).toBeTruthy()
    editItem!.click()
    await nextTick()

    const editEmitted = wrapper.emitted('edit')
    expect(editEmitted).toBeTruthy()
    expect((editEmitted?.[0]?.[0] as any)?.id).toBe(1)
    wrapper.unmount()
  })

  it('renders scope bar contextual host assignment and group actions', async () => {
    const wrapper = mount(AssetGroupScopeBar, {
      props: {
        label: 'A机柜 / 192.168.169.81',
        total: 5,
        canSelectDirect: false,
        onlyGroup: false,
        canManageGroup: true,
        canAssignHosts: true
      },
      global: {
        plugins: [ElementPlus]
      }
    })

    expect(wrapper.text()).toContain('A机柜 / 192.168.169.81')
    expect(wrapper.text()).toContain('5 台主机')
    expect(wrapper.text()).toContain('移入主机')
    expect(wrapper.text()).toContain('新建子分组')
    expect(wrapper.text()).toContain('编辑分组')

    const buttons = wrapper.findAll('button')
    await buttons[0].trigger('click')
    expect(wrapper.emitted('assign-hosts')).toBeTruthy()
    wrapper.unmount()
  })

  it('switches across Groups, Topology, Sites, and Tags perspectives and emits lens selections', async () => {
    const samplePerspectives: HostPerspectives = {
      topology: {
        totalHosts: 10,
        hypervisorCount: 1,
        boundVmCount: 5,
        unboundVmCount: 2,
        standalonePhysicalCount: 2,
        hypervisors: [
          {
            id: 81,
            name: 'ESXi-192.168.169.81',
            ip: '192.168.169.81',
            groupId: 1,
            groupName: 'B机柜',
            hypervisorType: 'esxi',
            hypervisorTypeText: 'ESXi',
            status: 1,
            vmCount: 6,
            onlineVmCount: 6
          }
        ]
      },
      sites: {
        directHostCount: 4,
        gateways: [
          {
            id: 93,
            name: 'zhxf-93',
            url: 'https://10.42.188.93:18443',
            enabled: true,
            online: true,
            defaultGroupId: 2,
            defaultGroupName: '珠海消防',
            selfHostId: 301,
            selfHostName: '珠海消防-10.42.188.93',
            memberCount: 5,
            totalHostCount: 6
          }
        ]
      },
      tags: {
        taggedHostCount: 3,
        untaggedHostCount: 7,
        items: [
          { tag: '中间件', count: 1 },
          { tag: 'devops', count: 2 }
        ]
      }
    }

    const wrapper = mount(AssetPerspectiveNavigation, {
      props: {
        activeTab: 'topology',
        activeLensKey: 'topology:all',
        navigation: sampleNavigation,
        groupSelection: 'all',
        groupLoading: false,
        editable: true,
        canCreateHost: true,
        perspectives: samplePerspectives
      },
      global: {
        plugins: [ElementPlus],
        directives: { loading: {} }
      }
    })

    expect(wrapper.text()).toContain('ESXi-192.168.169.81')
    expect(wrapper.text()).toContain('6 VM')
    expect(wrapper.text()).toContain('zhxf-93')
    expect(wrapper.text()).toContain('分组:珠海消防')
    expect(wrapper.text()).toContain('中间件')
    expect(wrapper.text()).toContain('devops')

    const hvCard = wrapper.findAll('.perspective-card-item')[0]
    await hvCard.trigger('click')
    const topoEmit = wrapper.emitted('select-topology')
    expect(topoEmit).toBeTruthy()
    expect((topoEmit?.[0]?.[0] as any)?.hypervisor?.id).toBe(81)

    const tabs = wrapper.findAll('.perspective-tab')
    await tabs[2].trigger('click')
    expect(wrapper.emitted('update:activeTab')?.[0]).toEqual(['sites'])
    wrapper.unmount()
  })
})
