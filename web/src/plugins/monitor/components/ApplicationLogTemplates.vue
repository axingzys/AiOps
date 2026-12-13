<template>
  <el-drawer v-model="visible" title="日志规则模板" size="min(1060px, 100vw)" append-to-body class="application-log-template-drawer" :close-on-click-modal="!saving">
    <el-alert v-if="error" :title="error" type="error" :closable="false" class="template-error" />
    <div class="template-toolbar"><el-select v-model="selectedId" placeholder="选择规则模板" @change="loadSelected"><el-option v-for="t in templates" :key="t.id" :label="`${t.name}${t.ownerId === 0 ? ' · 内置' : ''}`" :value="t.id!" /></el-select><el-button @click="newTemplate">新增模板</el-button><el-button :disabled="!form.rules.length" @click="copyTemplate">复制模板</el-button></div>
    <el-form label-position="top" class="template-form" :disabled="builtin">
      <div class="template-grid"><el-form-item label="模板名称" required><el-input v-model="form.name" maxlength="120" /></el-form-item><el-form-item label="日志类型"><el-select v-model="form.profile" :disabled="!!form.id"><el-option label="Java 微服务" value="java" /><el-option label="Nginx" value="nginx" /><el-option label="逐行日志" value="generic" /></el-select></el-form-item></div>
      <div class="template-section-heading"><strong>告警规则</strong><el-button :disabled="form.rules.length >= 12" @click="addRule">添加规则</el-button></div>
      <el-collapse v-model="openedRules"><el-collapse-item v-for="(item, index) in form.rules" :key="item.key" :name="item.key"><template #title><div class="rule-title"><span>{{ item.rule.name || `规则 ${index + 1}` }}</span><span>{{ item.rule.windowSeconds }} 秒内 ≥ {{ item.rule.threshold }} 次</span></div></template>
        <div class="template-grid"><el-form-item label="规则名称"><el-input v-model="item.rule.name" /></el-form-item><el-form-item label="日志级别"><el-select v-model="item.rule.level" clearable placeholder="全部级别"><el-option v-for="level in ['ERROR', 'WARN', 'INFO', 'DEBUG']" :key="level" :value="level" :label="level" /></el-select></el-form-item></div>
        <div class="template-grid"><el-form-item label="匹配内容"><el-input v-model="item.rule.pattern" maxlength="500" /></el-form-item><el-form-item label="排除内容"><el-input v-model="item.rule.exclude" maxlength="500" /></el-form-item></div>
        <div class="template-grid template-grid-four"><el-form-item label="统计窗口（秒）"><el-input-number v-model="item.rule.windowSeconds" :min="60" :max="3600" :step="60" /></el-form-item><el-form-item label="触发次数"><el-input-number v-model="item.rule.threshold" :min="1" :max="1000000" @change="() => item.rule.recoverThreshold = Math.min(item.rule.recoverThreshold, item.rule.threshold - 1)" /></el-form-item><el-form-item label="连续触发轮数"><el-input-number v-model="item.rule.triggerCount" :min="1" :max="20" /></el-form-item><el-form-item label="告警级别"><el-select v-model="item.rule.severity"><el-option label="警告" value="warning" /><el-option label="严重" value="critical" /></el-select></el-form-item></div>
        <div class="template-switches"><el-checkbox v-model="item.rule.regex">正则匹配</el-checkbox><el-checkbox v-model="item.rule.manualRecovery">手动恢复</el-checkbox><el-checkbox v-model="item.rule.enabled">启用规则</el-checkbox></div>
        <div class="template-grid template-grid-four"><el-form-item v-if="!item.rule.manualRecovery" label="恢复次数上限"><el-input-number v-model="item.rule.recoverThreshold" :min="0" :max="item.rule.threshold - 1" /></el-form-item><el-form-item v-if="!item.rule.manualRecovery" label="连续恢复轮数"><el-input-number v-model="item.rule.recoverCount" :min="1" :max="20" /></el-form-item><el-form-item label="重复通知间隔（秒）"><el-input-number v-model="item.rule.repeatSeconds" :min="60" :max="86400" /></el-form-item></div>
        <el-button link type="danger" @click="form.rules.splice(index, 1)">删除此规则</el-button>
      </el-collapse-item></el-collapse>
    </el-form>
    <template #footer><el-button @click="visible = false">关闭</el-button><el-button :disabled="!form.id" @click="openSync">同步到应用</el-button><el-button type="primary" :loading="saving" :disabled="builtin" @click="save">保存模板</el-button></template>
  </el-drawer>
  <el-dialog v-model="syncVisible" title="同步规则模板" width="min(760px, 96vw)" class="application-log-template-drawer" :close-on-click-modal="!syncing">
    <p class="sync-name">{{ templates.find(t => t.id === form.id)?.name }}</p>
    <el-table :data="eligibleSources" max-height="350" @selection-change="rows => syncSources = rows.map(row => row.source.id)" empty-text="没有可同步的日志源"><el-table-column type="selection" width="44" /><el-table-column prop="source.application" label="应用" min-width="220" /><el-table-column prop="hostIp" label="作用主机" min-width="140" /><el-table-column prop="ruleCount" label="启用规则" width="90" /></el-table>
    <el-form label-position="top" class="sync-channels"><el-form-item label="新增规则通知通道"><el-select v-model="channelIds" multiple clearable placeholder="选择已有告警通道"><el-option v-for="c in channels" :key="c.id" :value="c.id" :label="c.name" /></el-select></el-form-item></el-form>
    <el-alert v-if="syncError" :title="syncError" type="error" :closable="false" />
    <el-table v-if="syncResults.length" :data="syncResults"><el-table-column prop="application" label="应用" /><el-table-column prop="message" label="同步结果" /></el-table>
    <template #footer><el-button :disabled="syncing" @click="syncVisible = false">关闭</el-button><el-button type="primary" :loading="syncing" :disabled="!syncSources.length" @click="sync">同步所选应用</el-button></template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getApplicationLogTemplates, saveApplicationLogTemplate, syncApplicationLogTemplate } from '@/api/applicationLogs'
