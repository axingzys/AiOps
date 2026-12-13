<template>
  <section v-if="embedded" class="inspection-embedded">
    <slot />
    <div v-if="$slots.footer" class="embedded-footer"><slot name="footer" /></div>
  </section>
  <el-drawer v-else-if="drawer" :model-value="modelValue" size="min(1100px, 96vw)" :title="title" @close="$emit('close')">
    <slot />
  </el-drawer>
  <el-dialog v-else :model-value="modelValue" width="min(1480px, 96vw)" :title="title" top="4vh" append-to-body @close="$emit('close')">
    <slot />
    <template #footer><slot name="footer" /></template>
  </el-dialog>
</template>

<script setup lang="ts">
defineProps<{ modelValue: boolean; embedded?: boolean; drawer?: boolean; title: string }>()
defineEmits<{ (event: 'close'): void }>()
</script>

<style scoped>
.inspection-embedded { min-width: 0; }
.embedded-footer { margin-top: 20px; padding-top: 16px; border-top: 1px solid var(--el-border-color-lighter); }
</style>
