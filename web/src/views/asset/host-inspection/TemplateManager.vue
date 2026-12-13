<template>
  <section v-loading="loading && templates.length === 0" class="template-manager insp-workbench-surface">
    <div class="insp-status-strip" aria-label="巡检模板分类筛选">
      <div class="insp-pill-group" role="group" aria-label="按模板类型筛选">
        <button
          type="button"
          class="insp-filter-pill"
          :class="{ 'is-active': scopeFilter === 'all' }"
          :aria-pressed="scopeFilter === 'all'"
          @click="scopeFilter = 'all'"
        >
          <span>全部模板</span>
          <strong>{{ templates.length }}</strong>
        </button>
        <button
          type="button"
          class="insp-filter-pill"
          :class="{ 'is-active': scopeFilter === 'custom' }"
          :aria-pressed="scopeFilter === 'custom'"
          @click="scopeFilter = 'custom'"
        >
          <i class="insp-dot is-active" aria-hidden="true" />
          <span>自定义模板</span>
          <strong>{{ customCount }}</strong>
        </button>
        <button
          type="button"
          class="insp-filter-pill"
          :class="{ 'is-active': scopeFilter === 'builtin' }"
          :aria-pressed="scopeFilter === 'builtin'"
          @click="scopeFilter = 'builtin'"
        >
          <i class="insp-dot" aria-hidden="true" />
          <span>系统内置</span>
          <strong>{{ builtinCount }}</strong>
        </button>
      </div>
      <span class="insp-cell-sub">模板变更会自动递增版本号，历史报告保留执行时的模板快照</span>
    </div>

    <div class="insp-toolbar">
      <div class="insp-toolbar-fields">
        <el-input
          v-model="keyword"
          class="insp-toolbar-search"
          aria-label="搜索巡检模板"
          placeholder="搜索模板名称或用途说明"
          clearable
          :prefix-icon="Search"
        />
      </div>
      <div class="insp-toolbar-actions">
        <el-button :icon="Refresh" :loading="loading" @click="load">刷新</el-button>
        <el-button v-if="keyword || scopeFilter !== 'all'" @click="resetTemplateFilters">重置</el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="error" type="error" :closable="false" class="template-alert" />

    <div v-if="filteredTemplates.length > 0" class="template-grid">
      <article
        v-for="item in filteredTemplates"
        :key="item.id"
        class="template-card"
        :class="{ 'is-custom': !item.builtin }"
      >
        <header class="template-card-header">
          <div class="template-title-wrap">
            <h3 :title="item.name">{{ item.name }}</h3>
            <div class="template-badges">
              <span class="insp-scope-badge" :class="item.builtin ? 'is-single' : 'is-site'">
                {{ item.builtin ? '内置' : '自定义' }}
              </span>
              <span class="template-ver-pill insp-mono">v{{ item.version }}</span>
              <span class="template-window-pill">{{ formatMetricWindow(item.reportWindow) }}</span>
            </div>
          </div>
        </header>

        <p class="template-desc">{{ item.description || '按预设基础检查项与主机告警规则执行健康评估' }}</p>

        <div class="template-specs">
          <div class="spec-row">
            <span class="spec-label">基础检查</span>
            <div class="spec-tags">
              <span v-for="category in item.categories" :key="category" class="category-chip">
                {{ categoryText(category) }}
              </span>
              <span v-if="!item.categories?.length" class="insp-cell-sub">未勾选基础项</span>
            </div>
          </div>

          <div class="spec-row">
            <span class="spec-label">告警规则</span>
            <span class="spec-value">
              {{ item.monitorMode === 'auto' ? '自动纳入本机启用规则' : `固定选择 ${item.monitorRuleIds?.length || 0} 条规则` }}
            </span>
          </div>

          <div v-if="item.allowedExposedPorts?.length" class="spec-row">
            <span class="spec-label">放行端口</span>
            <span class="spec-value insp-mono">{{ item.allowedExposedPorts.join('、') }}</span>
          </div>

          <div v-if="item.excludedAppLogRuleNames?.length" class="spec-row">
            <span class="spec-label">排除规则</span>
            <span class="spec-value">{{ item.excludedAppLogRuleNames.join('、') }}</span>
          </div>

          <div v-if="item.appendices?.length" class="spec-row">
            <span class="spec-label">报告附录</span>
            <span class="spec-value">{{ item.appendices.map(appendixText).join('、') }}</span>
          </div>
        </div>

        <footer class="template-card-footer">
          <el-button link type="primary" @click="edit(item, true)">复制为新模板</el-button>
          <div v-if="!item.builtin" class="card-right-actions">
            <el-button link type="primary" @click="edit(item)">编辑</el-button>
            <el-button link type="danger" @click="remove(item)">删除</el-button>
          </div>
          <span v-else class="readonly-hint">内置只读</span>
        </footer>
      </article>
    </div>

    <el-empty
      v-if="!loading && !error && !filteredTemplates.length"
      class="template-empty"
      :description="templates.length ? '没有匹配的巡检模板' : '暂无巡检模板，可新建一套自定义模板'"
    >
      <el-button v-if="templates.length" @click="resetTemplateFilters">清空筛选</el-button>
      <el-button v-else class="asset-primary-action" :icon="Plus" @click="edit()">新建巡检模板</el-button>
    </el-empty>

    <el-dialog
      v-model="visible"
      :title="editingId ? '编辑巡检模板' : '新建巡检模板'"
      width="min(760px, 94vw)"
      :close-on-click-modal="!saving"
      :close-on-press-escape="!saving"
      :show-close="!saving"
      destroy-on-close
    >
      <el-form label-position="top" @submit.prevent="save">
        <el-form-item label="模板名称" required>
          <el-input v-model.trim="form.name" maxlength="120" placeholder="例如：珠海消防站点巡检 / 生产数据库容量巡检" />
        </el-form-item>
        <el-form-item label="用途说明">
          <el-input v-model.trim="form.description" maxlength="500" type="textarea" :rows="2" placeholder="简要说明适用场景、放行策略或交付对象" />
        </el-form-item>
        <el-form-item label="基础检查">
          <el-checkbox-group v-model="form.categories">
            <el-checkbox v-for="item in inspectionCategories" :key="item.value" :value="item.value">{{ item.label }}</el-checkbox>
          </el-checkbox-group>
        </el-form-item>
        <el-form-item v-if="form.categories.includes('network')" label="放行非回环监听端口（可选）">
          <el-select
            v-model="allowedPortsInput"
            multiple
            filterable
            allow-create
            default-first-option
            :reserve-keyword="false"
            placeholder="选择或输入允许内网监听的端口号（如 3306、5432、6379），命中按正常处理"
            style="width: 100%"
          >
            <el-option v-for="option in commonSensitivePorts" :key="option.port" :value="String(option.port)" :label="`${option.port} (${option.label})`" />
          </el-select>
        </el-form-item>
        <el-form-item label="主机告警规则">
          <el-radio-group v-model="form.monitorMode">
            <el-radio-button value="auto">自动纳入本机启用规则</el-radio-button>
            <el-radio-button value="selected">固定选择规则</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item v-if="form.monitorMode === 'auto'" label="排除应用日志规则（可选）">
          <el-select
            v-model="form.excludedAppLogRuleNames"
            multiple
            filterable
            allow-create
            default-first-option
            :reserve-keyword="false"
            placeholder="选择或输入不纳入巡检报告的应用日志规则名称（如 错误日志持续增多）"
            style="width: 100%"
          >
            <el-option v-for="name in commonAppLogRuleNames" :key="name" :value="name" :label="name" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="form.monitorMode === 'selected'" label="选择主机告警规则">
          <el-select
            v-model="form.monitorRuleIds"
            multiple
            filterable
            collapse-tags
            collapse-tags-tooltip
            placeholder="选择进程数量、存活、资源等监控规则"
            :loading="rulesLoading"
            style="width: 100%"
            :disabled="rulesLoading"
            aria-label="已有主机监控规则"
          >
            <el-option v-for="rule in monitorRules" :key="rule.id" :value="rule.id" :label="`${rule.name} · ${rule.target}`" :disabled="!rule.enabled">
              <span>{{ rule.name }} · {{ rule.target }} · {{ rule.threshold }}{{ rule.enabled ? '' : '（已停用）' }}</span>
            </el-option>
            <el-option v-for="id in unavailableRuleIds" :key="id" :value="id" label="已不可用的监控规则，请移除后重选" disabled />
          </el-select>
        </el-form-item>
        <el-alert v-if="rulesError" :title="rulesError" type="error" :closable="false">
          <el-button link type="primary" @click="loadRules">重新加载规则</el-button>
        </el-alert>
        <el-form-item v-if="previewMonitorRules.length" :label="form.monitorMode === 'auto' ? '当前已启用规则预览' : '已选规则预览'">
          <el-table :data="previewMonitorRules" max-height="240" class="asset-list-table">
            <el-table-column prop="name" label="告警规则" min-width="150" />
            <el-table-column prop="target" label="监控对象" min-width="170" />
            <el-table-column label="告警条件" min-width="240">
              <template #default="{ row }">{{ row.condition || row.threshold }}</template>
            </el-table-column>
          </el-table>
        </el-form-item>
        <el-form-item label="默认统计周期">
          <el-select v-model="form.reportWindow">
            <el-option v-for="option in windows" :key="option.value" :value="option.value" :label="option.label" />
          </el-select>
        </el-form-item>
        <el-form-item label="报告附录">
          <el-checkbox-group v-model="form.appendices">
            <el-checkbox value="disk">磁盘</el-checkbox>
            <el-checkbox value="network">端口</el-checkbox>
            <el-checkbox value="process">进程</el-checkbox>
            <el-checkbox value="agent">Agent</el-checkbox>
            <el-checkbox value="monitoring">监测时段明细</el-checkbox>
          </el-checkbox-group>
        </el-form-item>
        <el-collapse>
          <el-collapse-item title="基础检查阈值与采样有效期" name="thresholds">
            <div class="threshold-grid">
              <el-form-item v-for="field in thresholdFields" :key="field.key" :label="field.label">
                <el-input-number
                  v-model="form.thresholds[field.key]"
                  :aria-label="field.label"
                  :min="0.01"
                  :max="field.max"
                  :precision="2"
                  controls-position="right"
                />
              </el-form-item>
            </div>
          </el-collapse-item>
        </el-collapse>
        <el-alert v-if="saveError" :title="saveError" type="error" :closable="false" />
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="visible = false">取消</el-button>
        <el-button type="primary" class="asset-primary-action" :loading="saving" @click="save">保存模板</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import './inspectionWorkspace.css'
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Refresh, Search } from '@element-plus/icons-vue'
import {
  createInspectionTemplate,
  deleteInspectionTemplate,
  getInspectionMonitorRules,
  getInspectionTemplates,
  updateInspectionTemplate,
  type InspectionMonitorRule,
  type InspectionTemplate,
  type InspectionTemplateInput
} from '@/api/hostInspectionWorkflow'
import { categoryText, defaultInspectionThresholds, inspectionCategories, thresholdFields } from './inspectionWorkflowPresentation'
import { formatMetricWindow } from './reportPresentation'

