<template>
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="1400px"
    align-center
    destroy-on-close
    class="app-analysis-dialog"
  >
    <el-tabs v-model="activeTab" type="border-card">
      <el-tab-pane label="实时分析" name="realtime">
        <div class="aa-filter-row">
          <div class="aa-filter-group">
            <span class="aa-filter-label">状态：</span>
            <el-check-tag
              v-for="tag in statusTags"
              :key="tag.key"
              :checked="statusFilter === tag.key"
              class="aa-filter-tag"
              @change="statusFilter = tag.key as any"
            >{{ tag.label }}</el-check-tag>
          </div>
          <div class="aa-filter-group">
            <span class="aa-filter-label">时延：</span>
            <el-check-tag
              v-for="tag in latencyTags"
              :key="tag.key"
              :checked="latencyFilter === tag.key"
              class="aa-filter-tag"
              @change="latencyFilter = tag.key as any"
            >{{ tag.label }}</el-check-tag>
          </div>
        </div>
        <div class="aa-summary-row">
          <div class="aa-summary-card">
            <div class="aa-summary-label">请求数</div>
            <div class="aa-summary-value">{{ fmtNum(summary.requests) }}</div>
          </div>
          <div class="aa-summary-card">
            <div class="aa-summary-label">失败数</div>
            <div class="aa-summary-value">{{ fmtNum(summary.failures) }}</div>
          </div>
          <div class="aa-summary-card">
            <div class="aa-summary-label">失败率</div>
            <div class="aa-summary-value">{{ summary.failRate.toFixed(2) }}%</div>
          </div>
          <div class="aa-summary-card">
            <div class="aa-summary-label">平均时延</div>
            <div class="aa-summary-value">{{ summary.avgMs.toFixed(2) }} ms</div>
          </div>
        </div>
        <div class="aa-chart-grid">
          <div class="aa-chart-box">
            <div class="aa-chart-title">时延趋势</div>
            <div ref="latencyTrendRef" class="aa-chart" />
          </div>
          <div class="aa-chart-box">
            <div class="aa-chart-title">平均时延趋势</div>
            <div ref="avgLatencyTrendRef" class="aa-chart" />
          </div>
          <div class="aa-chart-box">
            <div class="aa-chart-title">时延分布</div>
            <div ref="latencyDistRef" class="aa-chart" />
          </div>
          <div class="aa-chart-box">
            <div class="aa-chart-title">失败率趋势</div>
            <div ref="failRateTrendRef" class="aa-chart" />
          </div>
        </div>
        <div class="aa-peer-grid">
          <div class="aa-peer-box">
            <div class="aa-chart-title">质差源</div>
            <el-table :data="poorSources" size="small" stripe height="260" v-loading="loading">
              <el-table-column prop="ip" label="源 IP" min-width="140" />
              <el-table-column prop="requests" label="请求数" width="110" align="right">
                <template #default="{ row }">{{ fmtNum(row.requests) }}</template>
              </el-table-column>
              <el-table-column prop="failures" label="失败数" width="110" align="right">
                <template #default="{ row }">{{ fmtNum(row.failures) }}</template>
              </el-table-column>
              <el-table-column prop="avg_latency_ms" label="平均时延" width="120" align="right">
                <template #default="{ row }">{{ row.avg_latency_ms.toFixed(2) }} ms</template>
              </el-table-column>
            </el-table>
          </div>
          <div class="aa-peer-box">
            <div class="aa-chart-title">质差目标</div>
            <el-table :data="poorDests" size="small" stripe height="260" v-loading="loading">
              <el-table-column prop="ip" label="目标 IP" min-width="140" />
              <el-table-column prop="requests" label="请求数" width="110" align="right">
                <template #default="{ row }">{{ fmtNum(row.requests) }}</template>
              </el-table-column>
              <el-table-column prop="failures" label="失败数" width="110" align="right">
                <template #default="{ row }">{{ fmtNum(row.failures) }}</template>
              </el-table-column>
              <el-table-column prop="avg_latency_ms" label="平均时延" width="120" align="right">
                <template #default="{ row }">{{ row.avg_latency_ms.toFixed(2) }} ms</template>
              </el-table-column>
            </el-table>
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane label="历史分析" name="history">
        <el-alert type="info" :closable="false" class="aa-history-hint">
          历史分析基于内存中最近 200 条会话记录聚合，暂无独立的 ClickHouse 历史质差表。
        </el-alert>
        <div class="aa-filter-row">
          <div class="aa-filter-group">
            <span class="aa-filter-label">状态：</span>
            <el-check-tag
              v-for="tag in statusTags"
              :key="tag.key"
              :checked="statusFilter === tag.key"
              class="aa-filter-tag"
              @change="statusFilter = tag.key as any"
            >{{ tag.label }}</el-check-tag>
          </div>
          <div class="aa-filter-group">
            <span class="aa-filter-label">时延：</span>
            <el-check-tag
              v-for="tag in latencyTags"
              :key="tag.key"
              :checked="latencyFilter === tag.key"
              class="aa-filter-tag"
              @change="latencyFilter = tag.key as any"
            >{{ tag.label }}</el-check-tag>
          </div>
        </div>
        <div class="aa-summary-row">
          <div class="aa-summary-card">
            <div class="aa-summary-label">请求数</div>
            <div class="aa-summary-value">{{ fmtNum(historySummary.requests) }}</div>
          </div>
          <div class="aa-summary-card">
            <div class="aa-summary-label">失败数</div>
            <div class="aa-summary-value">{{ fmtNum(historySummary.failures) }}</div>
          </div>
          <div class="aa-summary-card">
            <div class="aa-summary-label">失败率</div>
            <div class="aa-summary-value">{{ historySummary.failRate.toFixed(2) }}%</div>
          </div>
          <div class="aa-summary-card">
            <div class="aa-summary-label">平均时延</div>
            <div class="aa-summary-value">{{ historySummary.avgMs.toFixed(2) }} ms</div>
          </div>
        </div>
        <div class="aa-chart-grid">
          <div class="aa-chart-box">
            <div class="aa-chart-title">时延趋势</div>
            <div ref="historyLatencyTrendRef" class="aa-chart" />
          </div>
          <div class="aa-chart-box">
            <div class="aa-chart-title">平均时延趋势</div>
            <div ref="historyAvgLatencyTrendRef" class="aa-chart" />
          </div>
          <div class="aa-chart-box">
            <div class="aa-chart-title">时延分布</div>
            <div ref="historyLatencyDistRef" class="aa-chart" />
          </div>
          <div class="aa-chart-box">
            <div class="aa-chart-title">失败率趋势</div>
            <div ref="historyFailRateTrendRef" class="aa-chart" />
          </div>
        </div>
        <div class="aa-peer-grid">
          <div class="aa-peer-box">
            <div class="aa-chart-title">质差源</div>
            <el-table :data="historyPoorSources" size="small" stripe height="260" v-loading="loading">
              <el-table-column prop="ip" label="源 IP" min-width="140" />
              <el-table-column prop="requests" label="请求数" width="110" align="right">
                <template #default="{ row }">{{ fmtNum(row.requests) }}</template>
              </el-table-column>
              <el-table-column prop="failures" label="失败数" width="110" align="right">
                <template #default="{ row }">{{ fmtNum(row.failures) }}</template>
              </el-table-column>
              <el-table-column prop="avg_latency_ms" label="平均时延" width="120" align="right">
                <template #default="{ row }">{{ row.avg_latency_ms.toFixed(2) }} ms</template>
              </el-table-column>
            </el-table>
          </div>
          <div class="aa-peer-box">
            <div class="aa-chart-title">质差目标</div>
            <el-table :data="historyPoorDests" size="small" stripe height="260" v-loading="loading">
              <el-table-column prop="ip" label="目标 IP" min-width="140" />
              <el-table-column prop="requests" label="请求数" width="110" align="right">
                <template #default="{ row }">{{ fmtNum(row.requests) }}</template>
              </el-table-column>
              <el-table-column prop="failures" label="失败数" width="110" align="right">
                <template #default="{ row }">{{ fmtNum(row.failures) }}</template>
              </el-table-column>
              <el-table-column prop="avg_latency_ms" label="平均时延" width="120" align="right">
                <template #default="{ row }">{{ row.avg_latency_ms.toFixed(2) }} ms</template>
              </el-table-column>
            </el-table>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onBeforeUnmount } from 'vue'
