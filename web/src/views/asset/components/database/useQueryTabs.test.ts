import { describe, expect, it } from 'vitest'
import { useQueryTabs } from './useQueryTabs'

describe('SQL editor tabs', () => {
  it('preserves independent targets, SQL, and results while new tabs start empty', async () => {
    let state = { database: '库 A', sql: 'select current_database()', rows: ['库 A'] }
    const tabs = useQueryTabs({ capture: () => ({ ...state }), blank: () => ({ ...state, sql: '', rows: [] }), restore: async value => { state = { ...value } }, busy: () => false })
    await tabs.add()
    expect(state.sql).toBe('')
    expect(state.rows).toEqual([])
    state = { database: '库 B', sql: 'select 2', rows: ['库 B'] }
    await tabs.select('1')
    expect(state).toEqual({ database: '库 A', sql: 'select current_database()', rows: ['库 A'] })
    await tabs.select('2')
    expect(state.database).toBe('库 B')
    expect(state.rows).toEqual(['库 B'])
    await tabs.close('2')
    expect(tabs.active.value).toBe('1')
    expect(state.database).toBe('库 A')
  })
  it('locks selection, creation, and closing while execution is active', async () => {
    let busy = false
    const tabs = useQueryTabs({ capture: () => 'sql', blank: () => '', restore: async () => {}, busy: () => busy })
    await tabs.add(); busy = true
    await tabs.select('1'); await tabs.add(); await tabs.close('2')
    expect(tabs.active.value).toBe('2')
    expect(tabs.tabs.value).toHaveLength(2)
  })
  it('bounds retained editors and serializes asynchronous restoration', async () => {
    let finish: (() => void) | undefined
    const tabs = useQueryTabs({ capture: () => ({}), blank: () => ({}), restore: () => new Promise<void>(resolve => { finish = resolve }), busy: () => false })
    const pending = tabs.add()
    await tabs.add(); await tabs.close('1')
    expect(tabs.tabs.value).toHaveLength(2)
    finish!(); await pending
    for (let i = 0; i < 10; i++) { const pending = tabs.add(); finish?.(); await pending }
    expect(tabs.tabs.value).toHaveLength(8)
  })
})
