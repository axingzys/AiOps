import { computed, ref, shallowRef } from 'vue'
import { ElMessage } from 'element-plus'
import { getGroupNavigation, type AssetGroupNavigation, type AssetGroupNode } from '@/api/assetGroup'

export type AssetGroupSelection = number | 'all' | 'ungrouped'

const emptyNavigation: AssetGroupNavigation = {
  groups: [],
  hostCount: 0,
  ungroupedHostCount: 0,
  canManageGroups: false,
}

function findGroupPath(groups: AssetGroupNode[], id: number): AssetGroupNode[] {
  for (const group of groups) {
    if (group.id === id) return [group]
    const childPath = findGroupPath(group.children || [], id)
    if (childPath.length) return [group, ...childPath]
  }
  return []
}

export function useAssetGroupNavigation() {
  const navigation = shallowRef(emptyNavigation)
  const groupLoading = ref(false)
  const selection = ref<AssetGroupSelection>('all')
  const onlyGroup = ref(false)
  const groupTree = computed(() => navigation.value.groups)
  const path = computed(() => typeof selection.value === 'number' ? findGroupPath(groupTree.value, selection.value) : [])
  const selectedGroup = computed(() => path.value[path.value.length - 1])
  const scopeLabel = computed(() => {
    if (selection.value === 'all') return '全部主机'
    if (selection.value === 'ungrouped') return '未分组'
    return path.value.map(group => group.name).join(' / ')
  })
  const groupParams = computed(() => {
    if (selection.value === 'ungrouped') return { groupScope: 'ungrouped' }
    if (typeof selection.value === 'number') {
      return { groupId: selection.value, groupScope: onlyGroup.value ? 'direct' : undefined }
    }
    return {}
  })

  function selectGroup(next: AssetGroupSelection) {
    if (selection.value !== next) {
      selection.value = next
      onlyGroup.value = false
    }
  }

  let requestNumber = 0
  async function loadGroupTree() {
    const request = ++requestNumber
    groupLoading.value = true
    try {
      const result = await getGroupNavigation()
      if (request !== requestNumber) return
      navigation.value = result
      if (typeof selection.value === 'number' && !selectedGroup.value) selectGroup('all')
    } catch {
      if (request === requestNumber) ElMessage.error('获取资产分组失败')
    } finally {
      if (request === requestNumber) groupLoading.value = false
    }
  }

  return { navigation, groupLoading, groupTree, selection, onlyGroup, selectedGroup, scopeLabel, groupParams, selectGroup, loadGroupTree }
}
