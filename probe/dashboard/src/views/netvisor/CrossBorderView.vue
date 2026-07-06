<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>跨境监测</span></div></template>
      <el-row :gutter="16">
        <el-col :span="14"><div ref="chartRef" class="chart-box" /></el-col>
        <el-col :span="10"><div ref="pieRef" class="chart-box" /></el-col>
      </el-row>
      <el-table :data="items" stripe size="small" style="margin-top:12px" max-height="300">
        <el-table-column prop="dest_country" label="目的国家" min-width="100" />
        <el-table-column prop="protocol" label="协议" min-width="80" />
        <el-table-column prop="connections" label="连接数" sortable min-width="80" />
        <el-table-column prop="bytes" label="流量" sortable min-width="100" />
        <el-table-column prop="users" label="用户数" sortable min-width="80" />
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import * as echarts from 'echarts'

const chartRef = ref<HTMLElement | null>(null)
const pieRef = ref<HTMLElement | null>(null)
let charts: echarts.ECharts[] = []
const items = ref([
  { dest_country: '美国', protocol: 'HTTPS', connections: 1250, bytes: '12.5 GB', users: 28 },
  { dest_country: '日本', protocol: 'HTTPS', connections: 680, bytes: '5.2 GB', users: 15 },
  { dest_country: '新加坡', protocol: 'HTTPS', connections: 420, bytes: '3.8 GB', users: 12 },
  { dest_country: '德国', protocol: 'HTTPS', connections: 280, bytes: '2.1 GB', users: 8 },
  { dest_country: '韩国', protocol: 'HTTP', connections: 150, bytes: '1.2 GB', users: 5 },
])

function render() {
  charts.forEach(c => c.dispose()); charts = []
  if (chartRef.value) {
    const c = echarts.init(chartRef.value); charts.push(c)
    c.setOption({ tooltip: { trigger: 'axis' }, grid: { left: 60, right: 16, top: 20, bottom: 30 },
      xAxis: { type: 'category', data: ['00:00','04:00','08:00','12:00','16:00','20:00'] },
      yAxis: { type: 'value', name: '连接数' },
      series: [{ type: 'line', smooth: true, areaStyle: { opacity: 0.2 }, data: [120,45,30,580,420,250], itemStyle: { color: '#5470c6' } }] })
  }
  if (pieRef.value) {
    const c = echarts.init(pieRef.value); charts.push(c)
    c.setOption({ tooltip: { trigger: 'item' }, series: [{ type: 'pie', radius: ['35%','65%'],
      data: [{ value: 45, name: '美国' },{ value: 24, name: '日本' },{ value: 15, name: '新加坡' },{ value: 10, name: '德国' },{ value: 6, name: '其他' }] }] })
  }
}

onMounted(() => { render(); window.addEventListener('resize', render) })
onBeforeUnmount(() => { charts.forEach(c => c.dispose()); window.removeEventListener('resize', render) })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-box { height: 260px; }
</style>
