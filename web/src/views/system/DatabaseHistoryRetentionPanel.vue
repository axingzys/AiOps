<template>
 <section class="history-panel">
  <header><h3>数据库历史留存</h3><el-button @click="loadSettings" :loading="loading">刷新策略</el-button></header>
  <p>最新完整容量批次、最新复制检查、未恢复异常及引用证据受保护。保存策略和预览不会执行删除。</p>
  <el-alert v-if="error" :title="error" type="error" :closable="false" />
  <template v-if="settings">
   <p>删除执行{{ settings.deletionExecutionEnabled ? '已开启，自动任务仍按各项计划执行' : '已暂停' }}。容量清理{{ (settings.capacityDeletionEnabled ?? settings.deletionExecutionEnabled) ? '已授权' : '未授权' }}，复制清理{{ (settings.replicaDeletionEnabled ?? settings.deletionExecutionEnabled) ? '已授权' : '未授权' }}。</p>
   <div class="auto-switches"><label>容量历史自动清理 <el-switch v-model="settings.policy.capacityAutoCleanup" :disabled="!canSave" /></label><label>复制历史自动清理 <el-switch v-model="settings.policy.replicaAutoCleanup" :disabled="!canSave" /></label></div>
   <p>自动任务每 30 分钟检查一次，单次最多运行 3 分钟。分项开关与对应类别的删除授权同时开启后才会按策略删除；当前保存不会立即运行清理。</p>
   <el-form label-width="175px" class="policy-form" :disabled="!canSave"><el-form-item v-for="f in fields" :key="f.key" :label="f.label"><el-input-number v-model="settings.policy[f.key]" :min="f.min" :max="f.max" /><span class="unit">{{ f.unit }}</span></el-form-item></el-form>
   <p>先计算全部表容量，再保存最多 {{ settings.tableDetailLimit }} 张 Top 表明细；按实例和目标数据库分别保护最新成功批次。</p>
   <div class="actions"><el-button v-if="canSave" type="primary" @click="saveSettings" :loading="saving">保存留存策略</el-button><el-button @click="previewHistory" :loading="previewing">预览数据库历史清理</el-button></div>
  </template>
  <el-alert v-if="previewError" :title="previewError" type="error" :closable="false" />
  <template v-if="preview"><p>待清理 {{ number.format(preview.totalRows) }} 行，未执行删除。预览时间：{{ formatTime(preview.generatedAt) }}</p>
   <el-table :data="preview.buckets" row-key="kind"><el-table-column label="数据类别" min-width="180"><template #default="{row}">{{ labels[row.kind] }}</template></el-table-column><el-table-column label="保留天数" prop="days" width="100" /><el-table-column label="截止时间" min-width="175"><template #default="{row}">{{ formatTime(row.cutoff) }}</template></el-table-column><el-table-column label="待清理行数" align="right" min-width="110"><template #default="{row}">{{ number.format(row.rows) }}</template></el-table-column><el-table-column label="到期但受保护" align="right" min-width="125"><template #default="{row}">{{ number.format(row.protectedRows) }}</template></el-table-column></el-table>
  </template>
 </section>
 <section class="history-panel"><header><h3>旧表与历史噪声预览</h3><el-button @click="previewLogs" :loading="logsLoading">核对历史候选</el-button></header>
  <p>核对旧表覆盖、明确成功的机器传输及旧版泛化事件。候选不与到期行数叠加；泛化事件还需复核。</p>
  <el-alert v-if="logsError" :title="logsError" type="error" :closable="false" />
  <el-table v-if="logs" :data="logs.buckets" row-key="kind"><el-table-column label="数据类别" min-width="185"><template #default="{row}">{{ labels[row.kind] }}</template></el-table-column><el-table-column label="候选行数" align="right" min-width="110"><template #default="{row}">{{ row.complete && row.rows != null ? number.format(row.rows) : '未完成' }}</template></el-table-column><el-table-column label="状态" width="100"><template #default="{row}"><el-tag :type="!row.complete || row.reviewRequired ? 'warning' : 'info'">{{ !row.complete ? '待重试' : row.reviewRequired ? '待复核' : '仅预览' }}</el-tag></template></el-table-column><el-table-column label="核对说明" min-width="320"><template #default="{row}">{{ row.note }}<div v-if="row.kind === 'legacy_covered' && row.complete && row.protectedRows != null">旧表 {{ number.format(row.storedRows || 0) }} 行，{{ number.format(row.protectedRows) }} 行未确认覆盖并保留。</div></template></el-table-column></el-table>
 </section>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { usePermissionStore } from '@/stores/permission'