const templates = ref<InspectionTemplate[]>([])
const loading = ref(false)
const error = ref('')
const keyword = ref('')
const scopeFilter = ref<'all' | 'custom' | 'builtin'>('all')
const visible = ref(false)
const saving = ref(false)
const saveError = ref('')
const editingId = ref(0)

const customCount = computed(() => templates.value.filter(t => !t.builtin).length)
const builtinCount = computed(() => templates.value.filter(t => t.builtin).length)
const filteredTemplates = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return templates.value.filter(item => {
    if (scopeFilter.value === 'custom' && item.builtin) return false
    if (scopeFilter.value === 'builtin' && !item.builtin) return false
    if (!q) return true
    return `${item.name} ${item.description || ''}`.toLowerCase().includes(q)
  })
})
const resetTemplateFilters = () => {
  keyword.value = ''
  scopeFilter.value = 'all'
}

const appendixText = (key: string) => {
  const map: Record<string, string> = {
    disk: '磁盘',
    network: '端口',
    process: '进程',
    agent: 'Agent',
    monitoring: '监测明细'
  }
  return map[key] || key
}

const form = reactive<InspectionTemplateInput>({
  name: '',
  description: '',
  categories: [],
  monitorRuleIds: [],
  monitorMode: 'auto',
  reportWindow: '24h',
  appendices: [],
  allowedExposedPorts: [],
  excludedAppLogRuleNames: [],
  thresholds: defaultInspectionThresholds()
})
const allowedPortsInput = ref<string[]>([])
const commonSensitivePorts = [
  { port: 3306, label: 'MySQL' },
  { port: 5432, label: 'PostgreSQL' },
  { port: 6379, label: 'Redis' },
  { port: 9090, label: 'Prometheus' },
  { port: 9200, label: 'Elasticsearch' },
  { port: 9300, label: 'Elasticsearch Transport' },
  { port: 27017, label: 'MongoDB' },
  { port: 5672, label: 'RabbitMQ' },
  { port: 15672, label: 'RabbitMQ 管理端' },
  { port: 8080, label: 'Web 管理端' },
  { port: 3000, label: 'Grafana / Node' },
  { port: 22, label: 'SSH' },
  { port: 3389, label: 'RDP' }
]
const commonAppLogRuleNames = ['错误日志持续增多', '请求超时频繁', '下游连接失败', 'JVM 内存溢出']
const windows = [
  { value: '1h', label: '最近 1 小时' },
  { value: '24h', label: '最近 24 小时' },
  { value: '7d', label: '最近 7 天' },
  { value: '15d', label: '最近 15 天' },
  { value: '30d', label: '最近 30 天' }
]
const monitorRules = ref<InspectionMonitorRule[]>([])
const rulesLoading = ref(false)
const rulesError = ref('')
const previewMonitorRules = computed(() =>
  monitorRules.value.filter(rule => (form.monitorMode === 'auto' ? rule.enabled : form.monitorRuleIds?.includes(rule.id)))
)
const unavailableRuleIds = computed(() =>
  (form.monitorRuleIds || []).filter(id => !monitorRules.value.some(rule => rule.id === id))
)

