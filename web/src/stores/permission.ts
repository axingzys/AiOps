import { defineStore } from 'pinia'
import { computed, shallowRef } from 'vue'
import request from '@/utils/request'

interface PermissionSnapshot {
  token: string
  codes: ReadonlySet<string>
  navigation: ReadonlySet<string>
  expiresAt: number
}

const CACHE_DURATION_MS = 30_000
const sessionToken = () => localStorage.getItem('token') || ''

export const usePermissionStore = defineStore('permission', () => {
  const snapshot = shallowRef<PermissionSnapshot>()
  let generation = 0
  let loading: { token: string; generation: number; result: Promise<boolean> } | undefined

  const current = () => snapshot.value?.token === sessionToken() ? snapshot.value : undefined
  const ready = computed(() => Boolean(current()))
  const navigationKey = computed(() => [...(current()?.navigation ?? [])].sort().join('\n'))
  const has = (code: string) => current()?.codes.has(code) === true
  const allowsNavigation = (path: string) => current()?.navigation.has(path) === true

  function reset() {
    generation++
    loading = undefined
    snapshot.value = undefined
  }

  function expire() {
    if (snapshot.value) snapshot.value = { ...snapshot.value, expiresAt: 0 }
  }

  function load(): Promise<boolean> {
    const token = sessionToken()
    if (!token) {
      reset()
      return Promise.resolve(false)
    }
    if (snapshot.value?.token === token && Date.now() < snapshot.value.expiresAt) {
      return Promise.resolve(true)
    }
    if (loading?.token === token && loading.generation === generation) return loading.result

    const loadedGeneration = generation
    const result = request.get<{ codes: string[]; navigation: string[] }>('/api/v1/permissions/current', {
      skipErrorMessage: true,
    }).then(payload => {
      if (loadedGeneration !== generation || token !== sessionToken()) return false
      if (!Array.isArray(payload?.codes) || !Array.isArray(payload?.navigation)) {
        snapshot.value = undefined
        return false
      }
      snapshot.value = {
        token,
        codes: new Set(payload.codes),
        navigation: new Set(payload.navigation),
        expiresAt: Date.now() + CACHE_DURATION_MS,
      }
      return true
    }).catch(() => {
      if (loadedGeneration === generation && token === sessionToken()) snapshot.value = undefined
      return false
    }).finally(() => {
      if (loading?.result === result) loading = undefined
    })
    loading = { token, generation: loadedGeneration, result }
    return result
  }

  return { ready, navigationKey, has, allowsNavigation, load, reset, expire }
})
