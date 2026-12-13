<template>
  <section class="holo-panel launchpad-ribbon" aria-label="磁吸快捷启动坞">
    <div class="ribbon-head">
      <div class="panel-title-wrap">
        <span class="dock-spark" aria-hidden="true" />
        <h2>快捷启动坞</h2>
        <span class="panel-hint">点击星标自动置顶 · 覆盖个人已授权高频工作台</span>
      </div>
      <button
        type="button"
        class="palette-btn"
        @click="emit('open-palette')"
      >
        <span>全息指令搜索</span>
        <kbd>{{ isMac ? '⌘K' : 'Ctrl K' }}</kbd>
      </button>
    </div>

    <TransitionGroup
      v-if="items.length"
      name="dock-flip"
      tag="div"
      class="launchpad-grid"
    >
      <div
        v-for="item in items"
        :key="item.key"
        class="dock-tile"
        :class="{ 'is-pinned': item.pinned }"
        :style="{ '--tile-accent': item.accent }"
        :title="`${item.title} — ${item.subtitle}`"
        tabindex="0"
        role="button"
        @click="emit('navigate', item.path)"
        @keydown.enter.prevent="emit('navigate', item.path)"
      >
        <div class="dock-icon">
          <el-icon><component :is="resolveIcon(item.iconName)" /></el-icon>
        </div>
        <strong class="dock-title">{{ item.title }}</strong>
        <button
          type="button"
          class="pin-toggle"
          :class="{ 'is-on': item.pinned }"
          :title="item.pinned ? '取消置顶' : '星标置顶到首位'"
          :aria-label="item.pinned ? `取消置顶 ${item.title}` : `置顶 ${item.title}`"
          @click.stop="emit('toggle-pin', item.key)"
        >
          <el-icon><StarFilled v-if="item.pinned" /><Star v-else /></el-icon>
        </button>
      </div>
    </TransitionGroup>
    <p v-else class="side-empty">暂无已授权快捷模块</p>
  </section>
</template>

<script setup lang="ts">
import type { Component } from 'vue'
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
  OfficeBuilding,
  Promotion,
  Share,
  Star,
  StarFilled
} from '@element-plus/icons-vue'
import type { QuickLaunchItem } from './dashboardModel'

defineProps<{
  items: QuickLaunchItem[]
}>()

const emit = defineEmits<{
  navigate: [path: string]
  'toggle-pin': [key: string]
  'open-palette': []
}>()

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/i.test(navigator.platform || '')

const iconMap: Record<string, Component> = {
  Monitor,
  DataBoard,
  MagicStick,
  OfficeBuilding,
  DocumentChecked,
  Share,
  Compass,
  Connection,
  Coin,
  Promotion,
  Lock,
  Key
}

function resolveIcon(name: string): Component {
  return iconMap[name] || Monitor
}
</script>

<style scoped>
.holo-panel.launchpad-ribbon {
  border-radius: 13px;
  border: 1px solid var(--deck-border);
  background: var(--deck-surface);
  box-shadow: var(--deck-shadow);
  padding: 10px 14px 11px;
}

.ribbon-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 9px;
}

.panel-title-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.dock-spark {
  width: 7px;
  height: 7px;
  border-radius: 2px;
  transform: rotate(45deg);
  background: var(--deck-gold);
  box-shadow: 0 0 8px rgb(212 175 55 / 65%);
}

.panel-title-wrap h2 {
  margin: 0;
  color: var(--deck-text-1);
  font-size: 13.5px;
  font-weight: 700;
}

.panel-hint {
  color: var(--deck-text-3);
  font-size: 11.5px;
}

.palette-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 9px;
  border: 1px solid var(--deck-border);
  border-radius: 7px;
  background: var(--deck-surface-elevated);
  color: var(--deck-text-2);
  font-size: 11.5px;
  cursor: pointer;
  transition: border-color 0.16s ease, color 0.16s ease;
}

.palette-btn:hover {
  border-color: var(--deck-cyan);
  color: var(--deck-text-1);
}

.palette-btn kbd {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 10.5px;
  color: var(--deck-gold);
}

/* --- Effect 8: Zero-Truncation Full-Width Magnetic Quick Launch Dock --- */
.launchpad-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(154px, 1fr));
  gap: 8px;
}

@media (min-width: 1200px) and (max-width: 2120px) {
  .launchpad-grid {
    grid-template-columns: repeat(6, minmax(0, 1fr));
  }
}

.dock-tile {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 40px;
  padding: 0 8px 0 9px;
  border-radius: 9px;
  border: 1px solid var(--deck-border);
  background: var(--deck-surface-elevated);
  cursor: pointer;
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), border-color 0.18s ease, box-shadow 0.18s ease;
}

.dock-tile:hover {
  transform: translateY(-2px);
  border-color: var(--tile-accent);
  box-shadow: 0 8px 18px -8px color-mix(in srgb, var(--tile-accent) 50%, transparent);
}

.dock-tile.is-pinned {
  border-color: color-mix(in srgb, var(--deck-gold) 42%, var(--deck-border));
}

.dock-icon {
  width: 26px;
  height: 26px;
  flex: none;
  display: grid;
  place-items: center;
  border-radius: 7px;
  background: color-mix(in srgb, var(--tile-accent) 16%, transparent);
  color: var(--tile-accent);
  font-size: 14.5px;
  transition: transform 0.18s ease;
}

.dock-tile:hover .dock-icon {
  transform: scale(1.08);
}

.dock-title {
  flex: 1;
  min-width: 0;
  color: var(--deck-text-1);
  font-size: 12.5px;
  font-weight: 650;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.pin-toggle {
  flex: none;
  width: 20px;
  height: 20px;
  padding: 0;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--deck-text-3);
  opacity: 0;
  cursor: pointer;
  display: grid;
  place-items: center;
  font-size: 12px;
  transition: opacity 0.15s ease, color 0.15s ease;
}

.dock-tile:hover .pin-toggle,
.pin-toggle.is-on {
  opacity: 1;
}

.pin-toggle.is-on {
  color: var(--deck-gold);
}

.dock-flip-move {
  transition: transform 0.3s cubic-bezier(0.22, 1, 0.36, 1);
}

.side-empty {
  margin: 0;
  padding: 8px 4px;
  color: var(--deck-text-3);
  font-size: 12px;
}
</style>
