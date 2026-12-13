<template>
  <el-drawer :model-value="modelValue" title="巡检问题" size="min(640px, 96vw)" :close-on-click-modal="!saving" :close-on-press-escape="!saving" :show-close="!saving" @close="emit('update:modelValue', false)">
    <div v-loading="loading">
      <el-alert v-if="error" :title="error" type="error" :closable="false"><el-button link @click="refresh">重新加载</el-button></el-alert>
      <template v-if="data?.issue">
        <div class="issue-heading"><FindingSeverityTag :severity="data.issue.severity" /><el-tag>{{ issueStatusText[data.issue.status] || data.issue.status }}</el-tag><el-button link @click="refresh">刷新</el-button></div>
        <h3>{{ data.issue.title }}</h3>
        <p>{{ data.issue.hostName }} · {{ data.issue.hostIp }}</p>
        <dl><div><dt>检查资源</dt><dd>{{ data.issue.resourceKey || '主机' }}</dd></div><div><dt>负责人</dt><dd>{{ data.issue.assigneeName || '尚未认领' }}</dd></div><div><dt>首次发现</dt><dd>{{ inspectionTime(data.issue.firstSeenAt) }}</dd></div><div><dt>最近发现</dt><dd>{{ inspectionTime(data.issue.lastSeenAt) }}</dd></div><div v-if="data.issue.resolvedAt"><dt>恢复时间</dt><dd>{{ inspectionTime(data.issue.resolvedAt) }}</dd></div><div v-if="data.issue.ignoreReason"><dt>忽略原因</dt><dd>{{ data.issue.ignoreReason }}</dd></div></dl>
        <el-alert title="处理后发起复检。对应检查明确通过后，问题才会自动标记为恢复。" type="info" :closable="false" />
        <div class="issue-actions"><el-button v-if="data.issue.status === 'open' || data.issue.status === 'acknowledged'" :disabled="saving || rechecking" @click="act('claim')">认领处理</el-button><el-button type="primary" :loading="rechecking" :disabled="saving || rechecking" @click="recheck">发起复检</el-button><el-button link type="primary" @click="openReport(data.issue.lastReportId)">最近发现报告</el-button></div>
        <el-input v-model="note" type="textarea" :rows="3" maxlength="1000" show-word-limit aria-label="处理记录或原因" placeholder="记录处理进展，或填写忽略 / 重新打开的原因" :disabled="saving || rechecking" />
        <div class="issue-actions"><el-button :disabled="!note.trim() || saving || rechecking" @click="act('comment')">添加记录</el-button><el-button v-if="['open', 'acknowledged'].includes(data.issue.status)" :disabled="!note.trim() || saving || rechecking" @click="act('ignore')">忽略并记录原因</el-button><el-button v-if="['resolved', 'ignored'].includes(data.issue.status)" :disabled="!note.trim() || saving || rechecking" @click="act('reopen')">重新打开</el-button></div>
        <el-alert v-if="actionError" :title="actionError" type="error" :closable="false" />
        <el-tabs>
          <el-tab-pane label="处理记录"><el-empty v-if="!data.events?.length" description="暂无处理记录" :image-size="60" /><el-timeline v-else><el-timeline-item v-for="event in data.events" :key="event.id" :timestamp="inspectionTime(event.createdAt)"><strong>{{ eventText[event.action] || event.action }} · {{ event.actorName || '系统' }}</strong><p v-if="event.note">{{ event.note }}</p><span v-if="event.toStatus">{{ issueStatusText[event.toStatus] || event.toStatus }}</span><el-button v-if="event.reportId" link type="primary" @click="openReport(event.reportId)">关联报告</el-button></el-timeline-item></el-timeline><p class="hint">展示最近 100 条记录。</p></el-tab-pane>
          <el-tab-pane label="巡检验证"><article v-for="item in data.occurrences" :key="item.reportId" class="occurrence"><div><el-tag size="small" :type="item.status === 'passed' ? 'success' : 'info'">{{ checkStatusText[item.status] || item.status }}</el-tag><span>{{ inspectionTime(item.observedAt) }}</span><el-button link type="primary" @click="openReport(item.reportId)">查看报告</el-button></div><p>{{ item.reason || (item.trustworthy ? '已记录本次检查结果' : '数据不足，暂不能确认恢复') }}</p></article><el-empty v-if="!data.occurrences?.length" description="暂无验证记录" :image-size="60" /></el-tab-pane>
        </el-tabs>
      </template>
    </div>
  </el-drawer>
