import { ref, shallowRef } from 'vue'

// Editor contents stay in memory: query results and SQL are never persisted in
// browser storage. Only an explicit close discards an editor.
export function useQueryTabs<T>(options: { capture: () => T; restore: (state: T) => Promise<void>; blank: () => T; busy: () => boolean }) {
  const tabs = shallowRef<{ id: string; title: string; state?: T }[]>([{ id: '1', title: 'SQL 1' }])
  const active = ref('1'), switching = ref(false)
  let serial = 1
  const save = () => { const tab = tabs.value.find(t => t.id === active.value); if (tab) tab.state = options.capture() }
  async function select(id: string) {
    if (switching.value || options.busy() || id === active.value) return
    const target = tabs.value.find(t => t.id === id)
    if (!target || target.state === undefined) return
    save(); switching.value = true
    try { await options.restore(target.state); active.value = id }
    finally { switching.value = false }
  }
  async function add() {
    if (switching.value || options.busy() || tabs.value.length >= 8) return
    const id = String(++serial)
    tabs.value = [...tabs.value, { id, title: `SQL ${id}`, state: options.blank() }]
    await select(id)
  }
  async function close(id: string) {
    if (switching.value || options.busy() || tabs.value.length <= 1) return
    if (id === active.value) { const index = tabs.value.findIndex(t => t.id === id); await select(tabs.value[index ? index - 1 : 1].id) }
    tabs.value = tabs.value.filter(t => t.id !== id)
  }
  return { tabs, active, switching, select, add, close }
}
