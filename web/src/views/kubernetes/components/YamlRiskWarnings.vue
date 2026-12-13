<template>
  <div v-if="visible" class="yaml-risk-list">
    <el-alert
      v-if="sensitive"
      type="warning"
      :closable="false"
      show-icon
      title="敏感资源已脱敏展示，<redacted> 表示保存时保留原值。"
    />

    <el-alert
      v-if="serverError"
      type="error"
      :closable="false"
      show-icon
      :title="serverError"
    />

    <el-alert
      v-if="dryRunMessage"
      :type="dryRunValid ? 'success' : 'error'"
      :closable="false"
      show-icon
      :title="dryRunMessage"
    />

    <el-alert
      v-if="warnings.length"
      type="warning"
      :closable="false"
      show-icon
      title="检测到 YAML 风险提示"
    >
      <div class="risk-items">
        <div v-for="(item, index) in warnings" :key="`${item.level}-${index}-${item.message}`" class="risk-item">
          <el-tag size="small" :type="getTagType(item.level)">{{ getLevelLabel(item.level) }}</el-tag>
          <span>{{ item.message }}</span>
        </div>
      </div>
    </el-alert>

    <el-alert
      v-if="apiWarnings.length"
      type="warning"
      :closable="false"
      show-icon
      title="API Server warning"
    >
      <div class="risk-items">
        <div v-for="warning in apiWarnings" :key="warning" class="risk-item">
          <el-tag size="small" type="warning">warning</el-tag>
          <span>{{ warning }}</span>
        </div>
      </div>
    </el-alert>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'

interface YamlRiskWarning {
  level: 'info' | 'warning' | 'danger'
  message: string
}

const props = defineProps<{
  warnings?: YamlRiskWarning[]
  apiWarnings?: string[]
  serverError?: string
  dryRunMessage?: string
  dryRunValid?: boolean
  sensitive?: boolean
}>()

const warnings = computed(() => props.warnings || [])
const apiWarnings = computed(() => props.apiWarnings || [])
const visible = computed(() => props.sensitive || props.serverError || props.dryRunMessage || warnings.value.length > 0 || apiWarnings.value.length > 0)

function getTagType(level: string) {
  if (level === 'danger') return 'danger'
  if (level === 'warning') return 'warning'
  return 'info'
}

function getLevelLabel(level: string) {
  if (level === 'danger') return 'danger'
  if (level === 'warning') return 'warning'
  return 'info'
}
</script>

<style scoped>
.yaml-risk-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.risk-items {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 6px;
}

.risk-item {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  line-height: 1.5;
  word-break: break-word;
}
</style>
