<template>
  <!-- 1. 新建 / 编辑分组弹窗 -->
  <el-dialog
    v-model="editorVisible"
    :title="editorForm.id ? '编辑资产分组' : '新建资产分组'"
    width="min(480px, calc(100vw - 32px))"
    :close-on-click-modal="false"
    align-center
    destroy-on-close
  >
    <el-form
      ref="editorFormRef"
      :model="editorForm"
      :rules="editorRules"
      label-position="top"
      @submit.prevent="submitEditor"
    >
      <el-form-item label="分组名称" prop="name">
        <el-input
          v-model="editorForm.name"
          maxlength="100"
          placeholder="例如：珠海消防、A机柜、生产数据库"
          clearable
          autofocus
        />
      </el-form-item>

      <el-form-item label="分组类型">
        <div class="category-pill-grid" role="radiogroup" aria-label="分组类型">
          <button
            v-for="cat in categoryOptions"
            :key="cat.value"
            type="button"
            class="category-pill"
            :class="{ 'is-selected': editorForm.category === cat.value }"
            @click="editorForm.category = cat.value"
          >
            {{ cat.label }}
          </button>
        </div>
      </el-form-item>

      <el-form-item label="上级分组">
        <el-tree-select
          v-model="editorForm.parentId"
          :data="editorParentOptions"
          :props="{ value: 'id', label: 'name', children: 'children', disabled: 'disabled' }"
          check-strictly
          clearable
          filterable
          default-expand-all
          placeholder="不选则为顶级分组"
          style="width: 100%"
        />
      </el-form-item>

      <el-form-item label="备注描述">
        <el-input
          v-model="editorForm.description"
          type="textarea"
          :rows="2"
          maxlength="500"
          placeholder="选填，用于说明机柜位置、网段或业务归属"
        />
      </el-form-item>

      <div class="advanced-code-section">
        <button
          type="button"
          class="advanced-code-toggle"
          @click="showAdvancedCode = !showAdvancedCode"
        >
          <span>自定义分组编码（选填）</span>
          <span class="advanced-code-arrow">{{ showAdvancedCode ? '收起' : '展开' }}</span>
        </button>
        <div v-if="showAdvancedCode" class="advanced-code-body">
          <el-input
            v-model="editorForm.code"
            maxlength="50"
            placeholder="留空自动生成；Excel 导入可直接填分组名称或路径"
            clearable
          />
        </div>
      </div>
    </el-form>

    <template #footer>
      <div class="group-dialog-footer">
        <el-button @click="editorVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :loading="editorSubmitting" @click="submitEditor">
          {{ editorForm.id ? '保存修改' : '创建分组' }}
        </el-button>
      </div>
    </template>
  </el-dialog>

  <!-- 2. 安全删除分组弹窗（支持组内主机一键迁移） -->
  <el-dialog
    v-model="deleteVisible"
    title="删除资产分组"
    width="min(460px, calc(100vw - 32px))"
    :close-on-click-modal="false"
    align-center
    destroy-on-close
  >
    <template v-if="deletingGroup">
      <div v-if="deletingHasChildren" class="group-callout is-warning">
        <div class="group-callout-title">无法直接删除「{{ deletingGroup.name }}」</div>
        <div class="group-callout-desc">
          该分组包含 {{ deletingGroup.children?.length }} 个子分组。请先在左侧树将子分组拖出或删除后，再删除此分组。
        </div>
      </div>

      <template v-else-if="deletingGroup.directHostCount > 0">
        <div class="group-callout is-info">
          <div class="group-callout-title">
            「{{ deletingGroup.name }}」下有 {{ deletingGroup.directHostCount }} 台直属主机
          </div>
          <div class="group-callout-desc">
            删除分组不会删除任何主机，请选择这些主机的归属去向：
          </div>
        </div>

        <el-radio-group v-model="deleteRelocateMode" class="relocate-mode-group">
          <el-radio value="ungrouped">移回「未分组」</el-radio>
          <el-radio value="group" :disabled="relocateGroupOptions.length === 0">迁移至其他分组</el-radio>
        </el-radio-group>

        <el-tree-select
          v-if="deleteRelocateMode === 'group'"
          v-model="deleteTargetGroupId"
          :data="relocateGroupOptions"
          :props="{ value: 'id', label: 'name', children: 'children', disabled: 'disabled' }"
          check-strictly
          filterable
          default-expand-all
          placeholder="请选择迁移目标分组"
          style="width: 100%; margin-top: 10px;"
        />
      </template>

      <p v-else class="delete-confirm-plain">
        确定删除空分组 <strong>「{{ deletingGroup.name }}」</strong> 吗？关联在该分组上的空角色授权也会一并清理。
      </p>
    </template>

    <template #footer>
      <div class="group-dialog-footer">
        <el-button @click="deleteVisible = false">{{ deletingHasChildren ? '知道了' : '取消' }}</el-button>
        <el-button
          v-if="!deletingHasChildren"
          type="danger"
          :loading="deleteSubmitting"
          @click="submitDelete"
        >
          {{ deletingGroup && deletingGroup.directHostCount > 0 ? '迁移主机并删除' : '删除分组' }}
        </el-button>
      </div>
    </template>
  </el-dialog>

  <!-- 3. 批量移动所选主机分组弹窗 -->
  <el-dialog
    v-model="batchMoveVisible"
    title="批量移动主机分组"
    width="min(480px, calc(100vw - 32px))"
    :close-on-click-modal="false"
    align-center
    destroy-on-close
  >
    <div class="batch-move-summary">
      <div class="batch-move-count">已选 {{ movingHosts.length }} 台主机</div>
      <div class="batch-move-chips">
        <span v-for="host in movingHosts.slice(0, 4)" :key="host.id" class="host-chip">
          {{ host.name || host.ip }}
        </span>
        <span v-if="movingHosts.length > 4" class="host-chip is-more">
          +{{ movingHosts.length - 4 }} 台
        </span>
      </div>
    </div>

    <el-radio-group v-model="batchMoveMode" class="relocate-mode-group">
      <el-radio value="group">移入指定分组</el-radio>
      <el-radio value="ungrouped">移出至「未分组」</el-radio>
    </el-radio-group>

    <el-tree-select
      v-if="batchMoveMode === 'group'"
      v-model="batchMoveGroupId"
      :data="props.groups"
      :props="{ value: 'id', label: 'name', children: 'children' }"
      check-strictly
      filterable
      default-expand-all
      placeholder="搜索并选择目标分组"
      style="width: 100%; margin-top: 12px;"
    />

    <template #footer>
      <div class="group-dialog-footer">
        <el-button @click="batchMoveVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :loading="batchMoveSubmitting" @click="submitBatchMove">
          确认移动
        </el-button>
      </div>
    </template>
  </el-dialog>

  <!-- 4. 向指定分组移入主机弹窗（站在分组视角快速拉入主机） -->
  <el-dialog
    v-model="assignVisible"
    :title="assignTargetGroup ? `移入主机至「${assignTargetGroup.name}」` : '移入主机'"
    width="min(680px, calc(100vw - 32px))"
    :close-on-click-modal="false"
    align-center
    destroy-on-close
  >
    <div class="assign-toolbar">
      <el-radio-group v-model="assignScopeFilter" size="small" @change="loadAssignableHosts">
        <el-radio-button value="ungrouped">未分组主机</el-radio-button>
        <el-radio-button value="all">全部可移入主机</el-radio-button>
      </el-radio-group>
      <el-input
        v-model="assignKeyword"
        placeholder="搜索主机名称或 IP..."
        clearable
        size="small"
        class="assign-search-input"
        @input="scheduleLoadAssignableHosts"
        @clear="loadAssignableHosts"
      >
        <template #prefix><el-icon><Search /></el-icon></template>
      </el-input>
    </div>

    <el-table
      v-loading="assignLoading"
      :data="assignCandidates"
      max-height="360"
      row-key="id"
      empty-text="当前筛选范围内没有可移入的主机"
      @selection-change="handleAssignSelectionChange"
    >
      <el-table-column type="selection" width="44" />
      <el-table-column label="主机名称" prop="name" min-width="180" show-overflow-tooltip />
      <el-table-column label="IP 地址" prop="ip" width="150" />
      <el-table-column label="当前分组" min-width="140" show-overflow-tooltip>
        <template #default="{ row }">
          <span class="current-group-badge" :class="{ 'is-ungrouped': !row.groupId }">
            {{ groupNameById(row.groupId) }}
          </span>
        </template>
      </el-table-column>
    </el-table>

    <template #footer>
      <div class="group-dialog-footer is-split">
        <span class="selected-hint">已勾选 {{ assignSelectedHosts.length }} 台主机</span>
        <div>
          <el-button @click="assignVisible = false">取消</el-button>
          <el-button
            class="asset-primary-action"
            :disabled="assignSelectedHosts.length === 0"
            :loading="assignSubmitting"
            @click="submitAssignHosts"
          >
            移入所选主机 ({{ assignSelectedHosts.length }})
          </el-button>
        </div>
      </div>
    </template>
  </el-dialog>

  <!-- 5. 旧宿主机子目录一键转为宿主机承载拓扑弹窗 -->
  <el-dialog
    v-model="convertVisible"
    :title="convertGroup ? `将「${convertGroup.name}」转为宿主机拓扑` : '转为宿主机拓扑'"
    width="min(520px, calc(100vw - 32px))"
    :close-on-click-modal="false"
    align-center
    destroy-on-close
  >
    <div v-if="convertGroup" class="group-callout is-info">
      <div class="group-callout-title">把“以宿主机命名的文件夹”升级为真实母子机关系</div>
      <div class="group-callout-desc">
        转换后，该分组内的 {{ convertGroup.directHostCount }} 台主机将自动关联为这台宿主机的下属虚拟机，可在左侧「拓扑」视角随时按母机查看。
      </div>
    </div>

    <el-form label-position="top" @submit.prevent="submitConvertHypervisor">
      <el-form-item label="宿主机来源">
        <el-radio-group v-model="convertForm.mode">
          <el-radio value="create">登记/自动匹配宿主机 IP</el-radio>
          <el-radio value="existing" :disabled="hypervisorOptions.length === 0">绑定到已录入的宿主机</el-radio>
        </el-radio-group>
      </el-form-item>

      <template v-if="convertForm.mode === 'existing'">
        <el-form-item label="选择已有宿主机" required>
          <el-select v-model="convertForm.hypervisorHostId" filterable placeholder="搜索宿主机名称或 IP" style="width: 100%">
            <el-option
              v-for="hv in hypervisorOptions"
              :key="hv.id"
              :value="hv.id"
              :label="`${hv.name} (${hv.ip}) · ${hv.hypervisorTypeText}`"
            />
          </el-select>
        </el-form-item>
      </template>

      <template v-else>
        <el-row :gutter="12">
          <el-col :span="14">
            <el-form-item label="宿主机名称" required>
              <el-input v-model="convertForm.hypervisorName" placeholder="如：B机柜-ESXi-81" />
            </el-form-item>
          </el-col>
          <el-col :span="10">
            <el-form-item label="虚拟化类型" required>
              <el-select v-model="convertForm.hypervisorType" style="width: 100%">
                <el-option label="VMware ESXi" value="esxi" />
                <el-option label="Proxmox VE" value="pve" />
                <el-option label="KVM / QEMU" value="kvm" />
                <el-option label="Hyper-V" value="hyperv" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item label="宿主机管理 IP（若该 IP 已在主机列表中会自动升级为宿主机）" required>
          <el-input v-model="convertForm.hypervisorIp" placeholder="例如：192.168.169.81" />
        </el-form-item>
      </template>

      <el-form-item label="宿主机与虚拟机归属分组">
        <el-tree-select
          v-model="convertForm.targetGroupId"
          :data="convertTargetGroupOptions"
          :props="{ value: 'id', label: 'name', children: 'children', disabled: 'disabled' }"
          check-strictly
          clearable
          filterable
          default-expand-all
          placeholder="默认归入上级机柜/分组"
          style="width: 100%"
        />
      </el-form-item>

      <el-checkbox v-model="convertForm.deleteSourceGroup">
        转换完成后自动合并至上方分组并移除原「{{ convertGroup?.name }}」子目录
      </el-checkbox>
    </el-form>

    <template #footer>
      <div class="group-dialog-footer">
        <el-button @click="convertVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :loading="convertSubmitting" @click="submitConvertHypervisor">
          确认转换
        </el-button>
      </div>
    </template>
  </el-dialog>

  <!-- 6. 批量绑定所属宿主机弹窗 -->
  <el-dialog
    v-model="batchParentVisible"
    title="绑定所属虚拟化宿主机"
    width="min(480px, calc(100vw - 32px))"
    :close-on-click-modal="false"
    align-center
    destroy-on-close
  >
    <div class="batch-move-summary">
      <div class="batch-move-count">已选 {{ parentTargetHosts.length }} 台主机</div>
      <div class="batch-move-chips">
        <span v-for="host in parentTargetHosts.slice(0, 4)" :key="host.id" class="host-chip">
          {{ host.name || host.ip }}
        </span>
        <span v-if="parentTargetHosts.length > 4" class="host-chip is-more">
          +{{ parentTargetHosts.length - 4 }} 台
        </span>
      </div>
    </div>

    <el-radio-group v-model="batchParentMode" class="relocate-mode-group">
      <el-radio value="bind" :disabled="hypervisorOptions.length === 0">关联到指定宿主机 (ESXi / PVE / KVM)</el-radio>
      <el-radio value="detach">解除宿主机关联</el-radio>
    </el-radio-group>

    <div v-if="hypervisorOptions.length === 0" class="group-callout is-warning" style="margin-top: 10px;">
      <div class="group-callout-desc">
        当前尚未录入虚拟化宿主机。请先点击右上角「新增主机」将主机角色设为「虚拟化宿主机」，或将已有宿主机编辑为虚拟化宿主机。
      </div>
    </div>

    <el-select
      v-if="batchParentMode === 'bind' && hypervisorOptions.length > 0"
      v-model="selectedParentHostId"
      filterable
      placeholder="搜索并选择宿主机"
      style="width: 100%; margin-top: 12px;"
    >
      <el-option
        v-for="hv in hypervisorOptions"
        :key="hv.id"
        :value="hv.id"
        :label="`${hv.name} (${hv.ip})${hv.groupName ? ' · ' + hv.groupName : ''}`"
      />
    </el-select>

    <template #footer>
      <div class="group-dialog-footer">
        <el-button @click="batchParentVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :loading="batchParentSubmitting" @click="submitBatchParent">
          确认保存
        </el-button>
      </div>
    </template>
  </el-dialog>

  <!-- 7. 批量管理主机标签弹窗 -->
  <el-dialog
    v-model="batchTagsVisible"
    title="批量管理业务/环境标签"
    width="min(480px, calc(100vw - 32px))"
    :close-on-click-modal="false"
    align-center
    destroy-on-close
  >
    <div class="batch-move-summary">
      <div class="batch-move-count">已选 {{ tagTargetHosts.length }} 台主机</div>
      <div class="batch-move-chips">
        <span v-for="host in tagTargetHosts.slice(0, 4)" :key="host.id" class="host-chip">
          {{ host.name || host.ip }}
        </span>
        <span v-if="tagTargetHosts.length > 4" class="host-chip is-more">
          +{{ tagTargetHosts.length - 4 }} 台
        </span>
      </div>
    </div>

    <el-form label-position="top" @submit.prevent="submitBatchTags">
      <el-form-item label="操作方式">
        <el-radio-group v-model="batchTagsMode">
          <el-radio-button value="add">追加标签</el-radio-button>
          <el-radio-button value="remove">移除指定标签</el-radio-button>
          <el-radio-button value="replace">覆盖全部标签</el-radio-button>
        </el-radio-group>
      </el-form-item>

      <el-form-item :label="batchTagsMode === 'replace' ? '新标签列表（留空则清空标签）' : '选择或输入标签（回车创建）'">
        <el-select
          v-model="batchTagsValues"
          multiple
          filterable
          allow-create
          default-first-option
          clearable
          placeholder="例如：中间件、devops、考试环境、数据库"
          style="width: 100%"
        >
          <el-option v-for="tag in availableTagSuggestions" :key="tag" :label="tag" :value="tag" />
        </el-select>
      </el-form-item>
    </el-form>

    <template #footer>
      <div class="group-dialog-footer">
        <el-button @click="batchTagsVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :loading="batchTagsSubmitting" @click="submitBatchTags">
          保存标签
        </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { Search } from '@element-plus/icons-vue'
