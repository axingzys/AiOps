import {
  dryRunResourceYAML,
  getResourceYAML,
  getResourceYAMLHistory,
  listResourceYAMLHistory,
  rollbackResourceYAML,
  updateResourceYAML,
  type ResourceYamlRequest,
  type ResourceYamlTarget
} from '@/api/kubernetes'

export function useResourceYaml() {
  const loadYaml = (target: ResourceYamlTarget) => getResourceYAML(target)

  const dryRunYaml = (request: ResourceYamlRequest) => dryRunResourceYAML(request)

  const saveYaml = (request: ResourceYamlRequest) => updateResourceYAML(request)

  const loadHistory = (target: ResourceYamlTarget, page = 1, pageSize = 20) =>
    listResourceYAMLHistory(target, page, pageSize)

  const loadHistoryDetail = (target: ResourceYamlTarget, historyId: number) =>
    getResourceYAMLHistory(target, historyId)

  const rollbackYaml = (target: ResourceYamlTarget, historyId: number, resourceVersion?: string) =>
    rollbackResourceYAML(target, historyId, resourceVersion)

  return {
    loadYaml,
    dryRunYaml,
    saveYaml,
    loadHistory,
    loadHistoryDetail,
    rollbackYaml
  }
}