const loadRules = async () => {
  rulesLoading.value = true
  try {
    const result = await getInspectionMonitorRules()
    monitorRules.value = result.list || []
    rulesError.value = ''
  } catch (cause: any) {
    rulesError.value = cause?.message || '加载主机监控规则失败'
  } finally {
    rulesLoading.value = false
  }
}

let generation = 0
const load = async () => {
  const current = ++generation
  loading.value = true
  try {
    const result = await getInspectionTemplates()
    if (current === generation) {
      templates.value = result.list || []
      error.value = ''
    }
  } catch (cause: any) {
    if (current === generation) error.value = cause?.message || '加载模板失败'
  } finally {
    if (current === generation) loading.value = false
  }
}

const edit = (item?: InspectionTemplate, copy = false) => {
  editingId.value = item && !copy ? item.id : 0
  Object.assign(form, {
    name: item ? `${item.name}${copy ? '（副本）' : ''}` : '',
    description: item?.description || '',
    monitorMode: item?.monitorMode || 'auto',
    reportWindow: item?.reportWindow || '24h',
    appendices: [...(item?.appendices || [])],
    monitorRuleIds: [...(item?.monitorRuleIds || [])],
    allowedExposedPorts: [...(item?.allowedExposedPorts || [])],
    excludedAppLogRuleNames: [...(item?.excludedAppLogRuleNames || [])],
    categories: [...(item?.categories || inspectionCategories.map(category => category.value))],
    thresholds: { ...defaultInspectionThresholds(), ...item?.thresholds },
    version: editingId.value ? item?.version : undefined
  })
  allowedPortsInput.value = (item?.allowedExposedPorts || []).map(port => String(port))
  saveError.value = ''
  visible.value = true
}