import {
  convertGroupToHypervisor,
  createGroup,
  deleteGroup,
  updateGroup,
  type AssetGroupCategory,
  type AssetGroupNode
} from '@/api/assetGroup'
import {
  batchAssignHostsParent,
  batchMoveHostsGroup,
  batchUpdateHostsTags,
  getHostList,
  type HostPerspectiveHypervisor
} from '@/api/host'
import type { AssetGroupSelection } from '../useAssetGroupNavigation'

interface HostBrief {
  id: number
  name: string
  ip?: string
  groupId?: number
}

interface TreeSelectOption {
  id: number
  name: string
  disabled?: boolean
  children?: TreeSelectOption[]
}

const props = withDefaults(
  defineProps<{
    groups: AssetGroupNode[]
    hypervisors?: HostPerspectiveHypervisor[]
    knownTags?: string[]
  }>(),
  {
    hypervisors: () => [],
    knownTags: () => []
  }
)

const emit = defineEmits<{
  changed: [payload?: { select?: AssetGroupSelection; selectHypervisorId?: number }]
}>()

const hypervisorOptions = computed(() => props.hypervisors || [])

const categoryOptions: Array<{ label: string; value: AssetGroupCategory }> = [
  { label: '普通目录', value: 'general' },
  { label: '机房机柜', value: 'rack' },
  { label: '客户站点', value: 'site' },
  { label: '云资源域', value: 'cloud' },
  { label: '业务环境', value: 'business' }
]

