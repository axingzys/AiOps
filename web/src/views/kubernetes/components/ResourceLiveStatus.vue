<template>
  <div class="live-status" :class="`is-${state}`" aria-live="polite" :title="message || scopeHint">
    <span class="live-indicator" :class="{ 'is-pulsing': state === 'watching', 'has-updates': hasUpdates }" />
    <span class="live-text">
      <strong>{{ stateText }}</strong>
      <span v-if="message" class="live-message">{{ message }}</span>
    </span>
    <el-button v-if="hasUpdates" size="small" type="warning" plain @click="refresh">读取最新结果</el-button>
    <el-button size="small" :disabled="!eligible && !enabled" @click="toggle">{{ enabled ? '停止实时观察' : '实时观察变化' }}</el-button>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ResourceStreamError, watchResourceEvents, type ResourceStreamEvent } from '@/api/resourceEventStream'
import type { ResourceSearchQuery } from '@/api/resourceExplorer'
import { searchSignature, streamableExplorerKinds } from '../resourceExplorerModel'

const props = defineProps<{ query: ResourceSearchQuery; active: boolean; ready: boolean }>()
const emit = defineEmits<{ refresh: []; invalidate: [message: string] }>()
const enabled = ref(false)
const state = ref('idle')
const message = ref('')
const hasUpdates = ref(false)
const streamKinds = computed(() => props.query.kinds.filter(kind => streamableExplorerKinds.has(kind)))
const eligible = computed(
  () =>
    props.active &&
    props.ready &&
    props.query.clusterIds.length === 1 &&
    Boolean(props.query.namespace?.trim()) &&
    streamKinds.value.length > 0,
)
const scopeHint = computed(() =>
  eligible.value
    ? '资源变化会提示重新读取，分页结果保持同一快照。'
    : '选定单个集群与明确命名空间后，可开启实时变化提醒。',
)
const stateText = computed(
  () =>
    ({
      idle: '实时观察',
      connecting: '正在连接',
      watching: hasUpdates.value ? '资源有更新' : '正在观察',
      reconnecting: '正在重新连接',
      stopped: '观察已停止',
    } as Record<string, string>)[state.value] || '实时观察',
)
let controller: AbortController | null = null
let reconnectTimer: ReturnType<typeof setTimeout> | null = null
let generation = 0
let retries = 0

function stop() {
  generation++
  enabled.value = false
  controller?.abort()
  controller = null
  if (reconnectTimer) clearTimeout(reconnectTimer)
  reconnectTimer = null
  state.value = 'idle'
  hasUpdates.value = false
}
function refresh() {
  hasUpdates.value = false
  emit('refresh')
}
function handleEvent(event: ResourceStreamEvent) {
  if (event.event === 'authorization-changed') {
    stop()
    state.value = 'stopped'
    message.value = '授权已变化，请重新查询可见资源。'
    emit('invalidate', message.value)
    return
  }
  if (event.event === 'resync-required') {
    state.value = 'reconnecting'
    message.value = '实时快照需要重建，正在重新连接。'
    emit('invalidate', message.value)
    controller?.abort()
    return
  }
  if (event.event === 'sync-status') {
    if (event.data?.status === 'watching') {
      state.value = 'watching'
      message.value = ''
      retries = 0
      if (event.data.refreshRequired) refresh()
    } else if (event.data?.status === 'initializing') state.value = 'connecting'
  }
  if (['resource-added', 'resource-updated', 'resource-deleted'].includes(event.event)) hasUpdates.value = true
}
async function connect() {
  const epoch = generation
  controller = new AbortController()
  state.value = retries ? 'reconnecting' : 'connecting'
  try {
    await watchResourceEvents(
      { clusterId: props.query.clusterIds[0], namespace: props.query.namespace!.trim(), kinds: [...streamKinds.value] },
      controller.signal,
      event => {
        if (epoch === generation) handleEvent(event)
      },
    )
  } catch (error: any) {
    if (epoch !== generation) return
    if (error instanceof ResourceStreamError && [401, 403].includes(error.status)) {
      stop()
      state.value = 'stopped'
      message.value = '实时读取权限已失效，请重新查询可见资源。'
      emit('invalidate', message.value)
      return
    }
    if (error.name !== 'AbortError') message.value = error.message || '实时连接中断'
  }
  if (epoch !== generation || !enabled.value) return
  retries++
  if (retries > 3) {
    stop()
    state.value = 'stopped'
    message.value = '实时连接暂不可用，请稍后重试。'
    return
  }
  state.value = 'reconnecting'
  reconnectTimer = setTimeout(connect, Math.min(1000 * 2 ** (retries - 1), 5000))
}
function toggle() {
  if (enabled.value) {
    stop()
    message.value = ''
    return
  }
  if (!eligible.value) return
  enabled.value = true
  retries = 0
  message.value = ''
  generation++
  void connect()
}
watch(
  () => [searchSignature(props.query), props.active],
  () => {
    stop()
    message.value = ''
  },
)
onBeforeUnmount(stop)
</script>

<style scoped>
.live-status {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 999px;
  padding: 3px 6px 3px 11px;
  font-size: 12px;
  color: #334155;
}
.live-status.is-watching {
  background: #f0fdf4;
  border-color: #bbf7d0;
}
.live-status.is-stopped {
  background: #fef2f2;
  border-color: #fecaca;
}
.live-indicator {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #94a3b8;
  flex-shrink: 0;
}
.live-indicator.is-pulsing {
  background: #16a34a;
  box-shadow: 0 0 0 3px rgba(22, 163, 74, 0.16);
}
.live-indicator.has-updates {
  background: #d97706;
  box-shadow: 0 0 0 3px rgba(217, 119, 6, 0.2);
}
.live-text {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.live-text strong {
  font-weight: 600;
}
.live-message {
  color: #b91c1c;
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.live-status :deep(.el-button--small) {
  border-radius: 999px;
  height: 24px;
  padding: 0 10px;
  font-size: 12px;
}
</style>
