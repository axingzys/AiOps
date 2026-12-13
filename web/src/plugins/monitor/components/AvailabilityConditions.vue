<template>
  <el-form-item label="返回值条件">
    <div class="conditions">
      <div v-if="options.conditions?.length" class="mode"><el-select v-model="options.conditionMode"><el-option label="全部满足" value="all" /><el-option label="任意满足" value="any" /></el-select></div>
      <div v-for="(c,i) in options.conditions" :key="i" class="condition">
        <el-input v-model="c.pointer" placeholder="/data/status" aria-label="JSON 字段" />
        <el-select v-model="c.operator" aria-label="比较条件"><el-option v-for="op in ops" :key="op.value" :label="op.label" :value="op.value" /></el-select>
        <el-input v-if="c.operator!=='exists'" v-model="c.expected" placeholder="期望值" aria-label="期望值" /><span v-else />
        <el-button @click="options.conditions!.splice(i,1)">移除</el-button>
      </div>
      <el-button :disabled="(options.conditions?.length||0)>=20" @click="add">添加条件</el-button>
    </div>
  </el-form-item>
</template>
<script setup lang="ts">
import type {AvailabilityProbeOptions} from '@/api/availability'
const props=defineProps<{options:AvailabilityProbeOptions}>()
const ops=[{value:'eq',label:'等于'},{value:'ne',label:'不等于'},{value:'gt',label:'大于'},{value:'gte',label:'大于等于'},{value:'lt',label:'小于'},{value:'lte',label:'小于等于'},{value:'contains',label:'包含'},{value:'not_contains',label:'不包含'},{value:'exists',label:'存在'}]
function add(){if(!props.options.conditions)props.options.conditions=[];props.options.conditions.push({pointer:'/status',operator:'eq',expected:'ok'})}
</script>
<style scoped>.conditions{width:100%}.condition{display:grid;grid-template-columns:1.4fr 1fr 1fr auto;gap:8px;margin-bottom:10px}.mode{width:140px;margin-bottom:10px}@media(max-width:600px){.condition{grid-template-columns:1fr 1fr}}</style>
