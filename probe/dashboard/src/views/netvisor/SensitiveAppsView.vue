<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>敏感应用监测</span></div></template>
      <el-row :gutter="16">
        <el-col :span="12"><div ref="trendRef" class="chart-box" /></el-col>
        <el-col :span="12"><div ref="pieRef" class="chart-box" /></el-col>
      </el-row>
      <el-table :data="items" stripe size="small" style="margin-top:12px" max-height="300">
        <el-table-column prop="app" label="应用名称" min-width="120" />
        <el-table-column prop="category" label="类别" min-width="100" />
        <el-table-column prop="users" label="使用人数" sortable min-width="80" />
        <el-table-column prop="bytes" label="流量" sortable min-width="100" />
        <el-table-column prop="risk" label="风险等级" width="90">
          <template #default="{ row }"><el-tag :type="row.risk === '高' ? 'danger' : row.risk === '中' ? 'warning' : 'info'" size="small">{{ row.risk }}</el-tag></template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import * as echarts from 'echarts'

const trendRef = ref<HTMLElement | null>(null)
const pieRef = ref<HTMLElement | null>(null)
let charts: echarts.ECharts[] = []
const items = ref([
  { app: 'Telegram', category: '即时通讯', users: 12, bytes: '2.3 GB', risk: '高' },
  { app: 'WhatsApp', category: '即时通讯', users: 8, bytes: '1.1 GB', risk: '中' },
  { app: 'Tor Browser', category: '匿名代理', users: 3, bytes: '580 MB', risk: '高' },
  { app: 'VPN Gate', category: 'VPN', users: 5, bytes: '890 MB', risk: '高' },
  { app: 'Dropbox', category: '云存储', users: 15, bytes: '3.2 GB', risk: '中' },
])

function render() {
  charts.forEach(c => c.dispose()); charts = []
  const x = ['00:00','04:00','08:00','12:00','16:00','20:00']
  if (trendRef.value) {
    const c = echarts.init(trendRef.value); charts.push(c)
    c.setOption({ tooltip: { trigger: 'axis' }, grid: { left: 50, right: 16, top: 16, bottom: 30 }, legend: { top: 0 },
      xAxis: { type: 'category', data: x }, yAxis: { type: 'value', name: '会话数' },
      series: [
        { name: '即时通讯', type: 'line', smooth: true, data: [5,2,1,8,12,6], itemStyle: { color: '#ee6666' } },
        { name: 'VPN/代理', type: 'line', smooth: true, data: [3,1,0,4,5,2], itemStyle: { color: '#fac858' } },
        { name: '云存储', type: 'line', smooth: true, data: [8,3,2,15,18,10], itemStyle: { color: '#5470c6' } },
      ] })
  }
  if (pieRef.value) {
    const c = echarts.init(pieRef.value); charts.push(c)
    c.setOption({ tooltip: { trigger: 'item' }, series: [{ type: 'pie', radius: ['35%','65%'],
      data: [{ value: 45, name: '即时通讯' },{ value: 25, name: 'VPN/代理' },{ value: 30, name: '云存储' }] }] })
  }
}

onMounted(() => { render(); window.addEventListener('resize', render) })
onBeforeUnmount(() => { charts.forEach(c => c.dispose()); window.removeEventListener('resize', render) })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-box { height: 260px; }
</style>
