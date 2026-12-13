import { defineStore } from 'pinia'
import { ref } from 'vue'
import type { DiagnosisTarget, RecommendedCommand } from '@/api/aiops'

export interface WebSSHLaunchOptions {
  hostId: number
  hostName?: string
  hostIp?: string
  prefillCommand?: string
  recommendedCommands?: RecommendedCommand[]
}

export function launchHostWebSSH(opts: WebSSHLaunchOptions) {
  if (!opts.hostId || opts.hostId <= 0) return
  try {
    // Compatible with Terminal.vue's existing dblClickHosts auto-connect mechanism
    localStorage.setItem(
      'aiops_pending_ssh_target',
      JSON.stringify({
        hostId: opts.hostId,
        hostName: opts.hostName || '',
        hostIp: opts.hostIp || '',
        prefillCommand: opts.prefillCommand || '',
        recommendedCommands: (opts.recommendedCommands || []).filter(c => c.env === 'linux'),
        createdAt: Date.now(),
      })
    )
  } catch {
    /* ignore storage quota errors */
  }
  const params = new URLSearchParams({ hostId: String(opts.hostId) })
  if (opts.prefillCommand) {
    params.set('prefillCmd', opts.prefillCommand)
  }
  window.open(`/terminal?${params.toString()}`, '_blank')
}

export const useAIOpsDrawerStore = defineStore('aiopsDrawer', () => {
  const visible = ref(false)
  const activeTarget = ref<DiagnosisTarget | null>(null)
  const activeHistoryRunId = ref<number>(0)
  const contextOnlyMode = ref(false)
  const chatOnlyMode = ref(false)
  const initialChatPrompt = ref('')
  const openNonce = ref(0)

  function open(target: DiagnosisTarget, options?: { contextOnly?: boolean }) {
    activeHistoryRunId.value = 0
    activeTarget.value = { ...target }
    contextOnlyMode.value = Boolean(options?.contextOnly)
    chatOnlyMode.value = false
    initialChatPrompt.value = ''
    openNonce.value += 1
    visible.value = true
  }

  function openHistoryRun(runId: number) {
    if (!runId) return
    activeTarget.value = null
    activeHistoryRunId.value = runId
    contextOnlyMode.value = false
    chatOnlyMode.value = false
    initialChatPrompt.value = ''
    openNonce.value += 1
    visible.value = true
  }

  function openChatOnly(prompt = '', anchorTarget: DiagnosisTarget | null = null) {
    activeTarget.value = anchorTarget ? { ...anchorTarget } : null
    activeHistoryRunId.value = 0
    contextOnlyMode.value = false
    chatOnlyMode.value = true
    initialChatPrompt.value = prompt
    openNonce.value += 1
    visible.value = true
  }

  function close() {
    visible.value = false
  }

  return {
    visible,
    activeTarget,
    activeHistoryRunId,
    contextOnlyMode,
    chatOnlyMode,
    initialChatPrompt,
    openNonce,
    open,
    openHistoryRun,
    openChatOnly,
    close,
  }
})

export function openAIOpsDiagnosis(target: DiagnosisTarget, options?: { contextOnly?: boolean }) {
  useAIOpsDrawerStore().open(target, options)
}

export function openAIOpsInvestigationChat(prompt = '', anchorTarget: DiagnosisTarget | null = null) {
  useAIOpsDrawerStore().openChatOnly(prompt, anchorTarget)
}
