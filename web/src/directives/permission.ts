import { shallowRef, watchEffect, type Directive, type ShallowRef } from 'vue'
import type { usePermissionStore } from '@/stores/permission'

type PermissionRequirement = string | readonly string[]

export function createPermissionDirective(store: ReturnType<typeof usePermissionStore>): Directive<HTMLElement, PermissionRequirement> {
  const effects = new WeakMap<HTMLElement, { requirement: ShallowRef<PermissionRequirement>; stop: () => void }>()

  return {
    beforeMount(element, binding) {
      const requirement = shallowRef(binding.value)
      const stop = watchEffect(() => {
        const value = requirement.value
        const codes = typeof value === 'string' ? [value] : value
        const allowed = codes?.length && codes.every(code => store.has(code))
        element.toggleAttribute('data-permission-denied', !allowed)
      })
      effects.set(element, { requirement, stop })
    },
    updated(element, binding) {
      const effect = effects.get(element)
      if (effect) effect.requirement.value = binding.value
    },
    unmounted(element) {
      effects.get(element)?.stop()
      effects.delete(element)
    },
  }
}