function buildTreeOptions(nodes: AssetGroupNode[], blockedSubtreeId?: number, parentBlocked = false): TreeSelectOption[] {
  return nodes.map(node => {
    const disabled = parentBlocked || node.id === blockedSubtreeId
    return {
      id: node.id,
      name: node.name,
      disabled,
      children: node.children?.length ? buildTreeOptions(node.children, blockedSubtreeId, disabled) : undefined
    }
  })
}

const groupPathMap = computed(() => {
  const map = new Map<number, string>()
  const walk = (nodes: AssetGroupNode[], prefix: string) => {
    for (const node of nodes) {
      const full = prefix ? `${prefix} / ${node.name}` : node.name
      map.set(node.id, full)
      if (node.children?.length) walk(node.children, full)
    }
  }
  walk(props.groups, '')
  return map
})

function groupNameById(groupId?: number): string {
  if (!groupId) return '未分组'
  return groupPathMap.value.get(groupId) || '未分组'
}

// ---------------- 1. 新建 / 编辑分组 ----------------
const editorVisible = ref(false)
const editorSubmitting = ref(false)
const showAdvancedCode = ref(false)
const editorFormRef = ref<FormInstance>()
const editorForm = reactive({
  id: 0,
  parentId: null as number | null,
  name: '',
  code: '',
  category: 'general' as AssetGroupCategory,
  description: '',
  sort: 0
})

