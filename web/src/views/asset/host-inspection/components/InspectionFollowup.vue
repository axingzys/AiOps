<template>
  <div class="followup">
    <span>{{ link.issueId ? '本次为问题复检' : '本次为失败主机重试' }}</span>
    <el-button v-if="link.issueId" link type="primary" @click="visible = true">查看关联问题</el-button>
    <el-button v-if="link.sourceReportId" link type="primary" @click="router.push(`/asset/host-inspections/tasks/report/${link.sourceReportId}`)">查看原报告</el-button>
    <el-button v-if="link.sourceBatchId" link type="primary" @click="router.push(`/asset/host-inspections/tasks/batch/${link.sourceBatchId}`)">查看原批量任务</el-button>
    <IssueDetailDrawer v-model="visible" :issue-id="link.issueId" />
  </div>
</template>
<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import IssueDetailDrawer from '../IssueDetailDrawer.vue'
const props = defineProps<{ link: { id: number; issueId?: number; sourceReportId?: number; sourceBatchId?: number } }>()
const router = useRouter()
const visible = ref(false)
watch(() => props.link.id, () => { visible.value = false })
</script>
<style scoped>
.followup { display: flex; flex-wrap: wrap; gap: 8px 16px; align-items: center; padding: 12px 16px; margin: 16px 0; background: var(--el-fill-color-light); border-radius: 6px; font-size: 13px; }.el-button { margin: 0; }
</style>
