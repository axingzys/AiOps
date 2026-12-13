<template>
  <el-dialog
    v-model="dialogVisible"
    :title="`文件管理 - ${hostName}`"
    width="min(1080px, calc(100vw - 48px))"
    class="file-browser-dialog"
    :close-on-click-modal="false"
    @close="handleClose"
  >
    <div class="dialog-panel-host">
      <HostFilePanel
        :host-id="hostId"
        :host-name="hostName"
        :host-os-type="hostOsType"
        :active="dialogVisible"
        :show-header="false"
      />
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import HostFilePanel from './HostFilePanel.vue'

const props = defineProps<{
  visible: boolean
  hostId: number
  hostName: string
  hostOsType?: string
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
}>()

const dialogVisible = computed({
  get: () => props.visible,
  set: value => emit('update:visible', value)
})

const handleClose = () => emit('update:visible', false)
</script>

<style scoped lang="scss">
.file-browser-dialog {
  :deep(.el-dialog__header) {
    padding: 18px 22px;
    margin-right: 0;
    border-bottom: 1px solid #e5e7eb;
  }

  :deep(.el-dialog__body) {
    padding: 0;
  }
}

.dialog-panel-host {
  height: min(720px, calc(100vh - 150px));
  min-height: 460px;
}

@media (max-width: 720px) {
  .dialog-panel-host {
    height: calc(100vh - 130px);
    min-height: 360px;
  }
}
</style>