const editorRules: FormRules = {
  name: [
    { required: true, message: '请输入分组名称', trigger: 'blur' },
    { min: 1, max: 100, message: '分组名称长度不超过 100 个字符', trigger: 'blur' }
  ]
}

const editorParentOptions = computed(() =>
  buildTreeOptions(props.groups, editorForm.id || undefined)
)

function openCreate(parent?: AssetGroupNode | null) {
  editorForm.id = 0
  editorForm.parentId = parent?.id || null
  editorForm.name = ''
  editorForm.code = ''
  editorForm.category = parent?.category || 'general'
  editorForm.description = ''
  editorForm.sort = 0
  showAdvancedCode.value = false
  editorVisible.value = true
}

function openEdit(group: AssetGroupNode) {
  editorForm.id = group.id
  editorForm.parentId = group.parentId && group.parentId > 0 ? group.parentId : null
  editorForm.name = group.name
  editorForm.code = group.code || ''
  editorForm.category = group.category || 'general'
  editorForm.description = group.description || ''
  editorForm.sort = group.sort || 0
  showAdvancedCode.value = false
  editorVisible.value = true
}

async function submitEditor() {
  if (!editorFormRef.value) return
  const valid = await editorFormRef.value.validate().catch(() => false)
  if (!valid) return

  editorSubmitting.value = true
  try {
    const payload = {
      parentId: editorForm.parentId || 0,
      name: editorForm.name.trim(),
      code: editorForm.code.trim(),
      category: editorForm.category,
      description: editorForm.description.trim(),
      sort: editorForm.sort
    }
    if (editorForm.id > 0) {
      await updateGroup(editorForm.id, payload)
      ElMessage.success('分组已更新')
      editorVisible.value = false
      emit('changed')
    } else {
      const created: any = await createGroup(payload)
      ElMessage.success(`已创建分组「${payload.name}」`)
      editorVisible.value = false
      emit('changed', created?.id ? { select: Number(created.id) } : undefined)
    }
  } catch (error: any) {
    ElMessage.error(error?.message || '保存分组失败')
  } finally {
    editorSubmitting.value = false
  }
}

