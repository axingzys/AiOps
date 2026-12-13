import { computed, ref } from 'vue'
import { useRoute, type RouteLocationNormalizedLoaded } from 'vue-router'
import { ElMessage } from 'element-plus'
import { kubernetesPreferenceRegistrations } from '@/views/kubernetes/composables/kubernetesPreferenceRegistry'

export function useActiveKubernetesPreferences() {
  let route: RouteLocationNormalizedLoaded | undefined
  try {
    route = useRoute()
  } catch {
    route = undefined
  }
  const resetting = ref(false)
  const registrations = computed(() =>
    [...kubernetesPreferenceRegistrations.values()].filter(item => item.active())
  )
  const notice = computed(() =>
    registrations.value.map(item => item.notice.value).filter(Boolean).join(' ')
  )
  const canReset = computed(() =>
    registrations.value.length > 0 && route?.path !== '/kubernetes/logging'
  )

  async function reset() {
    resetting.value = true
    try {
      const restored = new Set()
      for (let i = 0; i < 20; i++) {
        const item = registrations.value.find(candidate => !restored.has(candidate))
        if (!item) break
        restored.add(item)
        await item.reset()
      }
      ElMessage.success('已恢复本页默认筛选。')
    } catch {
      ElMessage.error('恢复筛选失败，请重试。')
    } finally {
      resetting.value = false
    }
  }

  return { registrations, notice, canReset, resetting, reset }
}
