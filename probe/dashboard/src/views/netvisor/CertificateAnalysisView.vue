<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>证书分析</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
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
import { Refresh } from '@element-plus/icons-vue'
import * as echarts from 'echarts'

const loading = ref(false)
const pieRef = ref<HTMLElement | null>(null)
const barRef = ref<HTMLElement | null>(null)
let charts: echarts.ECharts[] = []

const items = ref<any[]>([])

async function load() {
  loading.value = true
  try {
    const data = await fetch('/recent/tls?n=200').then(r => r.json())
    const arr: any[] = Array.isArray(data) ? data : []
    // Deduplicate by SNI and aggregate
    const sniMap: Record<string, any> = {}
    arr.forEach(r => {
      const sni = r.sni || r.server_name || 'unknown'
      if (!sniMap[sni]) sniMap[sni] = { domain: sni, issuer: r.issuer || r.cert_issuer || '-', valid_from: '-', valid_to: '-', status: 'valid', count: 0 }
      sniMap[sni].count++
    })
    items.value = Object.values(sniMap).sort((a: any, b: any) => b.count - a.count)
    renderCharts()
  } catch { items.value = [] } finally { loading.value = false }
}

function renderCharts() {
  charts.forEach(c => c.dispose()); charts = []
  const top10 = items.value.slice(0, 10)
  const COLORS = ['#5470c6','#91cc75','#fac858','#ee6666','#73c0de','#3ba272','#fc8452','#9a60b4','#ea7ccc','#ff9f7f']
  if (pieRef.value && top10.length) {
    const c = echarts.init(pieRef.value); charts.push(c)
    c.setOption({ tooltip: { trigger: 'item' }, series: [{ type: 'pie', radius: ['40%','70%'],
      data: top10.map((d: any, i: number) => ({ name: d.domain, value: d.count, itemStyle: { color: COLORS[i % COLORS.length] } })) }] })
  }
  if (barRef.value && top10.length) {
    const c = echarts.init(barRef.value); charts.push(c)
    c.setOption({ tooltip: { trigger: 'axis' }, grid: { left: 140, right: 20, top: 20, bottom: 30 },
      xAxis: { type: 'value' }, yAxis: { type: 'category', data: top10.map((d: any) => d.domain).reverse(), axisLabel: { fontSize: 10, width: 120, overflow: 'truncate' } },
      series: [{ type: 'bar', data: top10.map((d: any, i: number) => ({ value: d.count, itemStyle: { color: COLORS[i % COLORS.length] } })).reverse() }] })
  }
}

onMounted(() => { load(); window.addEventListener('resize', renderCharts) })
onBeforeUnmount(() => { charts.forEach(c => c.dispose()); window.removeEventListener('resize', renderCharts) })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-box { height: 260px; }
</style>