// ---------------- 2. 安全删除分组 ----------------
const deleteVisible = ref(false)
const deleteSubmitting = ref(false)
const deletingGroup = ref<AssetGroupNode | null>(null)
const deleteRelocateMode = ref<'ungrouped' | 'group'>('ungrouped')
const deleteTargetGroupId = ref<number | null>(null)

const deletingHasChildren = computed(() => (deletingGroup.value?.children?.length || 0) > 0)

const relocateGroupOptions = computed(() => {
  if (!deletingGroup.value) return []
  return buildTreeOptions(props.groups, deletingGroup.value.id).filter(item => !item.disabled || item.children?.length)
})

function openDelete(group: AssetGroupNode) {
  deletingGroup.value = group
  deleteRelocateMode.value = 'ungrouped'
  deleteTargetGroupId.value = null
  deleteVisible.value = true
}

async function submitDelete() {
  if (!deletingGroup.value || deletingHasChildren.value) return
  const target = deletingGroup.value
  const hasHosts = target.directHostCount > 0
  if (hasHosts && deleteRelocateMode.value === 'group' && !deleteTargetGroupId.value) {
    ElMessage.warning('请选择主机迁移目标分组')
    return
  }

  deleteSubmitting.value = true
  try {
    const targetGroupId = deleteRelocateMode.value === 'group' ? Number(deleteTargetGroupId.value || 0) : 0
    await deleteGroup(
      target.id,
      hasHosts ? { relocateHosts: true, targetGroupId } : undefined
    )
    ElMessage.success(`已删除分组「${target.name}」`)
    deleteVisible.value = false
    emit('changed', { select: hasHosts && targetGroupId > 0 ? targetGroupId : 'all' })
  } catch (error: any) {
    ElMessage.error(error?.message || '删除分组失败')
  } finally {
    deleteSubmitting.value = false
  }
}

// ---------------- 3. 批量移动主机分组 ----------------
const batchMoveVisible = ref(false)
const batchMoveSubmitting = ref(false)
const movingHosts = ref<HostBrief[]>([])
const batchMoveMode = ref<'group' | 'ungrouped'>('group')
const batchMoveGroupId = ref<number | null>(null)

