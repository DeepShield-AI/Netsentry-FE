<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>系统信息</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-row :gutter="16">
        <el-col :span="12">
          <h4 class="chart-title">CPU 利用率</h4>
          <div ref="cpuRef" class="chart-box" />
        </el-col>
        <el-col :span="12">
          <h4 class="chart-title">内存使用率</h4>
          <div ref="memRef" class="chart-box" />
        </el-col>
      </el-row>
      <el-row :gutter="16" style="margin-top:16px">
        <el-col :span="12">
          <h4 class="chart-title">磁盘使用率</h4>
          <div ref="diskRef" class="chart-box" />
        </el-col>
        <el-col :span="12">
          <h4 class="chart-title">网络吞吐</h4>
          <div ref="netRef" class="chart-box" />
        </el-col>
      </el-row>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import * as echarts from 'echarts'
const loading = ref(false)
const cpuRef = ref<HTMLElement | null>(null)
const memRef = ref<HTMLElement | null>(null)
const diskRef = ref<HTMLElement | null>(null)
const netRef = ref<HTMLElement | null>(null)
let charts: echarts.ECharts[] = []

function makeGauge(el: HTMLElement | null, value: number, label: string, color: string) {
  if (!el) return
  const c = echarts.init(el); charts.push(c)
  c.setOption({
    series: [{ type: 'gauge', startAngle: 200, endAngle: -20, min: 0, max: 100,
      pointer: { show: false }, progress: { show: true, width: 18, itemStyle: { color } },
      axisLine: { lineStyle: { width: 18, color: [[1, '#e8ebf0']] } },
      axisTick: { show: false }, splitLine: { show: false }, axisLabel: { show: false },
      detail: { fontSize: 24, offsetCenter: [0, '20%'], formatter: '{value}%', color },
      title: { offsetCenter: [0, '55%'], fontSize: 13, color: '#666' },
      data: [{ value, name: label }]
    }]
  })
}

function makeLine(el: HTMLElement | null, xData: string[], yData: number[], color: string, unit: string) {
  if (!el) return
  const c = echarts.init(el); charts.push(c)
  c.setOption({
    tooltip: { trigger: 'axis' }, grid: { left: 50, right: 16, top: 16, bottom: 30 },
    xAxis: { type: 'category', data: xData, axisLabel: { fontSize: 10 } },
    yAxis: { type: 'value', axisLabel: { formatter: `{value}${unit}` } },
    series: [{ type: 'line', smooth: true, data: yData, areaStyle: { opacity: 0.15 }, itemStyle: { color } }]
  })
}

async function load() {
  loading.value = true
  try {
    const data = await fetch('/ops/health').then(r => r.json())
    charts.forEach(c => c.dispose()); charts = []
    const cpuPct = data?.system?.cpu_percent || 0
    const memPct = data?.system?.memory_percent || 0
    const diskPct = data?.system?.disk_percent || 0
    makeGauge(cpuRef.value, Math.round(cpuPct), 'CPU', '#5470c6')
    makeGauge(memRef.value, Math.round(memPct), '内存', '#91cc75')
    makeGauge(diskRef.value, Math.round(diskPct), '磁盘', '#fac858')
    // Network throughput from bandwidth samples
    const bw = await fetch('/traffic/bandwidth?seconds=60').then(r => r.json()).catch(() => [])
    const samples: any[] = Array.isArray(bw) ? bw : []
    const xLabels = samples.map((s: any) => new Date(s.ts).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' }))
    const netData = samples.map((s: any) => +(((s.bytes_in || 0) + (s.bytes_out || 0)) * 8 / 1e6).toFixed(1))
    makeLine(netRef.value, xLabels.length ? xLabels : ['--'], netData.length ? netData : [0], '#73c0de', ' Mbps')
  } catch { /* silent */ } finally { loading.value = false }
}

onMounted(() => { load(); window.addEventListener('resize', () => charts.forEach(c => c.resize())) })
onBeforeUnmount(() => { charts.forEach(c => c.dispose()); window.removeEventListener('resize', () => charts.forEach(c => c.resize())) })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-title { font-size: 13px; color: var(--el-text-color-secondary); margin: 0 0 8px; font-weight: 500; }
.chart-box { height: 240px; }
</style>