const openCreate = () => edit()

const save = async () => {
  if (saving.value) return
  if (!form.name || (form.monitorMode !== 'auto' && !form.categories.length && !form.monitorRuleIds?.length)) {
    saveError.value = '请填写名称，并至少选择一个基础检查或主机监控规则。'
    return
  }
  for (const prefix of ['cpu', 'memory', 'disk', 'inode', 'diskBusy', 'diskAwait']) {
    const suffix = prefix === 'diskAwait' ? 'Ms' : ''
    if (!(form.thresholds[`${prefix}Warning${suffix}`]! < form.thresholds[`${prefix}High${suffix}`]!)) {
      saveError.value = '每项关注阈值必须低于对应的高风险阈值。'
      return
    }
  }
  if (thresholdFields.some(field => !Number.isFinite(form.thresholds[field.key]) || form.thresholds[field.key]! <= 0)) {
    saveError.value = '请填写有效的阈值和有效期。'
    return
  }
  const parsedPorts: number[] = []
  for (const raw of allowedPortsInput.value) {
    const trimmed = String(raw).trim()
    if (!trimmed) continue
    if (!/^\d+$/.test(trimmed)) {
      saveError.value = `放行端口“${trimmed}”必须是 1-65535 的整数。`
      return
    }
    const num = Number(trimmed)
    if (!Number.isInteger(num) || num < 1 || num > 65535) {
      saveError.value = `放行端口“${trimmed}”超出有效范围（1-65535）。`
      return
    }
    if (!parsedPorts.includes(num)) parsedPorts.push(num)
  }
  parsedPorts.sort((a, b) => a - b)
  const excludedRules = Array.from(new Set((form.excludedAppLogRuleNames || []).map(v => String(v).trim()).filter(Boolean)))
  saving.value = true
  try {
    const payload = {
      ...form,
      monitorRuleIds: form.monitorMode === 'auto' ? [] : [...(form.monitorRuleIds || [])],
      appendices: [...(form.appendices || [])],
      allowedExposedPorts: parsedPorts,
      excludedAppLogRuleNames: form.monitorMode === 'auto' ? excludedRules : [],
      categories: [...form.categories],
      thresholds: { ...form.thresholds }
    }
    if (editingId.value) await updateInspectionTemplate(editingId.value, payload)
    else await createInspectionTemplate(payload)
    visible.value = false
    ElMessage.success('巡检模板已保存')
    await load()
  } catch (cause: any) {
    saveError.value = cause?.message || '保存失败，请重试'
  } finally {
    saving.value = false
  }
}