import type { ApplicationLogBulkResult, ApplicationLogItem, ApplicationLogRule, ApplicationLogTemplate } from '@/api/applicationLogs'
const props = defineProps<{ sources: ApplicationLogItem[]; channels: { id: number; name: string }[] }>()
const emit = defineEmits<{ completed: [] }>()
const visible = ref(false), saving = ref(false), error = ref(''), templates = ref<ApplicationLogTemplate[]>([]), selectedId = ref<number>(), openedRules = ref<string[]>([])
const form = reactive<ApplicationLogTemplate>({ name: '', profile: 'java', rules: [], revision: 0 })
const builtin = computed(() => !!form.id && form.ownerId === 0)
const syncVisible = ref(false), syncing = ref(false), syncError = ref(''), syncSources = ref<number[]>([]), channelIds = ref<number[]>([]), syncResults = ref<ApplicationLogBulkResult[]>([])
const eligibleSources = computed(() => props.sources.filter(s => s.canEdit && (form.profile === 'java' ? s.source.format !== 'line' : s.source.format === 'line')))
const errorText = (e: any) => e?.response?.data?.message || e?.message || '操作失败，请重试'
async function open() { visible.value = true; error.value = ''; try { templates.value = (await getApplicationLogTemplates()).list; selectedId.value = templates.value[0]?.id; loadSelected() } catch (e) { error.value = errorText(e) } }
function setForm(value: ApplicationLogTemplate) { Object.keys(form).forEach(k => delete (form as any)[k]); Object.assign(form, JSON.parse(JSON.stringify(value))); openedRules.value = [] }
function loadSelected() { const t = templates.value.find(t => t.id === selectedId.value); if (t) setForm(t) }
function copyTemplate() { setForm({ ...form, id: undefined, ownerId: undefined, name: `${form.name} · 自定义`, revision: 0 }); selectedId.value = undefined }
function newTemplate() { setForm({ name: '', profile: 'java', rules: [], revision: 0 }); selectedId.value = undefined; addRule() }
function addRule() { const key = `rule-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`; const rule: ApplicationLogRule = { name: '', level: 'ERROR', pattern: '', regex: false, exclude: '', windowSeconds: 300, threshold: 20, triggerCount: 1, recoverThreshold: 0, recoverCount: 2, severity: 'warning', channelIds: [], repeatSeconds: 600, manualRecovery: false, enabled: true, revision: 0 }; form.rules.push({ key, rule }); openedRules.value.push(key) }
async function save() { saving.value = true; error.value = ''; try { const t = await saveApplicationLogTemplate(form); templates.value = (await getApplicationLogTemplates()).list; selectedId.value = t.id; setForm(t); ElMessage.success('模板已保存') } catch (e) { error.value = errorText(e) } finally { saving.value = false } }
function openSync() { if (!form.id) return; syncSources.value = []; syncResults.value = []; syncError.value = ''; channelIds.value = []; syncVisible.value = true }
async function sync() {
  if (!form.id || !syncSources.value.length) return
  try { await ElMessageBox.confirm(`将已保存的模板同步到 ${syncSources.value.length} 个应用？模板关联规则将更新，已变更规则的当前告警将关闭。`, '同步规则模板', { confirmButtonText: '同步', cancelButtonText: '取消' }) } catch { return }
  syncing.value = true; syncError.value = ''
  try { syncResults.value = (await syncApplicationLogTemplate(form.id, syncSources.value, channelIds.value)).list; emit('completed') } catch (e) { syncError.value = errorText(e) } finally { syncing.value = false }
}
defineExpose({ open })
</script>

