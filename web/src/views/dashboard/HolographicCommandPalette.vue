<template>
  <Teleport to="body">
    <Transition name="holo-palette-fade">
      <div
        v-if="visible"
        class="holo-palette-backdrop"
        :class="`is-${theme}`"
        role="dialog"
        aria-modal="true"
        aria-label="全息快捷指令面板"
        data-testid="holo-command-palette"
        @mousedown.self="emit('close')"
      >
        <div class="holo-palette-modal" @keydown="handleModalKeydown">
          <div class="palette-search-bar">
            <el-icon class="search-icon"><Search /></el-icon>
            <input
              ref="inputEl"
              v-model="query"
              type="text"
              class="palette-input"
              placeholder="搜索已授权模块、快捷动作，或直接输入问题回车交给 AI 调查…"
              aria-label="搜索快捷指令或输入 AI 问题"
            />
            <button
              type="button"
              class="palette-esc-btn"
              @click="emit('close')"
            >
              ESC
            </button>
          </div>

          <div class="palette-body">
            <ul v-if="entries.length" class="palette-list" role="listbox">
              <li
                v-for="(entry, idx) in entries"
                :key="entry.id"
                role="option"
                :aria-selected="idx === activeIndex"
                class="palette-row"
                :class="[
                  `kind-${entry.kind}`,
                  { 'is-active': idx === activeIndex }
                ]"
                @mouseenter="activeIndex = idx"
                @click="executeEntry(entry, $event)"
              >
                <div class="row-icon" :style="{ '--row-accent': entry.accent }">
                  <el-icon><component :is="entry.icon" /></el-icon>
                </div>

                <div class="row-copy">
                  <div class="row-title-line">
                    <strong>{{ entry.title }}</strong>
                    <span class="row-group">{{ entry.group }}</span>
                  </div>
                  <p class="row-sub">{{ entry.subtitle }}</p>
                </div>

                <span class="row-action-hint">{{ entry.hint }}</span>
              </li>
            </ul>

            <div v-else class="palette-empty">
              未找到匹配模块，可直接按回车将当前输入发送给 AI 智能调查。
            </div>
          </div>

          <footer class="palette-footer">
            <span><kbd>↑</kbd><kbd>↓</kbd> 选择</span>
            <span><kbd>↵</kbd> 执行 / 跳转</span>
            <span><kbd>ESC</kbd> 关闭</span>
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, markRaw, nextTick, ref, watch, type Component } from 'vue'
import {
  Coin,
  Compass,
  Connection,
  DataBoard,
  DocumentChecked,
  Key,
  Lock,
  MagicStick,
  Monitor,
  Moon,
  OfficeBuilding,
  Promotion,
  Refresh,
  Search,
  Share,
  Sunny
} from '@element-plus/icons-vue'
import type { DashboardThemeMode, QuickLaunchItem } from './dashboardModel'

const props = defineProps<{
  visible: boolean
  items: QuickLaunchItem[]
  theme: DashboardThemeMode
}>()

const emit = defineEmits<{
  close: []
  navigate: [path: string]
  'ask-ai': [prompt: string]
  'toggle-theme': [event: MouseEvent]
  refresh: []
}>()

const inputEl = ref<HTMLInputElement>()
const query = ref('')
const activeIndex = ref(0)

const iconMap: Record<string, Component> = {
  Monitor: markRaw(Monitor),
  DataBoard: markRaw(DataBoard),
  MagicStick: markRaw(MagicStick),
  OfficeBuilding: markRaw(OfficeBuilding),
  DocumentChecked: markRaw(DocumentChecked),
  Share: markRaw(Share),
  Compass: markRaw(Compass),
  Connection: markRaw(Connection),
  Coin: markRaw(Coin),
  Promotion: markRaw(Promotion),
  Lock: markRaw(Lock),
  Key: markRaw(Key)
}

interface PaletteEntry {
  id: string
  kind: 'ai' | 'nav' | 'system'
  title: string
  subtitle: string
  group: string
  accent: string
  hint: string
  icon: Component
  path?: string
  aiPrompt?: string
  sysAction?: 'theme' | 'refresh'
}