import * as echarts from 'echarts'
import { api } from '@/api/client'
import type { SessionRecord, ProtocolPeer } from '@/api/types'

const props = defineProps<{
  modelValue: boolean
  appName: string
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const activeTab = ref('realtime')
const loading = ref(false)
const sessions = ref<SessionRecord[]>([])

const statusFilter = ref<'all' | 'success' | 'failure'>('all')
const latencyFilter = ref<'all' | 'fast' | 'normal' | 'slow' | 'veryslow'>('all')

const statusTags = [
  { key: 'all', label: '全部' },
  { key: 'success', label: '成功' },
  { key: 'failure', label: '失败' },
]
const latencyTags = [
  { key: 'all', label: '全部' },
  { key: 'fast', label: '≤10ms' },
  { key: 'normal', label: '10-100ms' },
  { key: 'slow', label: '100-500ms' },
  { key: 'veryslow', label: '>500ms' },
]

const filteredSessions = computed(() => {
  let rows = appSessions.value
  if (statusFilter.value === 'success') rows = rows.filter((r) => !r.failed)
  if (statusFilter.value === 'failure') rows = rows.filter((r) => r.failed)
  if (latencyFilter.value === 'fast') rows = rows.filter((r) => r.total_ms <= 10)
  if (latencyFilter.value === 'normal') rows = rows.filter((r) => r.total_ms > 10 && r.total_ms <= 100)
  if (latencyFilter.value === 'slow') rows = rows.filter((r) => r.total_ms > 100 && r.total_ms <= 500)
  if (latencyFilter.value === 'veryslow') rows = rows.filter((r) => r.total_ms > 500)
  return rows
})

const dialogTitle = computed(() => `${props.appName || '应用'} - 应用分析`)

const latencyTrendRef = ref<HTMLElement>()
const avgLatencyTrendRef = ref<HTMLElement>()
const latencyDistRef = ref<HTMLElement>()
const failRateTrendRef = ref<HTMLElement>()
const historyLatencyTrendRef = ref<HTMLElement>()
const historyAvgLatencyTrendRef = ref<HTMLElement>()
const historyLatencyDistRef = ref<HTMLElement>()
const historyFailRateTrendRef = ref<HTMLElement>()

let latencyTrendChart: echarts.ECharts | null = null
let avgLatencyTrendChart: echarts.ECharts | null = null
let latencyDistChart: echarts.ECharts | null = null
let failRateTrendChart: echarts.ECharts | null = null
let historyLatencyTrendChart: echarts.ECharts | null = null
let historyAvgLatencyTrendChart: echarts.ECharts | null = null
let historyLatencyDistChart: echarts.ECharts | null = null
let historyFailRateTrendChart: echarts.ECharts | null = null

function fmtNum(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(Math.round(n))
}

function tsToLabel(ts: string): string {
  const d = new Date(ts)
  return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

const appSessions = computed(() => sessions.value.filter((s) => s.app === props.appName))

const summary = computed(() => {
  const rows = filteredSessions.value
  const requests = rows.length
  const failures = rows.filter((r) => r.failed).length
  const avgMs = requests > 0 ? rows.reduce((a, b) => a + b.total_ms, 0) / requests : 0
  return { requests, failures, failRate: requests > 0 ? (failures / requests) * 100 : 0, avgMs }
})

const historySummary = computed(() => summary.value)

const poorSources = computed(() => buildPeers(filteredSessions.value, 'src'))
const poorDests = computed(() => buildPeers(filteredSessions.value, 'dst'))
const historyPoorSources = computed(() => poorSources.value)
const historyPoorDests = computed(() => poorDests.value)

function buildPeers(rows: SessionRecord[], field: 'src' | 'dst'): ProtocolPeer[] {
  const map = new Map<string, { requests: number; failures: number; latSum: number }>()
  for (const r of rows) {
    const ip = field === 'src' ? r.src_ip : r.dst_ip
    const cur = map.get(ip) || { requests: 0, failures: 0, latSum: 0 }
    cur.requests++
    if (r.failed) cur.failures++
    cur.latSum += r.total_ms
    map.set(ip, cur)
  }
  const out: ProtocolPeer[] = []
  for (const [ip, v] of map) {
    if (v.requests >= 1) {
      out.push({ ip, requests: v.requests, failures: v.failures, avg_latency_ms: v.latSum / v.requests })
    }
  }
  return out.sort((a, b) => b.avg_latency_ms - a.avg_latency_ms).slice(0, 10)
}

function bucketLatency(ms: number): string {
  if (ms <= 1) return '≤1ms'
  if (ms <= 10) return '1-10ms'
  if (ms <= 50) return '10-50ms'
  if (ms <= 100) return '50-100ms'
  if (ms <= 500) return '100-500ms'
  return '>500ms'
}

const latencyBuckets = ['≤1ms', '1-10ms', '10-50ms', '50-100ms', '100-500ms', '>500ms']

function buildDistribution(rows: SessionRecord[]) {
  const dist: Record<string, number> = {}
  for (const b of latencyBuckets) dist[b] = 0
  for (const r of rows) {
    const b = bucketLatency(r.total_ms)
    dist[b] = (dist[b] || 0) + 1
  }
  return latencyBuckets.map((b) => ({ name: b, value: dist[b] || 0 }))
}

function buildTimeSeries(rows: SessionRecord[]) {
  const sorted = [...rows].sort((a, b) => new Date(a.timestamp).getTime() - new Date(b.timestamp).getTime())
  const labels: string[] = []
  const client: number[] = []
  const server: number[] = []
  const avg: number[] = []
  const failRate: number[] = []
  const windowMs = 5000 // 5s buckets
  let currentWindow = 0
  let bucket: { client: number[]; server: number[]; total: number[]; fails: number; count: number } | null = null
  for (const r of sorted) {
    const t = new Date(r.timestamp).getTime()
    const w = Math.floor(t / windowMs) * windowMs
    if (w !== currentWindow || !bucket) {
      if (bucket) pushBucket()
      currentWindow = w
      bucket = { client: [], server: [], total: [], fails: 0, count: 0 }
    }
    bucket.client.push(r.client_ms)
    bucket.server.push(r.server_ms)
    bucket.total.push(r.total_ms)
    bucket.count++
    if (r.failed) bucket.fails++
  }
  if (bucket) pushBucket()
  function pushBucket() {
    if (!bucket) return
    labels.push(tsToLabel(new Date(currentWindow).toISOString()))
    const avgClient = bucket.client.length ? bucket.client.reduce((a, b) => a + b, 0) / bucket.client.length : 0
    const avgServer = bucket.server.length ? bucket.server.reduce((a, b) => a + b, 0) / bucket.server.length : 0
    const avgTotal = bucket.total.length ? bucket.total.reduce((a, b) => a + b, 0) / bucket.total.length : 0
    client.push(Number(avgClient.toFixed(2)))
    server.push(Number(avgServer.toFixed(2)))
    avg.push(Number(avgTotal.toFixed(2)))
    failRate.push(Number(((bucket.fails / Math.max(bucket.count, 1)) * 100).toFixed(2)))
  }
  return { labels, client, server, avg, failRate }
}

async function loadData() {
  loading.value = true
  try {
    const data = await api.pqSessions(200).catch(() => [] as SessionRecord[])
    sessions.value = Array.isArray(data) ? data : []
  } finally {
    loading.value = false
  }
}

function renderCharts() {
  nextTick(() => {
    const rows = filteredSessions.value
    const ts = buildTimeSeries(rows)
    const dist = buildDistribution(rows)

    latencyTrendChart = renderLineChart(
      latencyTrendRef.value,
      latencyTrendChart,
      ts.labels,
      [
        { name: '客户端时延', data: ts.client, color: '#5470c6' },
        { name: '服务端时延', data: ts.server, color: '#91cc75' },
        { name: '总时延', data: ts.avg, color: '#fac858' },
      ],
      'ms',
    )
    avgLatencyTrendChart = renderLineChart(
      avgLatencyTrendRef.value,
      avgLatencyTrendChart,
      ts.labels,
      [{ name: '平均时延', data: ts.avg, color: '#5470c6' }],
      'ms',
    )
    latencyDistChart = renderBarChart(latencyDistRef.value, latencyDistChart, dist, '次数')
    failRateTrendChart = renderLineChart(
      failRateTrendRef.value,
      failRateTrendChart,
      ts.labels,
      [{ name: '失败率', data: ts.failRate, color: '#f56c6c' }],
      '%',
    )

    historyLatencyTrendChart = renderLineChart(
      historyLatencyTrendRef.value,
      historyLatencyTrendChart,
      ts.labels,
      [
        { name: '客户端时延', data: ts.client, color: '#5470c6' },
        { name: '服务端时延', data: ts.server, color: '#91cc75' },
        { name: '总时延', data: ts.avg, color: '#fac858' },
      ],
      'ms',
    )
    historyAvgLatencyTrendChart = renderLineChart(
      historyAvgLatencyTrendRef.value,
      historyAvgLatencyTrendChart,
      ts.labels,
      [{ name: '平均时延', data: ts.avg, color: '#5470c6' }],
      'ms',
    )
    historyLatencyDistChart = renderBarChart(historyLatencyDistRef.value, historyLatencyDistChart, dist, '次数')
    historyFailRateTrendChart = renderLineChart(
      historyFailRateTrendRef.value,
      historyFailRateTrendChart,
      ts.labels,
      [{ name: '失败率', data: ts.failRate, color: '#f56c6c' }],
      '%',
    )
  })
}

function renderLineChart(
  el: HTMLElement | undefined,
  existing: echarts.ECharts | null,
  labels: string[],
  series: { name: string; data: number[]; color: string }[],
  unit: string,
): echarts.ECharts | null {
  if (!el) return existing
  if (existing) existing.dispose()
  const chart = echarts.init(el)
  chart.setOption({
    animation: true,
    tooltip: { trigger: 'axis' },
    legend: { data: series.map((s) => s.name), bottom: 0, textStyle: { fontSize: 11 } },
    grid: { left: 55, right: 16, top: 15, bottom: 32 },
    xAxis: { type: 'category', data: labels, axisLabel: { fontSize: 10 } },
    yAxis: {
      type: 'value',
      name: unit,
      nameTextStyle: { fontSize: 10 },
      axisLabel: { fontSize: 10 },
      splitLine: { lineStyle: { type: 'dashed' } },
    },
    series: series.map((s) => ({
      name: s.name,
      type: 'line',
      data: s.data,
      smooth: true,
      symbol: 'none',
      areaStyle: { opacity: 0.2, color: s.color },
      itemStyle: { color: s.color },
      lineStyle: { width: 1.5 },
    })),
  })
  return chart
}

function renderBarChart(
  el: HTMLElement | undefined,
  existing: echarts.ECharts | null,
  data: { name: string; value: number }[],
  unit: string,
): echarts.ECharts | null {
  if (!el) return existing
  if (existing) existing.dispose()
  const chart = echarts.init(el)
  chart.setOption({
    animation: true,
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
    grid: { left: 55, right: 16, top: 15, bottom: 24 },
    xAxis: { type: 'category', data: data.map((d) => d.name), axisLabel: { fontSize: 10 } },
    yAxis: {
      type: 'value',
      name: unit,
      nameTextStyle: { fontSize: 10 },
      axisLabel: { fontSize: 10 },
      splitLine: { lineStyle: { type: 'dashed' } },
    },
    series: [
      {
        type: 'bar',
        data: data.map((d) => d.value),
        itemStyle: { color: '#73c0de', borderRadius: [3, 3, 0, 0] },
        barWidth: '50%',
      },
    ],
  })
  return chart
}

function disposeCharts() {
  latencyTrendChart?.dispose()
  avgLatencyTrendChart?.dispose()
  latencyDistChart?.dispose()
  failRateTrendChart?.dispose()
  historyLatencyTrendChart?.dispose()
  historyAvgLatencyTrendChart?.dispose()
  historyLatencyDistChart?.dispose()
  historyFailRateTrendChart?.dispose()
  latencyTrendChart = null
  avgLatencyTrendChart = null
  latencyDistChart = null
  failRateTrendChart = null
  historyLatencyTrendChart = null
  historyAvgLatencyTrendChart = null
  historyLatencyDistChart = null
  historyFailRateTrendChart = null
}

function handleResize() {
  latencyTrendChart?.resize()
  avgLatencyTrendChart?.resize()
  latencyDistChart?.resize()
  failRateTrendChart?.resize()
  historyLatencyTrendChart?.resize()
  historyAvgLatencyTrendChart?.resize()
  historyLatencyDistChart?.resize()
  historyFailRateTrendChart?.resize()
}

watch(() => props.modelValue, async (v) => {
  if (v) {
    activeTab.value = 'realtime'
    statusFilter.value = 'all'
    latencyFilter.value = 'all'
    await loadData()
    renderCharts()
    window.addEventListener('resize', handleResize)
  } else {
    disposeCharts()
    window.removeEventListener('resize', handleResize)
  }
})

watch(activeTab, () => {
  renderCharts()
})

watch([statusFilter, latencyFilter], () => {
  renderCharts()
})

onBeforeUnmount(() => {
  disposeCharts()
  window.removeEventListener('resize', handleResize)
})
</script>

<style scoped>
.app-analysis-dialog :deep(.el-dialog__body) {
  padding: 0 20px 20px;
}
.app-analysis-dialog :deep(.el-dialog) {
  max-width: 92vw;
}
.aa-filter-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 18px 24px;
  margin-bottom: 14px;
}
.aa-filter-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.aa-filter-label {
  font-size: 12px;
  color: #606266;
  white-space: nowrap;
}
.aa-filter-tag {
  font-size: 12px;
  padding: 4px 10px;
  border-radius: 12px;
  cursor: pointer;
}
.aa-summary-row {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  margin-bottom: 16px;
}
.aa-summary-card {
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  padding: 12px 14px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.04);
}
.aa-summary-label {
  font-size: 12px;
  color: #606266;
  margin-bottom: 4px;
}
.aa-summary-value {
  font-size: 18px;
  font-weight: 700;
  color: #303133;
  font-variant-numeric: tabular-nums;
}
.aa-chart-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  margin-bottom: 12px;
}
.aa-chart-box {
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  padding: 10px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.04);
}
.aa-chart-title {
  font-size: 13px;
  font-weight: 700;
  color: #303133;
  margin-bottom: 8px;
}
.aa-chart {
  width: 100%;
  height: 220px;
}
.aa-peer-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
.aa-peer-box {
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  padding: 10px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.04);
}
.aa-history-hint {
  margin-bottom: 12px;
}
@media (max-width: 960px) {
  .aa-chart-grid,
  .aa-peer-grid {
    grid-template-columns: 1fr;
  }
  .aa-summary-row {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>