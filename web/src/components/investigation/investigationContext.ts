import { inject, type InjectionKey, type ComputedRef } from 'vue'
import type { LocationQueryRaw } from 'vue-router'

export type CaptureScrollPosition = () => (() => void) | undefined

export interface InvestigationSessionContext {
  id: string
  owner: string
  active: ComputedRef<boolean>
  restored: boolean
  remembered: boolean
  autoQuery: boolean
  updateDraft: (query: LocationQueryRaw) => void
  registerScrollArea: (element: HTMLElement, capture: CaptureScrollPosition) => () => void
  returnToSource: () => boolean
}
export const investigationSessionKey: InjectionKey<InvestigationSessionContext> = Symbol('investigationSession')
export function useInvestigationSession() { return inject(investigationSessionKey, undefined) }
