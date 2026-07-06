<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>证书分析</span></div></template>
      <el-row :gutter="16">
        <el-col :span="8"><div ref="pieRef" class="chart-box" /></el-col>
        <el-col :span="16"><div ref="barRef" class="chart-box" /></el-col>
      </el-row>
      <el-table :data="items" stripe size="small" style="margin-top:12px" max-height="300">
        <el-table-column prop="domain" label="域名" min-width="180" show-overflow-tooltip />
        <el-table-column prop="issuer" label="颁发机构" min-width="140" show-overflow-tooltip />
        <el-table-column prop="valid_from" label="有效期起" min-width="100" />
        <el-table-column prop="valid_to" label="有效期止" min-width="100" />
        <el-table-column prop="status" label="状态" width="80">
          <template #default="{ row }"><el-tag :type="row.status === 'valid' ? 'success' : 'danger'" size="small">{{ row.status === 'valid' ? '正常' : '异常' }}</el-tag></template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import * as echarts from 'echarts'

const pieRef = ref<HTMLElement | null>(null)
const barRef = ref<HTMLElement | null>(null)
let charts: echarts.ECharts[] = []

const items = ref([
  { domain: '*.google.com', issuer: 'GTS CA 1C3', valid_from: '2024-01-15', valid_to: '2025-04-09', status: 'valid' },
  { domain: '*.github.com', issuer: 'DigiCert', valid_from: '2024-03-12', valid_to: '2025-03-12', status: 'valid' },
  { domain: 'expired.example.com', issuer: "Let's Encrypt", valid_from: '2023-01-01', valid_to: '2023-04-01', status: 'expired' },
  { domain: '*.cloudflare.com', issuer: 'DigiCert', valid_from: '2024-06-01', valid_to: '2025-06-01', status: 'valid' },
  { domain: 'self-signed.local', issuer: 'Self', valid_from: '2024-01-01', valid_to: '2034-01-01', status: 'self_signed' },
])

function render() {
  charts.forEach(c => c.dispose()); charts = []
  if (pieRef.value) {
    const c = echarts.init(pieRef.value); charts.push(c)
    c.setOption({ tooltip: { trigger: 'item' }, series: [{ type: 'pie', radius: ['40%','70%'],
      data: [{ value: 82, name: '正常', itemStyle: { color: '#91cc75' } }, { value: 12, name: '即将过期', itemStyle: { color: '#fac858' } }, { value: 6, name: '已过期/异常', itemStyle: { color: '#ee6666' } }] }] })
  }
  if (barRef.value) {
    const c = echarts.init(barRef.value); charts.push(c)
    c.setOption({ tooltip: { trigger: 'axis' }, grid: { left: 100, right: 20, top: 20, bottom: 30 },
      xAxis: { type: 'value' }, yAxis: { type: 'category', data: ['DigiCert','GTS CA','Let\'s Encrypt','Sectigo','Other'] },
      series: [{ type: 'bar', data: [35, 28, 18, 12, 7], itemStyle: { color: '#5470c6' } }] })
  }
}

onMounted(() => { render(); window.addEventListener('resize', render) })
onBeforeUnmount(() => { charts.forEach(c => c.dispose()); window.removeEventListener('resize', render) })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-box { height: 260px; }
</style>
