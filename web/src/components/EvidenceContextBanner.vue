<template>
  <aside v-if="context && route.path !== '/kubernetes/applications'" class="evidence-context-banner" aria-label="故障上下文">
    <div><strong>故障上下文已保留</strong><p>{{ evidenceTime(context.window.from) }} — {{ evidenceTime(context.window.to) }}</p><p>本页数据仍按自身筛选条件展示，请核对来源页面的实际时间范围。</p></div>
    <el-button @click="router.push({ path: '/kubernetes/applications', query: { applicationId: context.applicationId, contextId: context.contextId, evidenceApplicationId: context.applicationId, evidenceFrom: context.window.from, evidenceTo: context.window.to } })">返回应用时间线</el-button>
  </aside>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { evidenceTime, readEvidenceContext } from '@/views/kubernetes/applicationModel'
const route = useRoute(), router = useRouter()
const context = computed(() => readEvidenceContext(route.query))
</script>
<style scoped>
.evidence-context-banner { display:flex;align-items:center;justify-content:space-between;gap:16px;padding:14px 18px;margin-bottom:16px;background:#fff8e7;border:1px solid #e8d5a4;border-radius:8px;color:#473b20;overflow-wrap:anywhere; }
p { margin:4px 0 0;font-size:13px; } @media(max-width:600px) { .evidence-context-banner { align-items:stretch;flex-direction:column; } }
</style>
