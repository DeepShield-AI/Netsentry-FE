<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>流量概况</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-row :gutter="16" class="kpi-row">
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">总流量</div><div class="kpi-value">{{ fmtBytes(kpi.totalBytes) }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">总包数</div><div class="kpi-value">{{ fmtNum(kpi.totalPackets) }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">当前速率</div><div class="kpi-value">{{ fmtBps(kpi.currentBps) }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">活跃连接</div><div class="kpi-value">{{ fmtNum(kpi.activeConns) }}</div></div></el-col>
      </el-row>
      <h4 class="chart-title">流量趋势</h4>
      <div ref="chartRef" class="chart-box" />
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import * as echarts from 'echarts'
import { fmtBytes, fmtNum, fmtBps } from './api'

const loading = ref(false)
const chartRef = ref<HTMLElement | null>(null)
let chart: echarts.ECharts | null = null

const kpi = ref({ totalBytes: 0, totalPackets: 0, currentBps: 0, activeConns: 0 })

async function load() {
  loading.value = true
  try {
    const [bwResp, statsResp] = await Promise.all([
      fetch('/traffic/bandwidth?seconds=300').then(r => r.json()),
      fetch('/stats').then(r => r.json()),
    ])
    const samples: any[] = Array.isArray(bwResp) ? bwResp : []
    const totalBytes = samples.reduce((s, p) => s + (p.bytes_in || 0) + (p.bytes_out || 0), 0)
    const totalPkts = samples.reduce((s, p) => s + (p.pkts_in || 0) + (p.pkts_out || 0), 0)
    const last = samples.length ? samples[samples.length - 1] : null
    const currentBps = last ? ((last.bytes_in || 0) + (last.bytes_out || 0)) * 8 : 0
    kpi.value = {
      totalBytes: statsResp?.total_bytes || totalBytes,
      totalPackets: statsResp?.total_packets || totalPkts,
      currentBps,
      activeConns: statsResp?.active_flows || 0,
    }
    renderChart(samples)
  } catch { /* silent */ } finally { loading.value = false }
}

function renderChart(samples: any[]) {
  if (!chartRef.value) return
  if (!chart) chart = echarts.init(chartRef.value)
  const xData = samples.map((p: any) => new Date(p.ts).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' }))
  const yData = samples.map((p: any) => +(((p.bytes_in || 0) + (p.bytes_out || 0)) * 8 / 1000).toFixed(1))
  chart.setOption({
    tooltip: { trigger: 'axis' },
    grid: { left: 60, right: 20, top: 20, bottom: 30 },
    xAxis: { type: 'category', data: xData, axisLabel: { fontSize: 10 } },
    yAxis: { type: 'value', name: 'Kbps', nameTextStyle: { fontSize: 10 } },
    series: [{ type: 'line', data: yData, smooth: true, areaStyle: { opacity: 0.2 }, itemStyle: { color: '#5470c6' } }],
  })
}

onMounted(() => { load(); window.addEventListener('resize', () => chart?.resize()) })
onBeforeUnmount(() => { chart?.dispose(); window.removeEventListener('resize', () => chart?.resize()) })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.kpi-row { margin-bottom: 16px; }
.kpi-card { background: var(--el-fill-color-light); border-radius: 8px; padding: 16px; text-align: center; }
.kpi-label { font-size: 12px; color: var(--el-text-color-secondary); }
.kpi-value { font-size: 20px; font-weight: 600; margin-top: 4px; }
.chart-title { font-size: 13px; color: var(--el-text-color-secondary); margin: 0 0 8px; font-weight: 500; }
.chart-box { height: 300px; }
</style>
