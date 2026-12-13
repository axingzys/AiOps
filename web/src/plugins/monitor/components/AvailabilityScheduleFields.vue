<template>
  <el-form-item label="周期维护"><el-switch v-model="schedule.enabled" /></el-form-item>
  <template v-if="schedule.enabled">
    <el-form-item label="时区"><el-select v-model="schedule.timezone" filterable allow-create><el-option v-for="z in ['Asia/Shanghai','Asia/Hong_Kong','Asia/Tokyo','Europe/London','America/New_York','UTC']" :key="z" :value="z" /></el-select></el-form-item>
    <el-form-item label="维护日期"><el-checkbox-group v-model="schedule.weekdays"><el-checkbox v-for="(d,i) in days" :key="i" :value="i">{{d}}</el-checkbox></el-checkbox-group></el-form-item>
    <div class="grid"><el-form-item label="开始时间"><el-time-select v-model="schedule.start" start="00:00" end="23:59" step="00:05" /></el-form-item><el-form-item label="持续分钟"><el-input-number v-model="schedule.durationMinutes" :min="1" :max="1440" /></el-form-item></div>
  </template>
</template>
<script setup lang="ts">
import type {AvailabilitySchedule} from '@/api/availability'
defineProps<{schedule:AvailabilitySchedule}>()
const days=['周日','周一','周二','周三','周四','周五','周六']
</script>
<style scoped>.grid{display:grid;grid-template-columns:1fr 1fr;gap:20px}</style>
