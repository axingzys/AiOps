<template>
  <section class="owned-shares" aria-label="我创建的分享" :aria-busy="loading">
    <header><div><h2>我创建的分享</h2><p>展示当前集群中仍有效的链接。撤销后，对方将无法继续读取该分享。</p></div><button type="button" :disabled="loading" @click="load">刷新列表</button></header>
    <p v-if="error" class="share-error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="truncated">有效分享较多，当前最多展示 100 条，按到期时间从晚到早排列。</p>
    <ul v-if="items.length">
      <li v-for="item in items" :key="item.shareId">
        <div class="owned-share-info"><strong>{{ loggingLibraryTarget(item) }}</strong><span>有效期至 {{ formatLoggingLibraryTime(item.expiresAt) }}</span><small>原查询时间 {{ formatLoggingLibraryTime(item.createdAt) }}</small></div>
        <div class="owned-share-actions"><button type="button" @click="copy(item)">复制链接</button><button type="button" :disabled="Boolean(revoking)" @click="revoke(item)">{{ revoking === item.shareId ? '正在撤销…' : '撤销链接' }}</button></div>
      </li>
    </ul>
    <p v-else class="share-empty">{{ loading ? '正在加载分享…' : '暂无有效分享。查询后可生成临时链接。' }}</p>
  </section>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { listLoggingShares, revokeLoggingShare, type LoggingOwnedShareItem } from '@/api/kubernetes'
import { copyLogText } from './loggingPresentation'
import { formatLoggingLibraryTime, loggingLibraryTarget } from './loggingQueryLibrary'
const props = defineProps<{ clusterId: number; refreshKey?: string; linkFor: (shareId: string) => string }>()
const emit = defineEmits<{ revoked: [shareId: string]; denied: [error: unknown] }>()
const items = ref<LoggingOwnedShareItem[]>([])
const truncated = ref(false)
const loading = ref(false), revoking = ref(''), error = ref(''), notice = ref('')
let generation = 0, scopeGeneration = 0, disposed = false
function failure(reason: unknown, fallback: string) {
  const result = reason as { message?: string; code?: number; response?: { status?: number; data?: { code?: number; message?: string } } }
  if ([result?.code, result?.response?.status, result?.response?.data?.code].some(value => Number(value) === 401 || Number(value) === 403)) {
    items.value = []
    emit('denied', reason)
  }
  error.value = result?.response?.data?.message || result?.message || fallback
}
async function load() {
  const request = ++generation, clusterId = props.clusterId
  loading.value = true
  error.value = ''
  try {
    const response = await listLoggingShares(clusterId)
    if (!disposed && request === generation && clusterId === props.clusterId) { items.value = response.items; truncated.value = response.truncated }
  } catch (reason) {
    if (!disposed && request === generation && clusterId === props.clusterId) failure(reason, '读取分享列表失败，请重试。')
  } finally { if (!disposed && request === generation) loading.value = false }
}
async function copy(item: LoggingOwnedShareItem) {
  const scope = scopeGeneration
  const copied = await copyLogText(props.linkFor(item.shareId))
  if (!disposed && scope === scopeGeneration) notice.value = copied ? '分享链接已复制。' : '复制失败，请重试。'
}
async function revoke(item: LoggingOwnedShareItem) {
  if (revoking.value) return
  const clusterId = props.clusterId
  const scope = scopeGeneration, request = generation
  revoking.value = item.shareId
  notice.value = ''; error.value = ''
  try {
    await revokeLoggingShare(clusterId, item.shareId)
    if (disposed || scope !== scopeGeneration) return
    // A list requested before revocation must not put the link back on screen.
    generation++
    loading.value = false
    items.value = items.value.filter(current => current.shareId !== item.shareId)
    notice.value = '分享链接已撤销。'
    emit('revoked', item.shareId)
  } catch (reason) {
    if (!disposed && scope === scopeGeneration && request === generation) failure(reason, '撤销分享失败，请重试。')
  } finally { if (!disposed && scope === scopeGeneration) revoking.value = '' }
}
watch([() => props.clusterId, () => props.refreshKey], (_current, previous) => {
  if (!previous || previous[0] !== props.clusterId) { scopeGeneration++; items.value = []; truncated.value = false; notice.value = ''; revoking.value = '' }
  void load()
}, { immediate: true })
onBeforeUnmount(() => { disposed = true; generation++ })
</script>

<style scoped>
.owned-shares { margin: 22px 20px 0; border-top: 1px solid #dce3ed; padding-top: 18px; color: #334155; }
header { display: flex; align-items: start; justify-content: space-between; gap: 14px; }
h2 { font-size: 15px; margin: 0; color: #243044; }
p { font-size: 12px; line-height: 1.7; }
ul { list-style: none; margin: 12px 0 0; padding: 0; }
li { display: flex; justify-content: space-between; align-items: center; gap: 16px; padding: 14px 0; border-top: 1px solid #e7ecf2; }
.owned-share-info { display: grid; gap: 5px; min-width: 0; overflow-wrap: anywhere; font-size: 12px; }
.owned-share-info small { color: #526176; }
.owned-share-actions { display: flex; gap: 8px; flex-shrink: 0; }
button { flex-shrink: 0; min-height: 32px; padding: 5px 10px; border: 1px solid #aab7c9; border-radius: 6px; color: #334155; background: #fff; cursor: pointer; }
button:hover { background: #edf2f7; }
button:disabled { opacity: .5; cursor: not-allowed; }
:focus-visible { outline: 2px solid #8a6423; outline-offset: 2px; }
.share-error { color: #b42318; }
.share-empty { padding: 20px 0; text-align: center; color: #526176; }
@media (max-width: 600px) { li { align-items: start; flex-direction: column; gap: 12px; } button { min-height: 36px; } }
</style>