import { getDatabaseHistorySettings,saveDatabaseHistorySettings,getDatabaseHistoryPreview,getHistoricalLogPreview,type DatabaseHistorySettings,type DatabaseHistoryPreview,type HistoricalLogPreview } from '@/api/system'
const permissionStore = usePermissionStore()
const canSave = computed(() => permissionStore.has('platform:administer'))
const settings=ref<DatabaseHistorySettings>(),preview=ref<DatabaseHistoryPreview>(),logs=ref<HistoricalLogPreview>()
const loading=ref(false),saving=ref(false),previewing=ref(false),logsLoading=ref(false),error=ref(''),previewError=ref(''),logsError=ref('')
const number=new Intl.NumberFormat('zh-CN'),formatTime=(v:string)=>new Date(v).toLocaleString('zh-CN',{hour12:false})
const message=(e:unknown,fallback:string)=>e instanceof Error?e.message:fallback
const fields=[{key:'capacityTrendDays',label:'实例容量趋势',min:1,max:3650,unit:'天'},{key:'capacityDetailDays',label:'表与 Schema 明细',min:1,max:3650,unit:'天'},{key:'replicaRoutineDays',label:'正常自动复制检查',min:1,max:3650,unit:'天'},{key:'replicaLegacyDays',label:'已识别的旧健康样本',min:1,max:3650,unit:'天'},{key:'replicaEventDays',label:'已恢复的异常与状态变化',min:1,max:3650,unit:'天'},{key:'batchSize',label:'清理单批上限',min:100,max:5000,unit:'行'},{key:'maxBatches',label:'单轮批次数上限',min:1,max:100,unit:'批'}] as const
const labels:Record<string,string>={application_checks:'应用日志旧检查流水（7天）',capacity_trend:'实例容量趋势',capacity_detail:'表与 Schema 明细',replica_routine:'正常自动复制检查',replica_events:'已恢复的异常与状态变化',replica_legacy_healthy:'已识别的旧健康样本',legacy_covered:'已被事实表覆盖的旧记录',audit_transport:'明确成功的机器传输历史',security_generic:'旧版泛化安全事件'}
const loadSettings=async()=>{loading.value=true;error.value='';try{settings.value=await getDatabaseHistorySettings()}catch(e){error.value=message(e,'读取策略失败')}finally{loading.value=false}}
const saveSettings=async()=>{if(!settings.value || !canSave.value)return;saving.value=true;error.value='';try{settings.value=await saveDatabaseHistorySettings(settings.value.policy);preview.value=undefined;ElMessage.success('策略已保存，未执行删除')}catch(e){error.value=message(e,'保存策略失败')}finally{saving.value=false}}
const previewHistory=async()=>{previewing.value=true;previewError.value='';preview.value=undefined;try{preview.value=await getDatabaseHistoryPreview()}catch(e){previewError.value=message(e,'历史预览未完成，没有执行删除')}finally{previewing.value=false}}
const previewLogs=async()=>{logsLoading.value=true;logsError.value='';logs.value=undefined;try{logs.value=await getHistoricalLogPreview()}catch(e){logsError.value=message(e,'日志预览未完成，没有执行删除')}finally{logsLoading.value=false}}
onMounted(loadSettings)
</script>
<style scoped>
.auto-switches{display:flex;gap:28px;flex-wrap:wrap}.auto-switches label{display:flex;align-items:center;gap:12px}.history-panel{border:1px solid var(--el-border-color-light);border-radius:8px;margin-top:20px;padding:18px;background:var(--el-bg-color)}header,.actions{display:flex;align-items:center;justify-content:space-between;gap:12px}h3{margin:0}p{font-size:13px;color:var(--el-text-color-secondary);line-height:1.7}.policy-form{display:grid;grid-template-columns:repeat(auto-fit,minmax(350px,1fr));gap:0 20px;margin-top:16px}.unit{margin-left:8px}.actions{justify-content:flex-start;margin:14px 0}.el-alert{margin:12px 0}
</style>
