import { afterEach, describe, expect, it } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import type { LoggingLogLine } from '@/api/kubernetes'
import LoggingLogViewer from './LoggingLogViewer.vue'
import LoggingLineDetails from './LoggingLineDetails.vue'

const line: LoggingLogLine = {
  timestamp: '2026-10-07T01:00:00Z',
  unixNano: '1791334800000000000',
  namespace: 'apps',
  pod: 'api-a',
  container: 'api',
  message: 'private log from the previous resource',
}
let wrapper: VueWrapper | undefined

async function openDetails() {
  wrapper = mount(LoggingLogViewer, {
    props: { lines: [line] },
    global: {
      stubs: {
        ElIcon: { template: '<span><slot /></span>' },
        ElDrawer: {
          props: ['modelValue'],
          template: '<section v-if="modelValue" role="dialog"><slot /></section>',
        },
      },
    },
  })
  await wrapper.get('[aria-label="查看第 1 行详情"]').trigger('click')
  expect(wrapper.get('[role="dialog"]').text()).toContain(line.message)
  return wrapper
}

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

describe('log detail lifetime', () => {
  it('opens only an explicit trace reference and closes details before navigation', async () => {
    const viewer = await openDetails()
    const tracedLine = { ...line, message: 'trace_id=863ac2e631d154f8928f12fafca6076f request completed' }
    await viewer.setProps({ lines: [tracedLine] })
    expect(viewer.find('[aria-label="查看第 1 行关联链路"]').exists()).toBe(false)
    await viewer.setProps({ traceNavigation: true })
    await viewer.get('[aria-label="查看第 1 行详情"]').trigger('click')
    const details = viewer.findComponent(LoggingLineDetails)
    await details.findAll('button').find(button => button.text() === '查看调用链')!.trigger('click')
    expect(viewer.emitted('trace')).toEqual([[tracedLine]])
    expect(viewer.find('[role="dialog"]').exists()).toBe(false)
    await viewer.setProps({ loading: true })
    expect(viewer.get('[aria-label="查看第 1 行关联链路"]').attributes('disabled')).toBeDefined()
  })

  it('closes and releases the selected line when authorization clears the results', async () => {
    const viewer = await openDetails()
    await viewer.setProps({ lines: [] })
    expect(viewer.find('[role="dialog"]').exists()).toBe(false)
    expect(viewer.findComponent(LoggingLineDetails).props('line')).toBeUndefined()
    expect(viewer.text()).not.toContain(line.message)
  })

  it('does not retain details when results switch to another resource', async () => {
    const viewer = await openDetails()
    await viewer.setProps({ lines: [{ ...line, pod: 'api-b', message: 'new resource log' }] })
    expect(viewer.find('[role="dialog"]').exists()).toBe(false)
    expect(viewer.findComponent(LoggingLineDetails).props('line')).toBeUndefined()
    expect(viewer.text()).not.toContain(line.message)
    await viewer.get('[aria-label="查看第 1 行详情"]').trigger('click')
    expect(viewer.get('[role="dialog"]').text()).toContain('new resource log')
  })

  it('keeps details open while a live update still includes the selected line', async () => {
    const viewer = await openDetails()
    const nextLine = { ...line, unixNano: '1791334801000000000', message: 'next log' }
    await viewer.setProps({ lines: [line, nextLine] })
    expect(viewer.get('[role="dialog"]').text()).toContain(line.message)
    await viewer.setProps({ lines: [nextLine] })
    expect(viewer.find('[role="dialog"]').exists()).toBe(false)
    expect(viewer.findComponent(LoggingLineDetails).props('line')).toBeUndefined()
  })
})