function openBatchMove(hosts: HostBrief[]) {
  if (!hosts.length) {
    ElMessage.warning('请先选择要移动的主机')
    return
  }
  movingHosts.value = hosts
  batchMoveMode.value = props.groups.length > 0 ? 'group' : 'ungrouped'
  batchMoveGroupId.value = null
  batchMoveVisible.value = true
}

async function submitBatchMove() {
  if (!movingHosts.value.length) return
  if (batchMoveMode.value === 'group' && !batchMoveGroupId.value) {
    ElMessage.warning('请选择目标分组')
    return
  }
  const targetId = batchMoveMode.value === 'group' ? Number(batchMoveGroupId.value) : 0
  batchMoveSubmitting.value = true
  try {
    await batchMoveHostsGroup({
      hostIds: movingHosts.value.map(h => h.id),
      groupId: targetId
    })
    const targetName = targetId > 0 ? `「${groupNameById(targetId)}」` : '「未分组」'
    ElMessage.success(`已将 ${movingHosts.value.length} 台主机移至${targetName}`)
    batchMoveVisible.value = false
    emit('changed')
  } catch (error: any) {
    ElMessage.error(error?.message || '移动主机分组失败')
  } finally {
    batchMoveSubmitting.value = false
  }
}

// ---------------- 4. 向指定分组移入主机 ----------------
const assignVisible = ref(false)
const assignLoading = ref(false)
const assignSubmitting = ref(false)
const assignTargetGroup = ref<AssetGroupNode | null>(null)
const assignScopeFilter = ref<'ungrouped' | 'all'>('ungrouped')
const assignKeyword = ref('')
const assignCandidates = ref<HostBrief[]>([])
const assignSelectedHosts = ref<HostBrief[]>([])
let assignSearchTimer: ReturnType<typeof setTimeout> | null = null

async function loadAssignableHosts() {
  if (!assignTargetGroup.value) return
  assignLoading.value = true
  assignSelectedHosts.value = []
  try {
    const params: Record<string, any> = {
      page: 1,
      pageSize: 200
    }
    if (assignKeyword.value.trim()) {
      params.keyword = assignKeyword.value.trim()
    }
    if (assignScopeFilter.value === 'ungrouped') {
      params.groupScope = 'ungrouped'
    }
    const res: any = await getHostList(params)
    const list: any[] = Array.isArray(res?.list) ? res.list : Array.isArray(res) ? res : []
    const targetId = assignTargetGroup.value.id
    assignCandidates.value = list.filter(item => Number(item.groupId || 0) !== targetId)
    if (assignScopeFilter.value === 'ungrouped' && assignCandidates.value.length === 0 && !assignKeyword.value.trim()) {
      // 未分组为空时自动切到全部可移入主机，减少一次无效点击
      assignScopeFilter.value = 'all'
      const allRes: any = await getHostList({ page: 1, pageSize: 200 })
      const allList: any[] = Array.isArray(allRes?.list) ? allRes.list : Array.isArray(allRes) ? allRes : []
      assignCandidates.value = allList.filter(item => Number(item.groupId || 0) !== targetId)
    }
  } catch (error: any) {
    ElMessage.error(error?.message || '读取可选主机失败')
  } finally {
    assignLoading.value = false
  }
}

function scheduleLoadAssignableHosts() {
  if (assignSearchTimer) clearTimeout(assignSearchTimer)
  assignSearchTimer = setTimeout(() => {
    void loadAssignableHosts()
  }, 240)
}

function openAssignHosts(group: AssetGroupNode) {
  assignTargetGroup.value = group
  assignScopeFilter.value = 'ungrouped'
  assignKeyword.value = ''
  assignCandidates.value = []
  assignSelectedHosts.value = []
  assignVisible.value = true
  void loadAssignableHosts()
}

function handleAssignSelectionChange(rows: HostBrief[]) {
  assignSelectedHosts.value = rows
}

async function submitAssignHosts() {
  if (!assignTargetGroup.value || assignSelectedHosts.value.length === 0) return
  assignSubmitting.value = true
  try {
    await batchMoveHostsGroup({
      hostIds: assignSelectedHosts.value.map(h => h.id),
      groupId: assignTargetGroup.value.id
    })
    ElMessage.success(`已将 ${assignSelectedHosts.value.length} 台主机移入「${assignTargetGroup.value.name}」`)
    assignVisible.value = false
    emit('changed', { select: assignTargetGroup.value.id })
  } catch (error: any) {
    ElMessage.error(error?.message || '移入主机失败')
  } finally {
    assignSubmitting.value = false
  }
}

onBeforeUnmount(() => {
  if (assignSearchTimer) clearTimeout(assignSearchTimer)
})

