<template>
  <section class="query-library" :aria-label="title" :aria-busy="loading">
    <header>
      <div><h2>{{ title }}</h2><p>{{ kind === 'saved' ? '保存常用筛选条件，使用时保留收藏的时间范围。' : '恢复历史条件后可再次查询当时的固定时间范围。' }}</p></div>
      <span>{{ visibleEntries.length }} / {{ entries.length }} 条</span>
    </header>
    <div class="library-search">
      <label :for="`${kind}-query-search`">搜索{{ title }}</label>
      <input :id="`${kind}-query-search`" v-model="search" type="search" placeholder="名称、资源、关键词或字段" maxlength="256" />
      <button v-if="search" type="button" @click="search = ''">清除搜索</button>
    </div>
    <p v-if="error" class="library-error" role="alert">{{ error }} <button type="button" :disabled="loading" @click="emit('retry')">重试</button></p>
    <ul v-if="visibleEntries.length" class="library-list">
      <li v-for="entry in visibleEntries" :key="entry.id">
        <div class="library-main">
          <h3>{{ entry.title }}</h3><p>{{ entry.target }}</p>
          <p class="library-range">{{ entry.range }}</p>
          <details v-if="entry.criteria.length">
            <summary>查看筛选条件（{{ entry.criteria.length }} 项）</summary>
            <ul><li v-for="(criterion, index) in entry.criteria" :key="index">{{ criterion }}</li></ul>
          </details>
          <p class="library-metadata"><time>{{ entry.time }}</time><template v-if="entry.history"> · {{ entry.history.resultLines }} 行 · {{ entry.history.durationMs }} ms</template></p>
        </div>
        <div class="library-actions">
          <button type="button" :disabled="loading || !entry.restorable" @click="restore(entry)">{{ kind === 'saved' ? '使用条件' : '恢复条件' }}</button>
          <button v-if="entry.saved" type="button" :disabled="loading || Boolean(removingId)" @click="emit('remove', entry.saved)">{{ removingId === entry.id ? '正在删除…' : '删除' }}</button>
        </div>
      </li>
    </ul>
    <p v-else class="library-empty" role="status">{{ loading ? '正在加载…' : search ? '没有匹配的记录，试试资源名称或清除搜索。' : kind === 'saved' ? '暂无收藏，查询后可保存常用条件。' : '暂无查询历史。' }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { LoggingHistoryItem, LoggingSavedQueryItem } from '@/api/kubernetes'
import { contextFromSavedLoggingQuery, formatLoggingLibraryTime, loggingHistoryAction, loggingHistoryDescription, loggingLibraryTarget, loggingQueryCriteria, loggingRangeDescription } from './loggingQueryLibrary'
const props = defineProps<{ kind: 'saved' | 'history'; saved?: LoggingSavedQueryItem[]; history?: LoggingHistoryItem[]; loading?: boolean; error?: string; removingId?: string }>()
const emit = defineEmits<{ 'restore-saved': [LoggingSavedQueryItem]; 'restore-history': [LoggingHistoryItem]; remove: [LoggingSavedQueryItem]; retry: [] }>()
const search = ref('')
const title = computed(() => props.kind === 'saved' ? '收藏查询' : '查询历史')
type Entry = { id: string; title: string; target: string; criteria: string[]; range: string; time: string; restorable: boolean; saved?: LoggingSavedQueryItem; history?: LoggingHistoryItem }
const entries = computed<Entry[]>(() => props.kind === 'saved'
  ? (props.saved || []).map(item => {
    const context = contextFromSavedLoggingQuery(item)
    return { id: item.queryId, title: item.name, target: loggingLibraryTarget(item), criteria: loggingQueryCriteria(context), range: loggingRangeDescription(context), time: formatLoggingLibraryTime(item.updatedAt), restorable: true, saved: item }
  })
  : (props.history || []).map(item => {
    const description = loggingHistoryDescription(item)
    return { id: item.queryId, title: loggingHistoryAction(item.action), target: loggingLibraryTarget(item), criteria: description.criteria, range: description.range, time: formatLoggingLibraryTime(item.createdAt), restorable: Boolean(description.context), history: item }
  }))
const visibleEntries = computed(() => {
  const value = search.value.trim().toLocaleLowerCase()
  return value ? entries.value.filter(entry => [entry.title, entry.target, entry.range, ...entry.criteria].join(' ').toLocaleLowerCase().includes(value)) : entries.value
})
function restore(entry: Entry) {
  if (entry.saved) emit('restore-saved', entry.saved)
  else if (entry.history && entry.restorable) emit('restore-history', entry.history)
}
watch(() => props.kind, () => { search.value = '' })
</script>

<style scoped>
.query-library { background: #fff; border: 1px solid #dce3ed; border-radius: 10px; overflow: hidden; min-width: 0; color: #334155; }
header { display: flex; justify-content: space-between; align-items: center; gap: 16px; padding: 18px 20px; border-bottom: 1px solid #e6ebf2; }
h2 { margin: 0; font-size: 16px; color: #243044; }
header p, .library-metadata { font-size: 12px; color: #526176; }
header > span { white-space: nowrap; font-size: 12px; }
.library-search { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; padding: 14px 20px; background: #f8fafc; }
.library-search label { font-size: 12px; }
.library-search input { flex: 1; min-width: 140px; max-width: 520px; min-height: 34px; box-sizing: border-box; border: 1px solid #aab7c9; border-radius: 6px; padding: 6px 10px; background: #fff; color: #243044; }
.library-search input::placeholder { color: #637087; }
button { min-height: 32px; padding: 5px 10px; border: 1px solid #aab7c9; border-radius: 6px; color: #334155; background: #fff; cursor: pointer; }
button:hover { background: #edf2f7; }
button:disabled { opacity: .5; cursor: not-allowed; }
:focus-visible { outline: 2px solid #8a6423; outline-offset: 2px; }
.library-list { list-style: none; margin: 0; padding: 0; }
.library-list > li { display: flex; gap: 20px; align-items: start; justify-content: space-between; padding: 18px 20px; border-top: 1px solid #e6ebf2; }
.library-main { min-width: 0; overflow-wrap: anywhere; }
h3 { margin: 0 0 7px; font-size: 14px; color: #243044; }
.library-main p { margin: 5px 0; font-size: 12px; line-height: 1.6; }
.library-range { color: #435771; }
details { margin: 8px 0; font-size: 12px; }
summary { cursor: pointer; width: fit-content; min-height: 26px; }
details ul { padding-left: 20px; line-height: 1.8; }
.library-actions { display: flex; gap: 8px; flex-shrink: 0; flex-wrap: wrap; }
.library-error { margin: 14px 20px; color: #b42318; }
.library-empty { text-align: center; padding: 40px 20px; color: #526176; }
@media (max-width: 600px) { header { align-items: start; } .library-list > li { flex-direction: column; gap: 12px; } .library-search input { min-width: 0; width: 100%; max-width: none; flex-basis: 100%; } .library-actions button { min-height: 36px; } }
</style>
