<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>流量统计</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <div ref="chartRef" class="chart-box" />
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import * as echarts from 'echarts'

const loading = ref(false)
const chartRef = ref<HTMLElement | null>(null)
let chart: echarts.ECharts | null = null

async function load() {
  loading.value = true
  try {
    const data = await fetch('/traffic/bandwidth?seconds=300').then(r => r.json())
    const samples: any[] = Array.isArray(data) ? data : []
    render(samples)
  } catch { render([]) } finally { loading.value = false }
}

function render(samples: any[]) {
  if (!chartRef.value) return
  if (!chart) chart = echarts.init(chartRef.value)
  const xData = samples.map(s => new Date(s.ts).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' }))
  const inData = samples.map(s => +((s.bytes_in || 0) * 8 / 1000).toFixed(1))
  const outData = samples.map(s => +((s.bytes_out || 0) * 8 / 1000).toFixed(1))
  chart.setOption({
    tooltip: { trigger: 'axis' }, legend: { data: ['入站', '出站'], top: 0 },
    grid: { left: 60, right: 20, top: 30, bottom: 30 },
    xAxis: { type: 'category', data: xData, axisLabel: { fontSize: 10 } },
    yAxis: { type: 'value', name: 'Kbps', nameTextStyle: { fontSize: 10 } },
    series: [
      { name: '入站', type: 'line', smooth: true, data: inData, areaStyle: { opacity: 0.15 }, itemStyle: { color: '#5470c6' } },
      { name: '出站', type: 'line', smooth: true, data: outData, areaStyle: { opacity: 0.15 }, itemStyle: { color: '#91cc75' } },
    ],
  })
}

onMounted(() => { load(); window.addEventListener('resize', () => chart?.resize()) })
onBeforeUnmount(() => { chart?.dispose() })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-box { height: 400px; }
</style>