// ---------------- 5. 转为宿主机承载拓扑 ----------------
const convertVisible = ref(false)
const convertSubmitting = ref(false)
const convertGroup = ref<AssetGroupNode | null>(null)
const convertForm = reactive({
  mode: 'create' as 'create' | 'existing',
  hypervisorHostId: null as number | null,
  hypervisorName: '',
  hypervisorIp: '',
  hypervisorType: 'esxi',
  targetGroupId: null as number | null,
  deleteSourceGroup: true
})

const convertTargetGroupOptions = computed(() => {
  if (!convertGroup.value) return []
  return buildTreeOptions(props.groups, convertGroup.value.id)
})

function extractIPv4Hint(text: string): string {
  const m = text.match(/\b(?:\d{1,3}\.){3}\d{1,3}\b/)
  return m ? m[0] : ''
}

function openConvertHypervisor(group: AssetGroupNode) {
  convertGroup.value = group
  const ipHint = extractIPv4Hint(group.name) || extractIPv4Hint(group.code || '')
  const matchedHV = ipHint ? hypervisorOptions.value.find(hv => hv.ip === ipHint) : undefined
  convertForm.mode = matchedHV ? 'existing' : 'create'
  convertForm.hypervisorHostId = matchedHV ? matchedHV.id : null
  convertForm.hypervisorIp = ipHint
  convertForm.hypervisorName = ipHint && group.name === ipHint ? `ESXi-${ipHint}` : group.name
  convertForm.hypervisorType = (group.name + ' ' + (group.code || '')).toLowerCase().includes('pve') ? 'pve' : 'esxi'
  convertForm.targetGroupId = group.parentId && group.parentId > 0 ? group.parentId : null
  convertForm.deleteSourceGroup = Boolean(group.parentId && group.parentId > 0)
  convertVisible.value = true
}

async function submitConvertHypervisor() {
  if (!convertGroup.value) return
  if (convertForm.mode === 'existing' && !convertForm.hypervisorHostId) {
    ElMessage.warning('请选择目标宿主机')
    return
  }
  if (convertForm.mode === 'create' && !convertForm.hypervisorIp.trim()) {
    ElMessage.warning('请输入宿主机管理 IP 地址')
    return
  }
  convertSubmitting.value = true
  try {
    const targetGroupId = convertForm.targetGroupId || 0
    const res = await convertGroupToHypervisor(convertGroup.value.id, {
      hypervisorHostId: convertForm.mode === 'existing' ? Number(convertForm.hypervisorHostId) : 0,
      hypervisorName: convertForm.hypervisorName.trim(),
      hypervisorIp: convertForm.hypervisorIp.trim(),
      hypervisorType: convertForm.hypervisorType,
      targetGroupId,
      moveHostsToParentGroup: convertForm.deleteSourceGroup || targetGroupId !== convertGroup.value.id,
      deleteSourceGroup: convertForm.deleteSourceGroup
    })
    ElMessage.success(`已转为宿主机「${res.hypervisorName}」，关联 ${res.boundVmCount} 台虚拟机`)
    convertVisible.value = false
    emit('changed', { selectHypervisorId: res.hypervisorId })
  } catch (error: any) {
    ElMessage.error(error?.message || '转换宿主机拓扑失败')
  } finally {
    convertSubmitting.value = false
  }
}

// ---------------- 6. 批量绑定所属宿主机 ----------------
const batchParentVisible = ref(false)
const batchParentSubmitting = ref(false)
const parentTargetHosts = ref<HostBrief[]>([])
const batchParentMode = ref<'bind' | 'detach'>('bind')
const selectedParentHostId = ref<number | null>(null)

function openBatchParent(hosts: HostBrief[], preselectedParentId?: number) {
  if (!hosts.length) {
    ElMessage.warning('请先选择目标主机')
    return
  }
  parentTargetHosts.value = hosts
  batchParentMode.value = hypervisorOptions.value.length > 0 ? 'bind' : 'detach'
  selectedParentHostId.value = preselectedParentId || (hypervisorOptions.value[0]?.id ?? null)
  batchParentVisible.value = true
}

async function submitBatchParent() {
  if (!parentTargetHosts.value.length) return
  if (batchParentMode.value === 'bind' && !selectedParentHostId.value) {
    ElMessage.warning('请选择所属宿主机')
    return
  }
  const parentHostId = batchParentMode.value === 'bind' ? Number(selectedParentHostId.value) : 0
  batchParentSubmitting.value = true
  try {
    await batchAssignHostsParent({
      hostIds: parentTargetHosts.value.map(h => h.id),
      parentHostId
    })
    ElMessage.success(parentHostId > 0 ? `已将 ${parentTargetHosts.value.length} 台主机关联至所选宿主机` : '已解除宿主机关联')
    batchParentVisible.value = false
    emit('changed')
  } catch (error: any) {
    ElMessage.error(error?.message || '更新宿主机关联失败')
  } finally {
    batchParentSubmitting.value = false
  }
}