<style>
.application-log-template-drawer{--el-color-primary:#2563eb;--el-color-primary-light-9:#eff6ff;color:#26364a}.application-log-template-drawer .el-button--primary{background:#2563eb!important;border-color:#2563eb!important}.application-log-template-drawer .el-select,.application-log-template-drawer .el-input-number{width:100%}.application-log-template-drawer .template-error{margin-bottom:20px}.application-log-template-drawer .template-toolbar{display:flex;align-items:center;gap:12px;margin-bottom:28px}.application-log-template-drawer .template-toolbar .el-select{flex:1;max-width:460px}.application-log-template-drawer .template-grid{display:grid;grid-template-columns:1fr 1fr;gap:0 20px}.application-log-template-drawer .template-grid-four{grid-template-columns:repeat(4,minmax(0,1fr))}.application-log-template-drawer .template-section-heading{display:flex;justify-content:space-between;align-items:center;margin:10px 0 16px}.application-log-template-drawer .template-section-heading strong{font-size:16px}.application-log-template-drawer .rule-title{display:flex;gap:24px;justify-content:space-between;flex:1;padding-right:16px}.application-log-template-drawer .rule-title span:last-child{color:#64748b;font-weight:400}.application-log-template-drawer .el-collapse-item__header{font-size:14px;font-weight:500}.application-log-template-drawer .el-collapse-item__content{padding:20px 4px}.application-log-template-drawer .template-switches{display:flex;gap:24px;margin-bottom:20px}.application-log-template-drawer .sync-channels{margin:24px 0 0}.application-log-template-drawer .sync-name{font-weight:600;margin:0 0 18px}@media(max-width:750px){.application-log-template-drawer .template-grid-four{grid-template-columns:1fr 1fr}.application-log-template-drawer .rule-title{gap:8px}.application-log-template-drawer .template-toolbar{flex-wrap:wrap}}@media(max-width:500px){.application-log-template-drawer .template-grid{grid-template-columns:1fr}.application-log-template-drawer .template-switches{gap:10px;flex-wrap:wrap}}
</style>