const entries = computed<PaletteEntry[]>(() => {
  const kw = query.value.trim()
  const lower = kw.toLowerCase()
  const list: PaletteEntry[] = []

  if (kw) {
    list.push({
      id: 'ai-query',
      kind: 'ai',
      title: `向 AI 智能调查提问：“${kw}”`,
      subtitle: '拉起全局 AI 全链路调查抽屉，支持跨主机只读 SSH、K8s 与数据库排查',
      group: 'AI 研判',
      accent: '#d4af37',
      hint: '提问 ↵',
      icon: markRaw(MagicStick),
      aiPrompt: kw
    })
  }

  for (const item of props.items) {
    if (
      !lower ||
      item.title.toLowerCase().includes(lower) ||
      item.subtitle.toLowerCase().includes(lower) ||
      item.group.toLowerCase().includes(lower) ||
      item.path.toLowerCase().includes(lower) ||
      item.key.toLowerCase().includes(lower)
    ) {
      list.push({
        id: `nav:${item.key}`,
        kind: 'nav',
        title: item.title,
        subtitle: item.subtitle,
        group: item.group,
        accent: item.accent,
        hint: item.pinned ? '已星标 · 跳转' : '跳转 ↵',
        icon: iconMap[item.iconName] || markRaw(Monitor),
        path: item.path
      })
    }
  }

  const systemCandidates: PaletteEntry[] = [
    {
      id: 'sys:ai-open',
      kind: 'ai',
      title: '启动 AI 智能全链路调查对话',
      subtitle: '无需预设提示词，直接打开交互式排障工作台',
      group: '指挥舱指令',
      accent: '#d4af37',
      hint: '打开 ↵',
      icon: markRaw(MagicStick),
      aiPrompt: ''
    },
    {
      id: 'sys:theme',
      kind: 'system',
      title: props.theme === 'dark' ? '切换为「晶透亮舱」主题' : '切换为「曜石黑金全息暗舱」主题',
      subtitle: '圆形视口扩散转场并自动记忆偏好',
      group: '指挥舱指令',
      accent: '#22d3ee',
      hint: '切换 ↵',
      icon: props.theme === 'dark' ? markRaw(Sunny) : markRaw(Moon),
      sysAction: 'theme'
    },
    {
      id: 'sys:refresh',
      kind: 'system',
      title: '立即刷新指挥舱态势数据',
      subtitle: '同步全域资产台账、治理风险与近 7 日变更脉搏',
      group: '指挥舱指令',
      accent: '#34d399',
      hint: '刷新 ↵',
      icon: markRaw(Refresh),
      sysAction: 'refresh'
    }
  ]

  for (const sys of systemCandidates) {
    if (kw && sys.id === 'sys:ai-open') continue
    if (
      !lower ||
      sys.title.toLowerCase().includes(lower) ||
      sys.subtitle.toLowerCase().includes(lower) ||
      sys.group.toLowerCase().includes(lower)
    ) {
      list.push(sys)
    }
  }

  return list
})

watch(
  () => props.visible,
  async open => {
    if (open) {
      query.value = ''
      activeIndex.value = 0
      await nextTick()
      inputEl.value?.focus()
    }
  }
)

watch(query, () => {
  activeIndex.value = 0
})

function executeEntry(entry: PaletteEntry, event?: MouseEvent) {
  if (entry.kind === 'ai') {
    emit('ask-ai', entry.aiPrompt ?? '')
    emit('close')
    return
  }
  if (entry.kind === 'nav' && entry.path) {
    emit('navigate', entry.path)
    emit('close')
    return
  }
  if (entry.sysAction === 'theme') {
    const synthetic =
      event ||
      new MouseEvent('click', {
        clientX: typeof window !== 'undefined' ? window.innerWidth / 2 : 0,
        clientY: typeof window !== 'undefined' ? window.innerHeight / 3 : 0
      })
    emit('toggle-theme', synthetic)
    emit('close')
    return
  }
  if (entry.sysAction === 'refresh') {
    emit('refresh')
    emit('close')
  }
}

function handleModalKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.preventDefault()
    emit('close')
    return
  }
  const len = entries.value.length
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    if (len > 0) activeIndex.value = (activeIndex.value + 1) % len
    return
  }
  if (e.key === 'ArrowUp') {
    e.preventDefault()
    if (len > 0) activeIndex.value = (activeIndex.value - 1 + len) % len
    return
  }
  if (e.key === 'Enter') {
    e.preventDefault()
    const current = entries.value[activeIndex.value]
    if (current) {
      executeEntry(current)
    } else if (query.value.trim()) {
      emit('ask-ai', query.value.trim())
      emit('close')
    }
  }
}
</script>

