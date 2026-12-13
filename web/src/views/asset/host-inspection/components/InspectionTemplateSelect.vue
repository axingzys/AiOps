<template>
  <div class="template-select">
    <el-select :model-value="modelValue" :loading="loading" aria-label="巡检模板" @update:model-value="emit('update:modelValue', $event)">
      <el-option label="标准巡检" :value="0" />
      <el-option v-for="item in templates" :key="item.id" :label="`${item.name} · v${item.version}`" :value="item.id" />
      <el-option v-if="missingSelection" label="原模板已不可用，请重新选择" :value="modelValue" disabled />
    </el-select>
    <p v-if="error" class="error">{{ error }} <el-button link type="primary" @click="load">重试</el-button></p>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { getInspectionTemplates, type InspectionTemplate } from '@/api/hostInspectionWorkflow'
const props = defineProps<{ modelValue: number }>()
const emit = defineEmits<{ (e: 'update:modelValue', value: number): void }>()
const templates = ref<InspectionTemplate[]>([])
const loading = ref(false)
const error = ref('')
const selected = computed(() => templates.value.find(item => item.id === props.modelValue))
const missingSelection = computed(() => props.modelValue > 0 && !loading.value && !error.value && !selected.value)
let disposed = false
const load = async () => {
  loading.value = true
  try { const result = await getInspectionTemplates(); if (!disposed) { templates.value = result.list || []; error.value = '' } }
  catch { if (!disposed) error.value = '模板加载失败，可重试或使用默认模板。' }
  finally { if (!disposed) loading.value = false }
}
onMounted(load)
onBeforeUnmount(() => { disposed = true })
</script>
<style scoped>
.template-select { width: 100%; }
.template-select p, small { display: block; color: var(--el-text-color-secondary); font-size: 14px; line-height: 1.6; margin: 6px 0 0; }
.template-select .error { color: var(--el-color-danger); }
</style>
