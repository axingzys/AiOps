<template>
  <div v-if="store.tabs.length" ref="capsuleRoot" class="investigation-capsule">
    <button
      ref="triggerButton"
      type="button"
      class="capsule-trigger"
      data-testid="investigation-header-capsule"
      :aria-expanded="open"
      aria-haspopup="dialog"
      :aria-label="`排查页签，已保留 ${store.tabs.length} 个`"
      @click="toggle"
      @keydown.escape.prevent="closePanel()"
    >
      <span class="capsule-label">排查页签</span>
      <span class="capsule-count">{{ store.tabs.length }}</span>
      <span class="capsule-caret" :class="{ open }" aria-hidden="true">▾</span>
    </button>

    <section
      v-if="open"
      class="capsule-popover"
      role="dialog"
      aria-label="已保留的排查页签"
      @keydown.escape.stop.prevent="closePanel(true)"
    >
      <header class="popover-header">
        <span class="popover-title">已保留页签 ({{ store.tabs.length }}/{{ maximumInvestigationTabs }})</span>
        <button
          type="button"
          class="popover-clear"
          data-testid="investigation-capsule-close-all"
          @click="closeAllTabs"
        >
          全部关闭
        </button>
      </header>

      <ul class="popover-list" role="list">
        <li v-for="tab in store.tabs" :key="tab.id" class="popover-item">
          <button
            type="button"
            class="popover-tab-open"
            :title="tab.title"
            @click="activateTab(tab.id)"
          >
            <span class="tab-kind" :class="tab.kind">{{ tab.kind === 'tracing' ? '链路' : '日志' }}</span>
            <span class="tab-name">{{ tab.title }}</span>
          </button>
          <button
            type="button"
            class="popover-tab-close"
            :title="`关闭${tab.title}`"
            :aria-label="`关闭${tab.title}`"
            @click.stop="closeTab(tab.id)"
          >
            ×
          </button>
        </li>
      </ul>

      <footer class="popover-footer">
        <button
          type="button"
          class="popover-new-query"
          :disabled="store.tabs.length >= maximumInvestigationTabs"
          @click="openNewQuery"
        >
          ＋ 新建日志查询
        </button>
      </footer>
    </section>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { maximumInvestigationTabs, useInvestigationWorkspace } from '@/stores/investigationWorkspace'

const router = useRouter()
const route = useRoute()
const store = useInvestigationWorkspace()

const open = ref(false)
const capsuleRoot = ref<HTMLElement | null>(null)
const triggerButton = ref<HTMLButtonElement | null>(null)

function toggle() {
  open.value = !open.value
}

function closePanel(restoreFocus = false) {
  if (!open.value) return
  open.value = false
  if (restoreFocus) {
    void nextTick(() => triggerButton.value?.focus())
  }
}

async function activateTab(id: string) {
  const tab = store.tabs.find(item => item.id === id)
  open.value = false
  if (tab) await router.push(tab.location)
}

function closeTab(id: string) {
  store.close(id)
  if (!store.tabs.length) open.value = false
}

function closeAllTabs() {
  store.closeAll()
  open.value = false
}

async function openNewQuery() {
  const latest = store.tabs[store.tabs.length - 1]
  const clusterId = latest?.draft?.clusterId || latest?.location.query.clusterId
  open.value = false
  await router.push({
    path: '/kubernetes/logging',
    query: { ...(clusterId ? { clusterId } : {}), newWorkspace: '1' },
  })
}

function handlePointerDown(event: MouseEvent) {
  if (!open.value) return
  const target = event.target as Node | null
  if (target && capsuleRoot.value?.contains(target)) return
  open.value = false
}

watch(() => route.fullPath, () => {
  open.value = false
})

watch(() => store.tabs.length, count => {
  if (!count) open.value = false
})

onMounted(() => {
  document.addEventListener('mousedown', handlePointerDown)
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', handlePointerDown)
})
</script>

<style scoped>
.investigation-capsule {
  position: relative;
  flex-shrink: 0;
  margin-left: auto;
}

.capsule-trigger {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  padding: 0 10px 0 12px;
  border: 1px solid #e5d58f;
  border-radius: 999px;
  background: #fbf8ef;
  color: #695316;
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  line-height: 1;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.capsule-trigger:hover {
  background: #fff4d6;
  border-color: #d4af37;
}

.capsule-trigger:focus-visible,
.popover-clear:focus-visible,
.popover-tab-open:focus-visible,
.popover-tab-close:focus-visible,
.popover-new-query:focus-visible {
  outline: 2px solid #8b6b15;
  outline-offset: 2px;
}

.capsule-count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: #d4af37;
  color: #1f2937;
  font-size: 11px;
  font-weight: 600;
}

.capsule-caret {
  font-size: 11px;
  color: #8b6b15;
  transition: transform 0.15s ease;
}

.capsule-caret.open {
  transform: rotate(180deg);
}

.capsule-popover {
  position: absolute;
  top: calc(100% + 8px);
  right: 0;
  z-index: 2000;
  width: min(320px, calc(100vw - 24px));
  background: #ffffff;
  border: 1px solid #e4e7ed;
  border-radius: 8px;
  box-shadow: 0 10px 28px rgba(15, 23, 42, 0.12);
  overflow: hidden;
}

.popover-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  border-bottom: 1px solid #f0f2f5;
  background: #fafafa;
}

.popover-title {
  color: #606266;
  font-size: 12px;
  font-weight: 500;
}

.popover-clear {
  border: 0;
  padding: 2px 6px;
  border-radius: 4px;
  background: transparent;
  color: #909399;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.popover-clear:hover {
  background: #f2f4f7;
  color: #303133;
}

.popover-list {
  list-style: none;
  margin: 0;
  padding: 4px;
  max-height: 280px;
  overflow-y: auto;
}

.popover-item {
  display: flex;
  align-items: center;
  gap: 2px;
  border-radius: 6px;
}

.popover-item:hover {
  background: #fbf8ef;
}

.popover-tab-open {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 8px;
  border: 0;
  background: transparent;
  color: #303133;
  font: inherit;
  font-size: 12px;
  text-align: left;
  cursor: pointer;
}

.tab-kind {
  flex-shrink: 0;
  padding: 2px 6px;
  border-radius: 4px;
  background: #f4efe0;
  color: #695316;
  font-size: 11px;
  font-weight: 600;
}

.tab-kind.tracing {
  background: #eef2f6;
  color: #334155;
}

.tab-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.popover-tab-close {
  flex-shrink: 0;
  width: 26px;
  height: 26px;
  margin-right: 4px;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: #909399;
  font-size: 16px;
  line-height: 1;
  cursor: pointer;
}

.popover-tab-close:hover {
  background: #e9e5da;
  color: #1f2937;
}

.popover-footer {
  padding: 6px 8px;
  border-top: 1px solid #f0f2f5;
  background: #ffffff;
}

.popover-new-query {
  width: 100%;
  padding: 6px 8px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: #695316;
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}

.popover-new-query:hover:not(:disabled) {
  background: #fbf8ef;
}

.popover-new-query:disabled {
  color: #909399;
  cursor: default;
}

@media (max-width: 767px) {
  .capsule-label {
    display: none;
  }

  .capsule-trigger {
    padding: 0 8px;
  }
}
</style>