const remove = async (item: InspectionTemplate) => {
  try {
    await ElMessageBox.confirm(`确定删除模板「${item.name}」吗？历史巡检报告仍保留执行时的模板快照。`, '删除巡检模板', {
      type: 'warning',
      confirmButtonText: '确认删除',
      cancelButtonText: '取消'
    })
  } catch {
    return
  }
  try {
    await deleteInspectionTemplate(item.id)
    ElMessage.success('巡检模板已删除')
    await load()
  } catch (cause: any) {
    ElMessage.error(cause?.message || '删除失败')
  }
}

defineExpose({ openCreate, refresh: load })

onMounted(() => { void load(); void loadRules() })
onBeforeUnmount(() => { generation++ })
</script>

<style scoped>
.template-manager {
  min-width: 0;
}

.template-alert {
  margin: 12px 16px 0;
}

.template-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr));
  gap: 14px;
  padding: 16px;
}

.template-card {
  display: flex;
  flex-direction: column;
  padding: 18px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  background: #fff;
  transition: border-color 0.16s ease, box-shadow 0.16s ease;
}

.template-card:hover {
  border-color: #cbd5e1;
  box-shadow: 0 4px 14px rgb(15 23 42 / 5%);
}

.template-card.is-custom {
  border-top: 2px solid #d4af37;
}

.template-card-header {
  margin-bottom: 8px;
}

.template-title-wrap {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.template-title-wrap h3 {
  margin: 0;
  color: #111827;
  font-size: 15.5px;
  font-weight: 600;
  line-height: 1.4;
}

.template-badges {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.template-ver-pill,
.template-window-pill {
  display: inline-flex;
  align-items: center;
  height: 20px;
  padding: 0 7px;
  border-radius: 4px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  color: #475569;
  font-size: 11.5px;
}

.template-desc {
  margin: 0 0 14px;
  color: #64748b;
  font-size: 13px;
  line-height: 1.55;
}

.template-specs {
  display: flex;
  flex-direction: column;
  gap: 9px;
  padding: 12px;
  border-radius: 8px;
  background: #f8fafc;
  margin-bottom: 14px;
}

.spec-row {
  display: flex;
  align-items: baseline;
  gap: 10px;
  font-size: 12.5px;
  line-height: 1.5;
}

.spec-label {
  flex: none;
  width: 56px;
  color: #64748b;
}

.spec-value {
  color: #1e293b;
  min-width: 0;
  overflow-wrap: anywhere;
}

.spec-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.category-chip {
  display: inline-flex;
  align-items: center;
  height: 21px;
  padding: 0 8px;
  border-radius: 4px;
  background: #fff;
  border: 1px solid #e2e8f0;
  color: #334155;
  font-size: 12px;
}

.template-card-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: auto;
  padding-top: 12px;
  border-top: 1px dashed var(--el-border-color-lighter);
}

.card-right-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.template-card-footer :deep(.el-button + .el-button) {
  margin-left: 0;
}

.readonly-hint {
  color: #94a3b8;
  font-size: 12px;
}

.template-empty {
  padding: 40px 16px;
}

.threshold-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 20px;
}

.threshold-grid .el-input-number {
  width: 100%;
}

.el-alert {
  margin: 12px 0;
}

@media (max-width: 520px) {
  .threshold-grid {
    grid-template-columns: 1fr;
  }
}
</style>
