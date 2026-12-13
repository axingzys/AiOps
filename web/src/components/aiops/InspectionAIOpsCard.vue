<template>
  <section class="inspection-aiops-card">
    <div class="card-head">
      <div class="head-left">
        <span class="ai-pill">
          <el-icon><MagicStick /></el-icon>
          <span>AI 巡检风险聚类与整改综述</span>
        </span>
        <span v-if="latest?.model" class="meta-note">
          {{ latest.provider }} / {{ latest.model }}
        </span>
      </div>
      <div class="head-actions">
        <el-button
          size="small"
          class="black-btn"
          :loading="generating"
          @click="handleGenerate(true)"
        >
          {{ latest?.result ? '重新生成综述' : '生成 AI 综合评估' }}
        </el-button>
        <el-button size="small" @click="openFullDrawer">
          打开五层证据抽屉
        </el-button>
      </div>
    </div>

    <div v-if="latest?.result" class="card-body">
      <p class="verdict-line">{{ latest.result.verdict }}</p>
      <div v-if="latest.result.hypotheses?.length" class="risk-items">
        <div v-for="(item, idx) in latest.result.hypotheses.slice(0, 3)" :key="idx" class="risk-row">
          <span class="risk-idx">{{ idx + 1 }}</span>
          <div class="risk-text">
            <strong>{{ item.title }}</strong>
            <div v-if="item.verificationStep" class="risk-sub">建议动作：{{ item.verificationStep }}</div>
          </div>
        </div>
      </div>
    </div>

    <div v-else-if="!generating" class="card-empty">
      点击右上角「生成 AI 综合评估」，自动聚类本次巡检高风险项、对比历史变化并输出优先消缺建议。
    </div>
  </section>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { getActivePinia } from 'pinia'
import { MagicStick } from '@element-plus/icons-vue'
import {
  getLatestAIOpsForTarget,
  runAIOpsDiagnosisSync,
  type DiagnosisResponse,
} from '@/api/aiops'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'

const props = defineProps<{
  inspectionId: number
  isBatch?: boolean
}>()

const latest = ref<DiagnosisResponse | null>(null)
const generating = ref(false)

function buildTargetKey() {
  return `inspect:${props.isBatch ? 'batch' : 'single'}:${props.inspectionId}`
}

async function loadExisting() {
  if (!props.inspectionId || !getActivePinia()) return
  latest.value = null
  try {
    const res = await getLatestAIOpsForTarget(buildTargetKey())
    if (res?.result) {
      latest.value = res
    }
  } catch {
    /* ignore */
  }
}

async function handleGenerate(forceRefresh = false) {
  if (!props.inspectionId) return
  generating.value = true
  try {
    const res = await runAIOpsDiagnosisSync({
      scenario: 'inspection_summary',
      inspectionId: props.inspectionId,
      isBatchInspect: Boolean(props.isBatch),
      forceRefresh,
    })
    latest.value = res
  } finally {
    generating.value = false
  }
}

function openFullDrawer() {
  if (!getActivePinia()) return
  useAIOpsDrawerStore().open({
    scenario: 'inspection_summary',
    inspectionId: props.inspectionId,
    isBatchInspect: Boolean(props.isBatch),
  })
}

watch(
  () => [props.inspectionId, props.isBatch],
  () => {
    loadExisting()
  },
  { immediate: true }
)
</script>

<style scoped>
.inspection-aiops-card {
  margin-bottom: 14px;
  padding: 13px 16px;
  border-radius: 10px;
  background: linear-gradient(135deg, #fffdf7 0%, #ffffff 100%);
  border: 1px solid #ebd79c;
}
.card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}
.head-left { display: flex; align-items: center; gap: 8px; }
.ai-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 9px;
  border-radius: 999px;
  background: #fbf3da;
  color: #7c580b;
  font-size: 12px;
  font-weight: 600;
}
.meta-note { font-size: 12px; color: #64748b; }
.head-actions { display: flex; align-items: center; gap: 8px; }
.black-btn {
  background: #111827 !important;
  border-color: #111827 !important;
  color: #ffffff !important;
  border-radius: 7px;
}

.card-body { margin-top: 10px; }
.verdict-line { margin: 0 0 8px; font-size: 13.5px; font-weight: 600; color: #0f172a; line-height: 1.55; }
.risk-items { display: flex; flex-direction: column; gap: 6px; }
.risk-row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 7px 10px;
  border-radius: 7px;
  background: #ffffff;
  border: 1px solid #f1e6c3;
  font-size: 12.5px;
}
.risk-idx {
  flex: none;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: #111827;
  color: #fde68a;
  font-size: 11px;
  font-weight: 700;
  display: grid;
  place-items: center;
}
.risk-sub { color: #64748b; margin-top: 2px; }
.card-empty { margin-top: 8px; font-size: 12.5px; color: #64748b; }
</style>
