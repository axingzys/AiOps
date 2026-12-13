<template>
  <div class="resource-select">
    <el-select
      :model-value="modelValue" :aria-label="label" multiple filterable allow-create
      default-first-option clearable :reserve-keyword="false" :loading="loading" :disabled="disabled"
      :placeholder="placeholder" :filter-method="filter" @update:model-value="update"
      @visible-change="search = ''"
    >
      <template #tag>
        <span v-for="name in modelValue.slice(0, 2)" :key="name" class="resource-tag">
          <span :title="name">{{ name }}</span>
          <button type="button" :disabled="disabled" :aria-label="`移除 ${name}`" @click.stop="remove(name)" @keydown.stop>×</button>
        </span>
        <el-popover v-if="modelValue.length > 2" trigger="click" :width="320">
          <template #reference><button class="selection-count" type="button" :disabled="disabled" :aria-label="`查看全部 ${modelValue.length} 个已选${label}`" @click.stop @keydown.stop>+{{ modelValue.length - 2 }}</button></template>
          <div class="selected-resources" :aria-label="`已选${label}`">
            <div v-for="name in modelValue" :key="name"><span :title="name">{{ name }}</span><button type="button" :aria-label="`移除 ${name}`" @click="remove(name)">移除</button></div>
          </div>
        </el-popover>
      </template>
      <template #header>
        <div class="selection-actions">
          <button type="button" :disabled="disabled || !visibleOptions.length" @click="selectVisible">全选当前列表（{{ visibleOptions.length }}）</button>
          <button type="button" :disabled="disabled || !modelValue.length" @click="update([])">清空</button>
          <span>{{ modelValue.length }} / {{ limit }}</span>
        </div>
        <p v-if="notice" role="status" class="selection-notice">{{ notice }}</p>
      </template>
      <el-option v-for="name in visibleOptions" :key="name" :value="name" :label="name" :title="name">
        <span class="option-check" :class="{ checked: modelValue.includes(name) }" aria-hidden="true">{{ modelValue.includes(name) ? '✓' : '' }}</span>{{ name }}
      </el-option>
    </el-select>
    <small v-if="notice" role="status" class="selection-notice">{{ notice }}</small>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElPopover } from 'element-plus'
const props = defineProps<{ modelValue: string[]; options: string[]; limit: number; label: string; placeholder?: string; loading?: boolean; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: string[]] }>()
const search = ref(''), notice = ref('')
const visibleOptions = computed(() => props.options.filter(name => name.toLowerCase().includes(search.value.toLowerCase())))
function filter(value: string) { search.value = value; notice.value = '' }
function update(values: string[]) {
  if (props.disabled) return
  const names = [...new Set(values.map(value => value.trim()))]
  if (names.length > props.limit) { notice.value = `最多选择 ${props.limit} 个，请缩小搜索范围或移除部分已选项。`; return }
  notice.value = ''
  emit('update:modelValue', names)
}
function selectVisible() { update([...props.modelValue, ...visibleOptions.value]) }
function remove(name: string) { update(props.modelValue.filter(value => value !== name)) }
</script>

<style scoped>
.resource-select { min-width: 0; }
.resource-select :deep(.el-select__wrapper) { height: 36px; }
.resource-select :deep(.el-select__selection) { flex-wrap: nowrap; }
.resource-tag { display: inline-flex; flex-shrink: 0; align-items: center; gap: 3px; max-width: min(140px, calc((100% - 80px) / 2)); background: #f0f2f5; border-radius: 4px; padding: 2px 4px; font-size: 12px; }
.resource-tag > span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.resource-tag button, .selection-count { border: 0; background: #f0f2f5; border-radius: 4px; cursor: pointer; color: #34435b; padding: 2px 5px; }
.selection-actions { display: flex; align-items: center; gap: 12px; font-size: 12px; }
.selection-actions button, .selected-resources button { background: transparent; border: 0; color: #47546b; cursor: pointer; padding: 5px 0; }
button:disabled { opacity: .45; cursor: default; }
button:focus-visible { outline: 2px solid #96762d; outline-offset: 2px; }
.selection-notice { display: block; color: #8a4b00; margin: 5px 0 0; font-size: 12px; }
.option-check { display: inline-flex; width: 14px; height: 14px; margin-right: 8px; border: 1px solid #a9b1bd; border-radius: 3px; align-items: center; justify-content: center; vertical-align: middle; }
.option-check.checked { color: white; background: #34435b; border-color: #34435b; }
.selected-resources { max-height: 260px; overflow: auto; }
.selected-resources > div { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 3px 0; }
.selected-resources span { overflow-wrap: anywhere; min-width: 0; }
.selected-resources button { flex-shrink: 0; }
</style>
