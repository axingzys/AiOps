import { shallowReactive, type Ref } from 'vue'

export interface KubernetesPreferenceRegistration {
  active: () => boolean
  notice: Ref<string>
  reset: () => Promise<void>
}

export const kubernetesPreferenceRegistrations = shallowReactive(new Map<string, KubernetesPreferenceRegistration>())
