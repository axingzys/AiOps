<template>
  <div>
    <div ref="chartElement" class="relation-chart" role="img" aria-label="资源依赖关系图，下面的资源与关系列表提供相同信息" />
    <div class="graph-legend"><span>拖动节点调整位置 · 滚轮缩放 · 点击节点查看身份</span><el-button size="small" @click="renderGraph">重置布局</el-button></div>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import type { ResourceGraph, ResourceRef } from '@/api/resourceExplorer'
import { relationLabel } from '../resourceExplorerModel'

const props = defineProps<{ graph: ResourceGraph }>()
const emit = defineEmits<{ select: [ref: ResourceRef] }>()
const chartElement = ref<HTMLElement>()
let chart: echarts.ECharts | undefined
let observer: ResizeObserver | undefined

const renderGraph = async () => {
  await nextTick()
  if (!chartElement.value) return
  if (!chart) {
    chart = echarts.init(chartElement.value)
    chart.on('click', (params: any) => {
      if (params.dataType === 'node' && params.data?.ref) emit('select', params.data.ref)
    })
  }
  const kinds = [...new Set(props.graph.nodes.map(node => node.ref.kind))]
  chart.setOption({
    animation: false,
    tooltip: { renderMode: 'richText', formatter: (params: any) => params.dataType === 'edge' ? relationLabel(params.data.relation) : `${params.data.ref.kind}\n${params.data.ref.namespace || '集群级'} / ${params.data.ref.name}` },
    series: [{
      type: 'graph', layout: 'force', roam: true, draggable: true,
      force: { repulsion: 240, edgeLength: [95, 150], gravity: 0.1 },
      categories: kinds.map(name => ({ name })),
      data: props.graph.nodes.map(node => ({ id: node.id, name: node.ref.name, ref: node.ref, category: kinds.indexOf(node.ref.kind), symbolSize: 35 })),
      links: props.graph.edges.map(edge => ({ ...edge, value: relationLabel(edge.relation) })),
      label: { show: true, position: 'bottom', fontSize: 11, width: 135, overflow: 'truncate' },
      edgeSymbol: ['none', 'arrow'], edgeSymbolSize: 7,
      lineStyle: { width: 1.5, color: '#a3a3a3', curveness: 0.08 },
      emphasis: { focus: 'adjacency', lineStyle: { width: 3 } }
    }]
  }, true)
  chart.resize()
}

watch(() => props.graph, renderGraph)
onMounted(() => {
  void renderGraph()
  if (typeof ResizeObserver !== 'undefined' && chartElement.value) {
    observer = new ResizeObserver(() => chart?.resize())
    observer.observe(chartElement.value)
  }
})
onBeforeUnmount(() => { observer?.disconnect(); chart?.dispose(); chart = undefined })
</script>

<style scoped>
.relation-chart { width: 100%; height: 440px; border: 1px solid #e5e7eb; border-radius: 8px; background: #fafafa; }
.graph-legend { display: flex; justify-content: space-between; align-items: center; gap: 12px; color: #6b7280; font-size: 12px; margin: 10px 0 20px; }
@media (max-width: 640px) { .relation-chart { height: 330px; } }
</style>
