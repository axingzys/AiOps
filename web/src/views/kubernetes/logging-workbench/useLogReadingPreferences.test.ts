import { mount } from '@vue/test-utils'
import { defineComponent, h, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { LOG_READING_PREFERENCES_KEY, readLogReadingPreferences, useLogReadingPreferences, writeLogReadingPreferences } from './useLogReadingPreferences'

afterEach(() => { vi.restoreAllMocks(); localStorage.removeItem(LOG_READING_PREFERENCES_KEY) })
describe('log reading preferences', () => {
  it('persists only reading preferences and restores them for a new viewer', async () => {
    let preferences!: ReturnType<typeof useLogReadingPreferences>
    const component = defineComponent({ setup() { preferences = useLogReadingPreferences(); return () => h('div') } })
    const first = mount(component)
    preferences.wrap.value = false
    preferences.dense.value = false
    await nextTick()
    expect(JSON.parse(localStorage.getItem(LOG_READING_PREFERENCES_KEY)!)).toEqual({ wrap: false, dense: false, autoExpand: true })
    first.unmount()
    const next = mount(component)
    expect(preferences.wrap.value).toBe(false)
    expect(preferences.dense.value).toBe(false)
    next.unmount()
    writeLogReadingPreferences({ wrap: true, dense: true, message: 'private', findText: 'secret' } as { wrap: boolean; dense: boolean })
    expect(localStorage.getItem(LOG_READING_PREFERENCES_KEY)).not.toMatch(/private|secret|message|findText/)
  })
  it('rejects malformed values and remains usable when storage is unavailable', () => {
    localStorage.setItem(LOG_READING_PREFERENCES_KEY, '{invalid')
    expect(readLogReadingPreferences()).toEqual({ wrap: true, dense: true, autoExpand: true })
    localStorage.setItem(LOG_READING_PREFERENCES_KEY, JSON.stringify({ wrap: 'false', dense: null }))
    expect(readLogReadingPreferences()).toEqual({ wrap: true, dense: true, autoExpand: true })
    vi.spyOn(localStorage, 'getItem').mockImplementation(() => { throw new Error('blocked') })
    vi.spyOn(localStorage, 'setItem').mockImplementation(() => { throw new Error('full') })
    expect(readLogReadingPreferences()).toEqual({ wrap: true, dense: true, autoExpand: true })
    expect(() => writeLogReadingPreferences({ wrap: false, dense: false })).not.toThrow()
  })
})

it('keeps auto expansion and viewer preferences when independent component instances write them', async () => {
  const values: ReturnType<typeof useLogReadingPreferences>[] = []
  const component = defineComponent({ setup() { values.push(useLogReadingPreferences()); return () => h('div') } })
  const first = mount(component), second = mount(component)
  values[0]!.autoExpand.value = false
  await nextTick()
  values[1]!.wrap.value = false
  await nextTick()
  expect(readLogReadingPreferences()).toEqual({ wrap: false, dense: true, autoExpand: false })
  first.unmount(); second.unmount()
})