<style scoped>
.holo-palette-backdrop {
  --pal-bg: rgb(12 18 32 / 86%);
  --pal-border: rgb(148 163 184 / 22%);
  --pal-row-hover: rgb(34 211 238 / 10%);
  --pal-text-1: #f8fafc;
  --pal-text-2: #94a3b8;
  --pal-text-3: #64748b;
  --pal-kbd-bg: rgb(15 23 42 / 90%);

  position: fixed;
  inset: 0;
  z-index: 3200;
  display: flex;
  align-items: flex-start;
  justify-content: center;
  padding: 10vh 16px 24px;
  background: rgb(3 7 18 / 62%);
  backdrop-filter: blur(10px);
}

.holo-palette-backdrop.is-light {
  --pal-bg: rgb(255 255 255 / 92%);
  --pal-border: rgb(15 23 42 / 12%);
  --pal-row-hover: rgb(8 145 178 / 9%);
  --pal-text-1: #0f172a;
  --pal-text-2: #475569;
  --pal-text-3: #64748b;
  --pal-kbd-bg: rgb(241 245 249 / 95%);
  background: rgb(15 23 42 / 34%);
}

.holo-palette-modal {
  width: min(640px, 100%);
  border-radius: 16px;
  border: 1px solid var(--pal-border);
  background: var(--pal-bg);
  backdrop-filter: blur(24px) saturate(145%);
  box-shadow:
    0 28px 70px rgb(2 6 23 / 52%),
    0 0 0 1px rgb(212 175 55 / 14%);
  overflow: hidden;
}

.palette-search-bar {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--pal-border);
}

.search-icon {
  font-size: 18px;
  color: #d4af37;
  flex-shrink: 0;
}

.palette-input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--pal-text-1);
  font-size: 15px;
}

.palette-input::placeholder {
  color: var(--pal-text-3);
}

.palette-esc-btn {
  padding: 3px 8px;
  border-radius: 6px;
  border: 1px solid var(--pal-border);
  background: var(--pal-kbd-bg);
  color: var(--pal-text-2);
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
}

.palette-body {
  max-height: min(56vh, 430px);
  overflow-y: auto;
  padding: 8px;
}

.palette-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.palette-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid transparent;
  cursor: pointer;
  transition: background 0.15s ease, border-color 0.15s ease, transform 0.15s ease;
}

.palette-row.is-active {
  background: var(--pal-row-hover);
  border-color: rgb(34 211 238 / 28%);
}

.palette-row.kind-ai.is-active {
  background: rgb(212 175 55 / 13%);
  border-color: rgb(212 175 55 / 38%);
}

.row-icon {
  width: 34px;
  height: 34px;
  border-radius: 9px;
  display: grid;
  place-items: center;
  flex-shrink: 0;
  color: var(--row-accent, #22d3ee);
  background: color-mix(in srgb, var(--row-accent, #22d3ee) 15%, transparent);
  border: 1px solid color-mix(in srgb, var(--row-accent, #22d3ee) 32%, transparent);
  font-size: 17px;
}

.row-copy {
  flex: 1;
  min-width: 0;
}

.row-title-line {
  display: flex;
  align-items: center;
  gap: 8px;
}

.row-title-line strong {
  color: var(--pal-text-1);
  font-size: 13.5px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.row-group {
  flex-shrink: 0;
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11px;
  color: var(--pal-text-2);
  border: 1px solid var(--pal-border);
}

.row-sub {
  margin: 2px 0 0;
  color: var(--pal-text-2);
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.row-action-hint {
  flex-shrink: 0;
  color: var(--pal-text-3);
  font-size: 12px;
  font-weight: 500;
}

.palette-row.is-active .row-action-hint {
  color: var(--pal-text-1);
}

.palette-empty {
  padding: 28px 16px;
  text-align: center;
  color: var(--pal-text-2);
  font-size: 13px;
}

.palette-footer {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 9px 18px;
  border-top: 1px solid var(--pal-border);
  color: var(--pal-text-3);
  font-size: 12px;
}

.palette-footer kbd {
  display: inline-block;
  margin-right: 4px;
  padding: 1px 6px;
  border-radius: 4px;
  border: 1px solid var(--pal-border);
  background: var(--pal-kbd-bg);
  color: var(--pal-text-2);
  font-size: 11px;
  font-family: inherit;
}

.holo-palette-fade-enter-active,
.holo-palette-fade-leave-active {
  transition: opacity 0.18s ease;
}

.holo-palette-fade-enter-active .holo-palette-modal,
.holo-palette-fade-leave-active .holo-palette-modal {
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.holo-palette-fade-enter-from,
.holo-palette-fade-leave-to {
  opacity: 0;
}

.holo-palette-fade-enter-from .holo-palette-modal,
.holo-palette-fade-leave-to .holo-palette-modal {
  opacity: 0;
  transform: translateY(-10px) scale(0.97);
}
</style>
