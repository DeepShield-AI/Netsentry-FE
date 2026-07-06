<template>
  <div class="app-analysis">
    <el-card shadow="never">
      <template #header>
        <div class="card-header">
          <span>应用分析</span>
          <el-button size="small" :icon="Refresh" circle @click="refresh" :loading="loading" />
        </div>
      </template>

      <el-row :gutter="16">
        <!-- Top apps pie -->
        <el-col :xs="24" :md="10">
          <h4 class="chart-title">应用流量占比 (Top 10)</h4>
          <div ref="pieRef" class="chart-box" />
        </el-col>
        <!-- Top apps bar -->
        <el-col :xs="24" :md="14">
          <h4 class="chart-title">应用流量排行</h4>
          <div ref="barRef" class="chart-box" />
        </el-col>
      </el-row>

      <!-- Table -->
      <el-table :data="tableData" stripe style="margin-top: 16px;" max-height="360" size="small">
        <el-table-column prop="name" label="协议/应用" min-width="140" />
        <el-table-column prop="packets" label="数据包" sortable min-width="100" :formatter="fmtNum" />
        <el-table-column prop="bytes" label="字节数" sortable min-width="100" :formatter="fmtBytes" />
        <el-table-column prop="flows" label="流数" sortable min-width="80" :formatter="fmtNum" />
        <el-table-column prop="pct" label="占比" sortable min-width="80">
          <template #default="{ row }">{{ row.pct.toFixed(1) }}%</template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, nextTick } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import * as echarts from 'echarts'

const pieRef = ref<HTMLElement | null>(null)
const barRef = ref<HTMLElement | null>(null)
const loading = ref(false)

interface AppRow {
  name: string
  packets: number
  bytes: number
  flows: number
  pct: number
}

const tableData = ref<AppRow[]>([])
let charts: echarts.ECharts[] = []

function fmtNum(_row: any, _col: any, val: number) {
  if (val >= 1e6) return (val / 1e6).toFixed(1) + 'M'
  if (val >= 1e3) return (val / 1e3).toFixed(1) + 'K'
  return String(val)
}

function fmtBytes(_row: any, _col: any, val: number) {
  if (val >= 1e9) return (val / 1e9).toFixed(2) + ' GB'
  if (val >= 1e6) return (val / 1e6).toFixed(1) + ' MB'
  if (val >= 1e3) return (val / 1e3).toFixed(1) + ' KB'
  return val + ' B'
}

async function refresh() {
  loading.value = true
  try {
    const resp = await fetch('/ndpi/named')
    if (!resp.ok) throw new Error('failed')
    const data = await resp.json()

    const protocols: { name: string; packets: number; bytes: number; flows: number }[] =
      data?.protocols ?? []

    const totalBytes = protocols.reduce((s, p) => s + (p.bytes || 0), 0) || 1
    tableData.value = protocols
      .map(p => ({ ...p, pct: ((p.bytes || 0) / totalBytes) * 100 }))
      .sort((a, b) => b.bytes - a.bytes)

    renderCharts()
  } catch (e) {
    console.warn('[app-analysis] fetch error:', e)
  } finally {
    loading.value = false
  }
}

function renderCharts() {
  charts.forEach(c => c.dispose())
  charts = []

  const top10 = tableData.value.slice(0, 10)
  const colors = ['#5470c6', '#91cc75', '#fac858', '#ee6666', '#73c0de', '#3ba272', '#fc8452', '#9a60b4', '#ea7ccc', '#ff9f7f']

  if (pieRef.value) {
    const c = echarts.init(pieRef.value)
    charts.push(c)
    c.setOption({
      tooltip: { trigger: 'item', formatter: '{b}: {d}%' },
      series: [{
        type: 'pie',
        radius: ['35%', '65%'],
        label: { fontSize: 11 },
        data: top10.map((d, i) => ({
          name: d.name,
          value: d.bytes,
          itemStyle: { color: colors[i % colors.length] },
        })),
      }],
    })
  }

  if (barRef.value) {
    const c = echarts.init(barRef.value)
    charts.push(c)
    c.setOption({
      tooltip: { trigger: 'axis' },
      grid: { left: 100, right: 20, top: 10, bottom: 20 },
      xAxis: { type: 'value', axisLabel: { formatter: (v: number) => fmtBytes(null, null, v) } },
      yAxis: { type: 'category', data: top10.map(d => d.name).reverse(), axisLabel: { fontSize: 11 } },
      series: [{
        type: 'bar',
        data: top10.map((d, i) => ({
          value: d.bytes,
          itemStyle: { color: colors[i % colors.length] },
        })).reverse(),
      }],
    })
  }
}

onMounted(() => {
  refresh()
  window.addEventListener('resize', renderCharts)
})

onBeforeUnmount(() => {
  charts.forEach(c => c.dispose())
  window.removeEventListener('resize', renderCharts)
})
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-title { font-size: 13px; color: var(--el-text-color-secondary); margin: 0 0 8px 0; font-weight: 500; }
.chart-box { height: 300px; }
</style>
