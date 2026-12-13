<template>
  <section v-if="groups.length" class="quick-facets" aria-label="已加载日志字段分布">
    <div class="facets-bar">
      <button
        type="button"
        class="facets-toggle"
        :aria-expanded="expanded"
        @click="expanded = !expanded"
      >
        <span class="facets-badge">分布速览</span>
        <span v-if="topPodSummary" class="facets-highlight">{{ topPodSummary }}</span>
        <span class="facets-chevron">{{ expanded ? '收起' : '展开字段占比' }}</span>
      </button>
      <div v-if="!expanded && topPodBuckets.length > 1" class="facets-inline-pods">
        <span v-for="bucket in topPodBuckets.slice(0, 3)" :key="bucket.value" class="facet-pill compact">
          <span class="facet-val" :title="bucket.value">{{ bucket.value }}</span>
          <strong class="facet-cnt">{{ bucket.percentage }}%</strong>
          <button
            v-if="bucket.filter && !disabled"
            type="button"
            class="facet-act"
            :aria-label="`仅看 Pod ${bucket.value}`"
            title="仅看此 Pod"
            @click="applyFilter(bucket.filter, 'eq')"
          >+</button>
          <button
            v-if="bucket.filter && !disabled"
            type="button"
            class="facet-act exclude"
            :aria-label="`排除 Pod ${bucket.value}`"
            title="排除此 Pod"
            @click="applyFilter(bucket.filter, 'neq')"
          >−</button>
        </span>
      </div>
    </div>

    <div v-if="expanded" class="facets-grid">
      <div v-for="group in groups" :key="group.key" class="facet-group">
        <span class="facet-group-label">{{ group.label }}</span>
        <div class="facet-buckets">
          <span v-for="bucket in group.buckets" :key="bucket.value" class="facet-pill">
            <span class="facet-val" :title="bucket.value">{{ bucket.value }}</span>
            <strong class="facet-cnt">{{ bucket.count }} ({{ bucket.percentage }}%)</strong>
            <template v-if="bucket.filter">
              <button
                type="button"
                class="facet-act"
                :disabled="disabled"
                :aria-label="`仅看 ${group.label} ${bucket.value}`"
                title="仅看此值"
                @click="applyFilter(bucket.filter, 'eq')"
              >+</button>
              <button
                type="button"
                class="facet-act exclude"
                :disabled="disabled"
                :aria-label="`排除 ${group.label} ${bucket.value}`"
                title="排除此值"
                @click="applyFilter(bucket.filter, 'neq')"
              >−</button>
            </template>
          </span>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import type { LoggingFieldFilter, LoggingLogLine } from '@/api/kubernetes'
import { computeLoadedLogFacets } from './loggingEnhancements'

const props = defineProps<{
  lines: LoggingLogLine[]
  disabled?: boolean
}>()

const emit = defineEmits<{
  filter: [filter: LoggingFieldFilter]
}>()

const expanded = ref(false)
const groups = computed(() => computeLoadedLogFacets(props.lines, 5))
const topPodBuckets = computed(() => groups.value.find(g => g.key === 'pod')?.buckets || [])
const topPodSummary = computed(() => {
  const first = topPodBuckets.value[0]
  if (!first) return ''
  return `Top Pod: ${first.value} (${first.count} 条 · ${first.percentage}%)`
})

function applyFilter(base: LoggingFieldFilter, operator: LoggingFieldFilter['operator']) {
  if (props.disabled) return
  emit('filter', { ...base, operator })
}
</script>

<style scoped>
.quick-facets {
  border-bottom: 1px solid #263244;
  background: #141c28;
  color: #dbe4f2;
  font-size: 12px;
}
.facets-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 6px 14px;
}
.facets-toggle {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-height: 26px;
  padding: 2px 8px;
  border: 1px solid #3c4b63;
  border-radius: 5px;
  background: #1c2636;
  color: #e2eaf7;
  font: inherit;
  cursor: pointer;
}
.facets-toggle:hover {
  background: #263348;
  border-color: #5b7092;
}
.facets-toggle:focus-visible,
.facet-act:focus-visible {
  outline: 2px solid #9ec5fe;
  outline-offset: 1px;
}
.facets-badge {
  font-weight: 600;
  color: #9ec5fe;
}
.facets-highlight {
  color: #dbe4f2;
  max-width: 320px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.facets-chevron {
  color: #b4c2d8;
  font-size: 11px;
}
.facets-inline-pods {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}
.facets-grid {
  display: grid;
  gap: 7px;
  padding: 4px 14px 10px;
}
.facet-group {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 6px 10px;
}
.facet-group-label {
  min-width: 56px;
  font-weight: 600;
  color: #b8c6dc;
}
.facet-buckets {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  flex: 1;
  min-width: 0;
}
.facet-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 100%;
  padding: 2px 7px;
  border: 1px solid #35445c;
  border-radius: 5px;
  background: #1b2535;
  color: #e3ebf7;
}
.facet-pill.compact {
  padding: 1px 6px;
}
.facet-val {
  max-width: 210px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: ui-monospace, SFMono-Regular, Consolas, monospace;
}
.facet-cnt {
  color: #b7c6dd;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.facet-act {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 20px;
  min-height: 20px;
  padding: 0 4px;
  border: 1px solid #485b78;
  border-radius: 4px;
  background: #233044;
  color: #a6cbff;
  font: inherit;
  font-weight: 700;
  line-height: 1;
  cursor: pointer;
}
.facet-act.exclude {
  color: #ffb4b8;
}
.facet-act:hover:not(:disabled) {
  background: #30425e;
  color: #ffffff;
}
.facet-act:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
</style>
