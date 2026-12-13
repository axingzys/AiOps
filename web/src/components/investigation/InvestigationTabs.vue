<template>
  <nav v-if="store.tabs.length" class="investigation-tabs" aria-label="排查工作页签">
    <div class="tab-list" role="tablist" aria-label="日志与链路">
      <div v-for="tab in store.tabs" :key="tab.id" class="workspace-tab" :class="{ active: store.activeId === tab.id }">
        <button :id="`investigation-tab-${tab.id}`" type="button" role="tab" :aria-selected="store.activeId === tab.id" :aria-controls="store.activeId === tab.id ? `investigation-panel-${tab.id}` : undefined" :tabindex="store.activeId === tab.id || !store.activeId && tab.id === store.tabs[0]?.id ? 0 : -1" :title="`${tab.title}；按 Delete 关闭页签`" aria-keyshortcuts="Delete" @click="activate(tab.id)" @keydown.right.prevent="adjacent(tab.id, 1)" @keydown.left.prevent="adjacent(tab.id, -1)" @keydown.delete.prevent="close(tab.id)"><span class="tab-title">{{ tab.title }}</span><span class="close-tab" aria-hidden="true" :title="`关闭${tab.title}`" @click.stop="close(tab.id)">×</span></button>
      </div>
    </div>
    <button type="button" class="new-query" :disabled="store.tabs.length >= maximumInvestigationTabs" @click="newQuery">＋ 新建日志查询</button>
    <span v-if="store.notice" class="tab-notice" role="status">{{ store.notice }}</span>
  </nav>
</template>

<script setup lang="ts">
import { nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { maximumInvestigationTabs, useInvestigationWorkspace } from '@/stores/investigationWorkspace'
const router = useRouter()
const store = useInvestigationWorkspace()
async function activate(id: string) {
  const tab = store.tabs.find(tab => tab.id === id)
  if (tab) await router.push(tab.location)
}
async function close(id: string) {
  const wasActive = store.activeId === id
  store.close(id)
  if (wasActive) {
    if (store.activeTab) await router.replace(store.activeTab.location)
    else await router.replace('/')
  }
}
async function adjacent(id: string, offset: number) {
  const index = store.tabs.findIndex(tab => tab.id === id)
  const next = store.tabs[(index + offset + store.tabs.length) % store.tabs.length]
  if (!next) return
  await activate(next.id)
  await nextTick()
  document.querySelector<HTMLButtonElement>('.workspace-tab.active [role="tab"]')?.focus()
}
function newQuery() {
  const clusterId = store.activeTab?.draft?.clusterId || store.activeTab?.location.query.clusterId
  void router.push({ path: '/kubernetes/logging', query: { ...(clusterId ? { clusterId } : {}), newWorkspace: '1' } })
}
</script>

<style scoped>
.investigation-tabs { display: flex; align-items: center; gap: 12px; position: relative; min-height: 42px; padding: 0 20px; background: #fff; border-bottom: 1px solid #e4e7ed; flex-shrink: 0; }
.tab-list { display: flex; flex: 1; min-width: 0; overflow-x: auto; scrollbar-width: thin; }
.workspace-tab { display: flex; flex-shrink: 0; align-items: center; border-bottom: 3px solid transparent; color: #606266; }
.workspace-tab.active { border-color: #d4af37; background: #fbf8ef; color: #222; }
.workspace-tab button { font: inherit; font-size: 12px; border: 0; background: transparent; color: inherit; cursor: pointer; }
.workspace-tab [role=tab] { display: flex; align-items: center; max-width: 220px; min-height: 39px; padding: 4px 3px 4px 12px; }
.tab-title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.workspace-tab .close-tab { font-size: 18px; padding: 4px 9px; border-radius: 4px; }
.workspace-tab .close-tab:hover { background: #e9e5da; color: #111; }
.new-query { border: 0; border-radius: 4px; padding: 8px; background: transparent; color: #695316; font: inherit; font-size: 12px; white-space: nowrap; cursor: pointer; }
.new-query:hover { background: #fbf8ef; }.new-query:disabled { color: #909399; cursor: default; }
button:focus-visible { outline: 2px solid #8b6b15; outline-offset: -2px; }
.tab-notice { position: absolute; right: 20px; top: 43px; z-index: 10; max-width: 90%; padding: 10px 14px; color: #695316; background: #fff9df; border: 1px solid #e5d58f; border-radius: 4px; font-size: 12px; }
@media (max-width: 700px) { .investigation-tabs { padding: 0 8px; gap: 4px; }.workspace-tab [role=tab] { max-width: 160px; }.new-query { max-width: 100px; white-space: normal; } }
</style>