// ---------------- 7. 批量管理标签 ----------------
const batchTagsVisible = ref(false)
const batchTagsSubmitting = ref(false)
const tagTargetHosts = ref<HostBrief[]>([])
const batchTagsMode = ref<'add' | 'remove' | 'replace'>('add')
const batchTagsValues = ref<string[]>([])

const availableTagSuggestions = computed(() => {
  const defaults = ['中间件', 'devops', '考试环境', '生产环境', '数据库', '缓存']
  const set = new Set<string>([...(props.knownTags || []), ...defaults])
  return Array.from(set)
})

function openBatchTags(hosts: HostBrief[]) {
  if (!hosts.length) {
    ElMessage.warning('请先选择目标主机')
    return
  }
  tagTargetHosts.value = hosts
  batchTagsMode.value = 'add'
  batchTagsValues.value = []
  batchTagsVisible.value = true
}

async function submitBatchTags() {
  if (!tagTargetHosts.value.length) return
  if ((batchTagsMode.value === 'add' || batchTagsMode.value === 'remove') && batchTagsValues.value.length === 0) {
    ElMessage.warning('请选择或输入至少一个标签')
    return
  }
  batchTagsSubmitting.value = true
  try {
    await batchUpdateHostsTags({
      hostIds: tagTargetHosts.value.map(h => h.id),
      mode: batchTagsMode.value,
      tags: batchTagsValues.value
    })
    ElMessage.success(`已更新 ${tagTargetHosts.value.length} 台主机的标签`)
    batchTagsVisible.value = false
    emit('changed')
  } catch (error: any) {
    ElMessage.error(error?.message || '批量更新标签失败')
  } finally {
    batchTagsSubmitting.value = false
  }
}

defineExpose({
  openCreate,
  openEdit,
  openDelete,
  openBatchMove,
  openAssignHosts,
  openConvertHypervisor,
  openBatchParent,
  openBatchTags
})
</script>

<style scoped>
.advanced-code-section {
  margin-top: 4px;
  border-top: 1px dashed var(--el-border-color-lighter);
  padding-top: 10px;
}

.category-pill-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.category-pill {
  padding: 5px 11px;
  border-radius: 6px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  color: #475569;
  font-size: 12px;
  cursor: pointer;
  transition: all 0.15s ease;
}

.category-pill:hover {
  border-color: #cbd5e1;
  color: #0f172a;
}

.category-pill.is-selected {
  background: #0f172a;
  border-color: #0f172a;
  color: #ffffff;
  font-weight: 500;
}

.advanced-code-toggle {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0;
  border: none;
  background: transparent;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  cursor: pointer;
}

.advanced-code-toggle:hover {
  color: var(--el-text-color-primary);
}

.advanced-code-arrow {
  color: var(--el-color-primary);
}

.advanced-code-body {
  margin-top: 8px;
}

.group-callout {
  padding: 12px 14px;
  border-radius: 8px;
  font-size: 13px;
  line-height: 1.6;
}

.group-callout.is-warning {
  background: #fffbeb;
  border: 1px solid #fde68a;
  color: #92400e;
}

.group-callout.is-info {
  background: #f8fafc;
  border: 1px solid var(--el-border-color-light);
  color: var(--el-text-color-primary);
  margin-bottom: 14px;
}

.group-callout-title {
  font-weight: 600;
  margin-bottom: 4px;
}

.group-callout-desc {
  color: var(--el-text-color-regular);
  font-size: 12px;
}

.relocate-mode-group {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}

.delete-confirm-plain {
  margin: 4px 0;
  color: var(--el-text-color-regular);
  line-height: 1.6;
}

.batch-move-summary {
  padding: 12px 14px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid var(--el-border-color-lighter);
  margin-bottom: 14px;
}

.batch-move-count {
  font-weight: 600;
  font-size: 13px;
  color: var(--el-text-color-primary);
  margin-bottom: 8px;
}

.batch-move-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.host-chip {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 4px;
  background: #ffffff;
  border: 1px solid var(--el-border-color-light);
  font-size: 12px;
  color: var(--el-text-color-regular);
}

.host-chip.is-more {
  background: var(--el-fill-color-light);
  color: var(--el-text-color-secondary);
}

.assign-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.assign-search-input {
  width: 220px;
}

.current-group-badge {
  font-size: 12px;
  color: var(--el-text-color-regular);
}

.current-group-badge.is-ungrouped {
  color: var(--el-text-color-placeholder);
}

.group-dialog-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

.group-dialog-footer.is-split {
  justify-content: space-between;
}

.selected-hint {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
</style>
