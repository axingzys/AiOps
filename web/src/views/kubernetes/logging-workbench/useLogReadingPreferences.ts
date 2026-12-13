import { ref, watch } from 'vue'

export const LOG_READING_PREFERENCES_KEY = 'opshub:logging:reading-preferences:v1'
export interface LogReadingPreferences { wrap: boolean; dense: boolean; autoExpand?: boolean }

export function readLogReadingPreferences(): LogReadingPreferences {
  try {
    const value = JSON.parse(localStorage.getItem(LOG_READING_PREFERENCES_KEY) || '{}')
    return { wrap: typeof value?.wrap === 'boolean' ? value.wrap : true, dense: typeof value?.dense === 'boolean' ? value.dense : true, autoExpand: typeof value?.autoExpand === 'boolean' ? value.autoExpand : true }
  } catch { return { wrap: true, dense: true, autoExpand: true } }
}

export function writeLogReadingPreferences(value: LogReadingPreferences) {
  try {
    // Explicit allowlist: never persist log bodies, find terms, or query state.
    localStorage.setItem(LOG_READING_PREFERENCES_KEY, JSON.stringify({ wrap: value.wrap, dense: value.dense, autoExpand: value.autoExpand ?? readLogReadingPreferences().autoExpand ?? true }))
  } catch { /* Reading remains available when browser storage is disabled/full. */ }
}

export function useLogReadingPreferences() {
  const initial = readLogReadingPreferences()
  const wrap = ref(initial.wrap), dense = ref(initial.dense), autoExpand = ref(initial.autoExpand ?? true)
  // The form and the viewer each use this composable. Merge only the changed
  // preference so an old component snapshot cannot overwrite another setting.
  watch(wrap, value => writeLogReadingPreferences({ ...readLogReadingPreferences(), wrap: value }))
  watch(dense, value => writeLogReadingPreferences({ ...readLogReadingPreferences(), dense: value }))
  watch(autoExpand, value => writeLogReadingPreferences({ ...readLogReadingPreferences(), autoExpand: value }))
  return { wrap, dense, autoExpand }
}