</template>
<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { actOnInspectionIssue, getInspectionIssue, recheckInspectionIssue } from '@/api/hostInspectionWorkflow'
import { createIdempotencyKey } from '@/utils/idempotency'
import { useInspectionDetail } from './useInspectionDetail'
import { checkStatusText, issueStatusText, inspectionTime } from './inspectionWorkflowPresentation'
import FindingSeverityTag from './components/FindingSeverityTag.vue'
const props = defineProps<{ modelValue: boolean; issueId?: number }>()
const emit = defineEmits<{ (e: 'update:modelValue', value: boolean): void; (e: 'changed'): void }>()
const router = useRouter()
const { data, loading, error, refresh } = useInspectionDetail({ id: () => props.issueId, enabled: () => props.modelValue, fetch: getInspectionIssue, status: () => 'success', errorMessage: '加载问题失败' })
const note = ref('')
const saving = ref(false)
const rechecking = ref(false)
const actionError = ref('')
const eventText: Record<string, string> = { detected: '发现问题', created: '发现问题', claim: '认领处理', comment: '处理记录', ignore: '忽略', reopen: '重新打开', reopened: '再次发现异常', resolved: '复检恢复', recheck: '发起复检', observed: '巡检更新' }
const act = async (action: 'claim' | 'comment' | 'ignore' | 'reopen') => {
  if (!data.value?.issue || saving.value || rechecking.value) return
  if (action !== 'claim' && !note.value.trim()) return
  saving.value = true
  actionError.value = ''
  try { await actOnInspectionIssue(data.value.issue.id, { action, note: note.value.trim(), version: data.value.issue.version }); note.value = ''; await refresh(); emit('changed'); ElMessage.success('处理记录已保存') }
  catch (cause: any) { actionError.value = cause?.message || '操作失败，请刷新后重试'; await refresh() }
  finally { saving.value = false }
}
const openReport = (id: number) => { if (id) { emit('update:modelValue', false); void router.push(`/asset/host-inspections/tasks/report/${id}`) } }
const recheck = async () => {
  if (!data.value?.issue || saving.value || rechecking.value) return
  rechecking.value = true
  actionError.value = ''
  try { const result = await recheckInspectionIssue(data.value.issue.id, createIdempotencyKey('inspection-recheck')); ElMessage.success('复检任务已创建'); openReport(result.reportId) }
  catch (cause: any) { actionError.value = cause?.message || '创建复检失败' }
  finally { rechecking.value = false }
}
watch(() => [props.issueId, props.modelValue], () => { note.value = ''; actionError.value = '' })
</script>
<style scoped>
.issue-heading, .issue-actions, .occurrence > div { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }.issue-actions { margin: 16px 0; }.issue-actions .el-button { margin: 0; } h3 { line-height: 1.6; margin-bottom: 8px; }
p, .hint { color: var(--el-text-color-secondary); font-size: 13px; line-height: 1.6; white-space: pre-wrap; overflow-wrap: anywhere; } dl { font-size: 13px; margin: 20px 0; } dl > div { display: flex; gap: 12px; margin: 10px 0; } dt { flex: 0 0 66px; color: var(--el-text-color-secondary); } dd { margin: 0; overflow-wrap: anywhere; }.el-tabs { margin-top: 24px; }.el-timeline { padding-left: 12px; }.occurrence { border-bottom: 1px solid var(--el-border-color-lighter); padding: 14px 0; }.occurrence span { font-size: 12px; }
</style>
