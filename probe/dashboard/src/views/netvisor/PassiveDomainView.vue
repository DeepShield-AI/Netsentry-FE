<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>被动域名</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <div ref="chartRef" class="chart-box" />
      <el-table :data="items" stripe size="small" style="margin-top:12px" max-height="300">
        <el-table-column type="index" width="50" />
        <el-table-column prop="domain" label="域名" min-width="200" show-overflow-tooltip />
        <el-table-column prop="sessions" label="会话数" sortable min-width="80" />
        <el-table-column prop="bytes" label="流量" sortable min-width="100">
          <template #default="{ row }">{{ fmtBytes(row.bytes || 0) }}</template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import * as echarts from 'echarts'
import { fmtBytes } from './api'

const loading = ref(false)
const chartRef = ref<HTMLElement | null>(null)
let chart: echarts.ECharts | null = null
const items = ref<any[]>([])

async function load() {
  loading.value = true
  try {
    const data = await fetch('/traffic/top-domains?n=30').then(r => r.json())
    const arr: any[] = Array.isArray(data) ? data : []
    items.value = arr.map(e => ({ domain: e.key, sessions: e.sessions || 0, bytes: e.bytes || 0 }))
    render()
  } catch { items.value = [] } finally { loading.value = false }
}

function render() {
  if (!chartRef.value) return
  if (!chart) chart = echarts.init(chartRef.value)
  const top20 = items.value.slice(0, 20)
  chart.setOption({
    tooltip: { trigger: 'axis' },
    grid: { left: 140, right: 20, top: 10, bottom: 30 },
    xAxis: { type: 'value' },
    yAxis: { type: 'category', data: top20.map(d => d.domain).reverse(), axisLabel: { fontSize: 10, width: 120, overflow: 'truncate' } },
    series: [{ type: 'bar', data: top20.map(d => d.sessions).reverse(), itemStyle: { color: '#5470c6' } }]
  })
}

onMounted(() => { load(); window.addEventListener('resize', render) })
onBeforeUnmount(() => { chart?.dispose(); window.removeEventListener('resize', render) })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-box { height: 400px; }
</style>
