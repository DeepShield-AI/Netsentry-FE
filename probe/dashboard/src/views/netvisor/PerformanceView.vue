<template>
  <div class="to-dashboard">
    <!-- KPI cards -->
    <div class="to-summary-row-5 pf-summary-row">
      <div class="to-stat-card-v2 to-stat-v2-traffic">
        <div class="to-stat-v2-icon to-stat-v2-icon-traffic" aria-hidden="true">
          <svg viewBox="0 0 24 24" focusable="false"><path d="M12 2.5c-3.2 3.8-5.5 6.8-5.5 10.2a5.5 5.5 0 1 0 11 0c0-3.4-2.3-6.4-5.5-10.2z" fill="currentColor"/></svg>
        </div>
        <div class="to-stat-v2-body">
          <div class="to-stat-v2-metric">
            <span class="to-stat-v2-key">当前带宽</span>
            <span class="to-stat-v2-val">{{ curBandwidth }}</span>
          </div>
          <div class="to-stat-v2-metric">
            <span class="to-stat-v2-key">峰值带宽</span>
            <span class="to-stat-v2-val">{{ peakBandwidth }}</span>
          </div>
        </div>
      </div>
      <div class="to-stat-card-v2 to-stat-v2-conn">
        <div class="to-stat-v2-icon to-stat-v2-icon-conn" aria-hidden="true">
          <svg viewBox="0 0 24 24" focusable="false">
            <circle cx="6" cy="12" r="2.5" fill="currentColor"/>
            <circle cx="18" cy="6" r="2.5" fill="currentColor"/>
            <circle cx="18" cy="18" r="2.5" fill="currentColor"/>
            <path d="M8.5 11.2 15.2 7.2M8.5 12.8l6.7 4" stroke="currentColor" stroke-width="1.6" fill="none" stroke-linecap="round"/>
          </svg>
        </div>
        <div class="to-stat-v2-body">
          <div class="to-stat-v2-metric to-stat-v2-metric-main">
            <span class="to-stat-v2-key">连接数</span>
            <span class="to-stat-v2-val to-stat-v2-val-lg">{{ totalConns }}</span>
          </div>
          <div class="to-stat-v2-subgrid">
            <div class="to-stat-v2-sub"><span>TCP</span><strong>{{ tcpConns }}</strong></div>
            <div class="to-stat-v2-sub"><span>UDP</span><strong>{{ udpConns }}</strong></div>
            <div class="to-stat-v2-sub"><span>ICMP</span><strong>{{ icmpConns }}</strong></div>
          </div>
        </div>
      </div>
      <div class="to-stat-card-v2 to-stat-v2-users">
        <div class="to-stat-v2-icon to-stat-v2-icon-user" aria-hidden="true">
          <svg viewBox="0 0 24 24" focusable="false">
            <circle cx="12" cy="8" r="3.5" fill="currentColor"/>
            <path d="M5 20.5c0-3.6 3.1-6.5 7-6.5s7 2.9 7 6.5" fill="currentColor"/>
          </svg>
        </div>
        <div class="to-stat-v2-body">
          <div class="to-stat-v2-metric">
            <span class="to-stat-v2-key">在线用户</span>
            <span class="to-stat-v2-val">{{ onlineUsers }}</span>
          </div>
          <div class="to-stat-v2-metric">
            <span class="to-stat-v2-key">失败率</span>
            <span class="to-stat-v2-val" :class="failureRateClass">{{ failureRate }}</span>
          </div>
        </div>
      </div>
      <div class="to-stat-card-v2 to-stat-v2-pps">
        <div class="to-stat-v2-icon to-stat-v2-icon-pps" aria-hidden="true">
          <svg viewBox="0 0 24 24" focusable="false">
            <path d="M4 14h3v6H4zM10.5 10H14v10h-3.5zM17 6h3v14h-3z" fill="currentColor"/>
          </svg>
        </div>
        <div class="to-stat-v2-body">
          <div class="to-stat-v2-metric">
            <span class="to-stat-v2-key">PPS</span>
            <span class="to-stat-v2-val">{{ ppsVal }}</span>
          </div>
          <div class="to-stat-v2-metric">
            <span class="to-stat-v2-key">平均时延</span>
            <span class="to-stat-v2-val">{{ avgLatency }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- Charts -->
    <div v-show="chartVisible('latency') || chartVisible('failRate')" class="to-chart-row">
      <div v-show="chartVisible('latency')" class="to-chart-panel" data-chart="latency">
        <div class="to-panel-head">
          <div class="to-panel-head-left"><h3 class="to-panel-title">时延趋势</h3></div>
          <button type="button" class="to-panel-menu" title="更多">&#9776;</button>
        </div>
        <div class="pf-chart-wrap"><div ref="latencyChartRef" class="pf-chart-plot"></div></div>
      </div>
      <div v-show="chartVisible('failRate')" class="to-chart-panel" data-chart="failRate">
        <div class="to-panel-head">
          <div class="to-panel-head-left"><h3 class="to-panel-title">失败率趋势</h3></div>
          <button type="button" class="to-panel-menu" title="更多">&#9776;</button>
        </div>
        <div class="pf-chart-wrap"><div ref="failRateChartRef" class="pf-chart-plot"></div></div>
      </div>
    </div>

    <div v-show="chartVisible('pps') || chartVisible('retrans')" class="to-chart-row">
      <div v-show="chartVisible('pps')" class="to-chart-panel" data-chart="pps">
        <div class="to-panel-head">
          <div class="to-panel-head-left"><h3 class="to-panel-title">PPS 趋势</h3></div>
          <button type="button" class="to-panel-menu" title="更多">&#9776;</button>
        </div>
        <div class="pf-chart-wrap"><div ref="ppsChartRef" class="pf-chart-plot"></div></div>
      </div>
      <div v-show="chartVisible('retrans')" class="to-chart-panel" data-chart="retrans">
        <div class="to-panel-head">
          <div class="to-panel-head-left"><h3 class="to-panel-title">重传趋势</h3></div>
          <button type="button" class="to-panel-menu" title="更多">&#9776;</button>
        </div>
        <div class="pf-chart-wrap"><div ref="retransChartRef" class="pf-chart-plot"></div></div>
      </div>
    </div>

    <div v-show="chartVisible('bandwidth')" class="to-chart-panel pf-full-panel" data-chart="bandwidth">
      <div class="to-panel-head">
        <div class="to-panel-head-left"><h3 class="to-panel-title">带宽趋势</h3></div>
        <button type="button" class="to-panel-menu" title="更多">&#9776;</button>
      </div>
      <div class="pf-chart-wrap pf-wide"><div ref="bandwidthChartRef" class="pf-chart-plot"></div></div>
    </div>

    <!-- Quality tables -->
    <div class="pf-tables-row">
      <div class="pf-table-panel">
        <div class="to-panel-head">
          <div class="to-panel-head-left"><h3 class="to-panel-title">质差应用</h3></div>
        </div>
        <el-table :data="poorApps" size="small" stripe height="320" v-loading="loading">
          <el-table-column prop="name" label="应用名称" min-width="140">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openAppAnalysis(row.name)">{{ row.name }}</el-button>
            </template>
          </el-table-column>
          <el-table-column prop="requests" label="请求数" width="100" align="right">
            <template #default="{ row }">{{ fmtNum(row.requests) }}</template>
          </el-table-column>
          <el-table-column prop="failures" label="失败数" width="100" align="right">
            <template #default="{ row }">{{ fmtNum(row.failures) }}</template>
          </el-table-column>
          <el-table-column prop="fail_rate" label="失败率" width="100" align="right">
            <template #default="{ row }">{{ row.fail_rate.toFixed(2) }}%</template>
          </el-table-column>
          <el-table-column prop="avg_latency" label="平均时延" width="110" align="right">
            <template #default="{ row }">{{ row.avg_latency.toFixed(2) }} ms</template>
          </el-table-column>
          <el-table-column prop="max_latency" label="最大时延" width="110" align="right">
            <template #default="{ row }">{{ row.max_latency.toFixed(2) }} ms</template>
          </el-table-column>
          <el-table-column prop="online" label="连接数" width="90" align="right">
            <template #default="{ row }">{{ fmtNum(row.online) }}</template>
          </el-table-column>
        </el-table>
      </div>

      <div class="pf-table-panel">
        <div class="to-panel-head">
          <div class="to-panel-head-left"><h3 class="to-panel-title">质差用户</h3></div>
        </div>
        <el-table :data="poorUsers" size="small" stripe height="320" v-loading="loading">
          <el-table-column prop="ip" label="源 IP" min-width="150">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openIpProfile(row.ip)">{{ row.ip }}</el-button>
            </template>
          </el-table-column>
          <el-table-column prop="requests" label="请求数" width="100" align="right">
            <template #default="{ row }">{{ fmtNum(row.requests) }}</template>
          </el-table-column>
          <el-table-column prop="failures" label="失败数" width="100" align="right">
            <template #default="{ row }">{{ fmtNum(row.failures) }}</template>
          </el-table-column>
          <el-table-column prop="avg_latency_ms" label="平均时延" width="110" align="right">
            <template #default="{ row }">{{ row.avg_latency_ms.toFixed(2) }} ms</template>
          </el-table-column>
        </el-table>
      </div>

      <div class="pf-table-panel">
        <div class="to-panel-head">
          <div class="to-panel-head-left"><h3 class="to-panel-title">质差目标</h3></div>
        </div>
        <el-table :data="poorTargets" size="small" stripe height="320" v-loading="loading">
          <el-table-column prop="ip" label="目标 IP" min-width="150">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openIpProfile(row.ip)">{{ row.ip }}</el-button>
            </template>
          </el-table-column>
          <el-table-column prop="requests" label="请求数" width="100" align="right">
            <template #default="{ row }">{{ fmtNum(row.requests) }}</template>
          </el-table-column>
          <el-table-column prop="failures" label="失败数" width="100" align="right">
            <template #default="{ row }">{{ fmtNum(row.failures) }}</template>
          </el-table-column>
          <el-table-column prop="avg_latency_ms" label="平均时延" width="110" align="right">
            <template #default="{ row }">{{ row.avg_latency_ms.toFixed(2) }} ms</template>
          </el-table-column>
        </el-table>
      </div>
    </div>

    <AppAnalysisModal v-model="appModalVisible" :app-name="selectedApp" />
    <IPProfileModal v-model="ipModalVisible" :ip="selectedIp" />
  </div>
</template>

<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref, computed, watch, nextTick } from 'vue'
import * as echarts from 'echarts'
import { api } from '@/api/client'
import type { AppLatencyEntry, ProtocolPeer, ProtocolSample, SessionRecord } from '@/api/types'
import AppAnalysisModal from './AppAnalysisModal.vue'
import IPProfileModal from './IPProfileModal.vue'
import './nv-shared.css'

const props = defineProps<{
  visibleCharts?: string[]
}>()

function chartVisible(key: string) {
  const visible = props.visibleCharts
  if (!visible || visible.length === 0) return true
  return visible.includes(key)
}

// KPI refs
const curBandwidth = ref('—')
const peakBandwidth = ref('—')
const totalConns = ref('—')
const tcpConns = ref('—')
const udpConns = ref('—')
const icmpConns = ref('—')
const onlineUsers = ref('—')
const failureRate = ref('—')
const ppsVal = ref('—')
const avgLatency = ref('—')

const failureRateClass = computed(() => {
  const v = parseFloat(failureRate.value)
  return !isNaN(v) && v > 5 ? 'pf-rate-high' : ''
})

// Table data
const loading = ref(false)
const poorApps = ref<AppLatencyEntry[]>([])
const poorUsers = ref<ProtocolPeer[]>([])
const poorTargets = ref<ProtocolPeer[]>([])

// Modals
const appModalVisible = ref(false)
const ipModalVisible = ref(false)
const selectedApp = ref('')
const selectedIp = ref('')

function openAppAnalysis(name: string) {
  selectedApp.value = name
  appModalVisible.value = true
}
function openIpProfile(ip: string) {
  selectedIp.value = ip
  ipModalVisible.value = true
}

// Chart refs
const latencyChartRef = ref<HTMLElement | null>(null)
const failRateChartRef = ref<HTMLElement | null>(null)
const ppsChartRef = ref<HTMLElement | null>(null)
const retransChartRef = ref<HTMLElement | null>(null)
const bandwidthChartRef = ref<HTMLElement | null>(null)

let latencyChart: echarts.ECharts | null = null
let failRateChart: echarts.ECharts | null = null
let ppsChart: echarts.ECharts | null = null
let retransChart: echarts.ECharts | null = null
let bandwidthChart: echarts.ECharts | null = null

let timer: ReturnType<typeof setInterval> | null = null

function fmtBps(n: number): string {
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' Gbps'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + ' Mbps'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' Kbps'
  return n.toFixed(0) + ' bps'
}
function fmtNum(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(Math.round(n))
}
function tsToLabel(ts: string): string {
  const d = new Date(ts)
  return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

function initLineChart(el: HTMLElement, color: string | string[], yName = ''): echarts.ECharts {
  const c = echarts.init(el)
  const colors = Array.isArray(color) ? color : [color]
  c.setOption({
    animation: true,
    tooltip: { trigger: 'axis' },
    grid: { left: 55, right: 16, top: 20, bottom: 28 },
    xAxis: { type: 'category', data: [], axisLabel: { fontSize: 10 }, boundaryGap: false },
    yAxis: {
      type: 'value',
      name: yName,
      nameTextStyle: { fontSize: 10 },
      axisLabel: { fontSize: 10 },
      splitLine: { lineStyle: { type: 'dashed' } },
    },
    series: colors.map((cItem) => ({
      type: 'line',
      data: [],
      smooth: true,
      symbol: 'none',
      areaStyle: { opacity: 0.2, color: cItem },
      itemStyle: { color: cItem },
      lineStyle: { width: 1.5 },
    })),
  })
  return c
}

function initDualLineChart(el: HTMLElement): echarts.ECharts {
  const c = echarts.init(el)
  c.setOption({
    animation: true,
    tooltip: { trigger: 'axis' },
    legend: { data: ['上行', '下行'], bottom: 0, textStyle: { fontSize: 11 } },
    grid: { left: 55, right: 16, top: 15, bottom: 36 },
    xAxis: { type: 'category', data: [], axisLabel: { fontSize: 10 }, boundaryGap: false },
    yAxis: {
      type: 'value',
      axisLabel: { fontSize: 10, formatter: (v: number) => (v >= 1000 ? (v / 1000).toFixed(1) + ' G' : v.toFixed(v >= 10 ? 0 : 1)) },
      splitLine: { lineStyle: { type: 'dashed' } },
    },
    series: [
      { name: '上行', type: 'line', data: [], smooth: true, symbol: 'none', areaStyle: { opacity: 0.2, color: '#2a88e6' }, itemStyle: { color: '#2a88e6' }, lineStyle: { width: 1.5 } },
      { name: '下行', type: 'line', data: [], smooth: true, symbol: 'none', areaStyle: { opacity: 0.2, color: '#52c41a' }, itemStyle: { color: '#52c41a' }, lineStyle: { width: 1.5 } },
    ],
  })
  return c
}

function updateLineChart(c: echarts.ECharts | null, labels: string[], seriesData: number[][]) {
  if (!c) return
  const option: any = {
    xAxis: { data: labels, axisLabel: { interval: Math.floor(labels.length / 5) } },
  }
  if (seriesData.length === 1) {
    option.series = [{ data: seriesData[0] }]
  } else {
    option.series = seriesData.map((d) => ({ data: d }))
  }
  c.setOption(option)
}

function updateDualLineChart(c: echarts.ECharts | null, labels: string[], up: number[], down: number[]) {
  if (!c) return
  c.setOption({
    xAxis: { data: labels, axisLabel: { interval: Math.floor(labels.length / 5) } },
    series: [{ data: up }, { data: down }],
  })
}

function buildFailRateTrend(samples: ProtocolSample[], sessions: SessionRecord[]) {
  // Prefer session-based failure rate trend if sessions available
  if (sessions.length) {
    const sorted = [...sessions].sort((a, b) => new Date(a.timestamp).getTime() - new Date(b.timestamp).getTime())
    const labels: string[] = []
    const values: number[] = []
    const windowMs = 5000
    let currentWindow = 0
    let bucket: { fails: number; count: number } | null = null
    for (const r of sorted) {
      const t = new Date(r.timestamp).getTime()
      const w = Math.floor(t / windowMs) * windowMs
      if (w !== currentWindow || !bucket) {
        if (bucket) pushBucket()
        currentWindow = w
        bucket = { fails: 0, count: 0 }
      }
      bucket.count++
      if (r.failed) bucket.fails++
    }
    if (bucket) pushBucket()
    function pushBucket() {
      if (!bucket) return
      labels.push(tsToLabel(new Date(currentWindow).toISOString()))
      values.push(Number(((bucket.fails / Math.max(bucket.count, 1)) * 100).toFixed(2)))
    }
    return { labels, values }
  }
  // Fallback: single overall point repeated from samples timestamps
  const labels = samples.map((s) => tsToLabel(s.ts))
  return { labels, values: labels.map(() => 0) }
}

async function refresh() {
  try {
    loading.value = true
    const [statsResp, bwResp, usersResp, pqOverviewResp, pqAppResp, pqRetransResp, sessionsResp] = await Promise.all([
      api.stats().catch(() => ({} as any)),
      api.trafficBandwidth(300).catch(() => [] as any[]),
      api.trafficOnlineUsers().catch(() => [] as any[]),
      api.pqOverview(300).catch(() => ({ samples: [], poor_sources: [], poor_destinations: [], failure_rate: 0 } as any)),
      api.pqAppLatency().catch(() => [] as AppLatencyEntry[]),
      api.pqRetransmission(300).catch(() => ({ entries: [], samples: [] } as any)),
      api.pqSessions(200).catch(() => [] as SessionRecord[]),
    ])

    const s: any = statsResp || {}
    const samples: any[] = Array.isArray(bwResp) ? bwResp : []
    const online: any[] = Array.isArray(usersResp) ? usersResp : []
    const pq = pqOverviewResp as any
    const appEntries: AppLatencyEntry[] = Array.isArray(pqAppResp) ? pqAppResp : []
    const retrans = pqRetransResp as any
    const sessions: SessionRecord[] = Array.isArray(sessionsResp) ? sessionsResp : []

    // KPIs
    const bpsSeries = samples.map((x: any) => ((x.bytes_in || 0) + (x.bytes_out || 0)) * 8)
    const curBps = samples.length ? bpsSeries[bpsSeries.length - 1] : 0
    const peakBps = bpsSeries.length ? Math.max(...bpsSeries) : 0
    curBandwidth.value = curBps ? fmtBps(curBps) : '—'
    peakBandwidth.value = peakBps ? fmtBps(peakBps) : '—'

    const flowCount = Number(s.capture_flow_count || 0)
    const tcpPkts = Number(s.tcp_packets || 0)
    const udpPkts = Number(s.udp_packets || 0)
    const icmpPkts = Number(s.icmp_packets || 0)
    const totalPkts = tcpPkts + udpPkts + icmpPkts
    totalConns.value = fmtNum(flowCount)
    if (totalPkts > 0) {
      tcpConns.value = fmtNum(Math.round(flowCount * tcpPkts / totalPkts))
      udpConns.value = fmtNum(Math.round(flowCount * udpPkts / totalPkts))
      icmpConns.value = fmtNum(Math.round(flowCount * icmpPkts / totalPkts))
    } else {
      tcpConns.value = '0'
      udpConns.value = '0'
      icmpConns.value = '0'
    }

    onlineUsers.value = fmtNum(online.length)
    failureRate.value = pq.failure_rate != null ? pq.failure_rate.toFixed(2) + '%' : '—'

    const last = samples.length ? samples[samples.length - 1] : null
    const pps = last ? (last.pkts_in || 0) + (last.pkts_out || 0) : 0
    ppsVal.value = fmtNum(pps)

    const pqSamples: ProtocolSample[] = Array.isArray(pq.samples) ? pq.samples : []
    const avgMs = pqSamples.length
      ? pqSamples.reduce((a, b) => a + (b.avg_latency_ms || 0), 0) / pqSamples.length
      : 0
    avgLatency.value = avgMs ? avgMs.toFixed(2) + ' ms' : '— ms'

    // Tables
    poorApps.value = appEntries
      .filter((a) => a.requests > 0)
      .sort((a, b) => b.fail_rate - a.fail_rate || b.avg_latency - a.avg_latency)
      .slice(0, 10)
    poorUsers.value = Array.isArray(pq.poor_sources) ? pq.poor_sources.slice(0, 10) : []
    poorTargets.value = Array.isArray(pq.poor_destinations) ? pq.poor_destinations.slice(0, 10) : []

    await nextTick()

    // Charts data
    const latencyLabels = pqSamples.map((x) => tsToLabel(x.ts))
    const clientLat = pqSamples.map((x) => Number((x.client_latency_ms || 0).toFixed(2)))
    const serverLat = pqSamples.map((x) => Number((x.server_latency_ms || 0).toFixed(2)))
    const avgLat = pqSamples.map((x) => Number((x.avg_latency_ms || 0).toFixed(2)))

    const failTrend = buildFailRateTrend(pqSamples, sessions)

    const bwLabels = samples.map((x: any) => tsToLabel(x.ts))
    const bwUp = samples.map((x: any) => ((x.bytes_out || 0) * 8) / 1e6)
    const bwDown = samples.map((x: any) => ((x.bytes_in || 0) * 8) / 1e6)

    const retransSamples: any[] = Array.isArray(retrans.samples) ? retrans.samples : []
    const retransLabels = retransSamples.map((x: any) => tsToLabel(x.ts))
    const retransRates = retransSamples.map((x: any) => Number((x.rate || 0).toFixed(2)))

    // Init/update charts
    if (latencyChartRef.value) {
      if (!latencyChart) latencyChart = initLineChart(latencyChartRef.value, ['#5470c6', '#91cc75', '#fac858'], 'ms')
      updateLineChart(latencyChart, latencyLabels, [clientLat, serverLat, avgLat])
    }
    if (failRateChartRef.value) {
      if (!failRateChart) failRateChart = initLineChart(failRateChartRef.value, '#f56c6c', '%')
      updateLineChart(failRateChart, failTrend.labels, [failTrend.values])
    }
    if (ppsChartRef.value) {
      if (!ppsChart) ppsChart = initLineChart(ppsChartRef.value, '#fa8c16', 'pps')
      updateLineChart(ppsChart, bwLabels, [samples.map((x: any) => (x.pkts_in || 0) + (x.pkts_out || 0))])
    }
    if (retransChartRef.value) {
      if (!retransChart) retransChart = initLineChart(retransChartRef.value, '#e6a23c', '%')
      updateLineChart(retransChart, retransLabels, [retransRates])
    }
    if (bandwidthChartRef.value) {
      if (!bandwidthChart) bandwidthChart = initDualLineChart(bandwidthChartRef.value)
      updateDualLineChart(bandwidthChart, bwLabels, bwUp, bwDown)
    }
  } catch (err) {
    console.error('performance refresh failed', err)
  } finally {
    loading.value = false
  }
}

function handleResize() {
  latencyChart?.resize()
  failRateChart?.resize()
  ppsChart?.resize()
  retransChart?.resize()
  bandwidthChart?.resize()
}

watch(() => props.visibleCharts, () => {
  nextTick(() => {
    handleResize()
    refresh()
  })
}, { deep: true })

onMounted(() => {
  refresh()
  timer = setInterval(refresh, 5000)
  window.addEventListener('resize', handleResize)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  latencyChart?.dispose()
  failRateChart?.dispose()
  ppsChart?.dispose()
  retransChart?.dispose()
  bandwidthChart?.dispose()
  window.removeEventListener('resize', handleResize)
})
</script>

<style scoped>
.pf-summary-row {
  margin-bottom: 12px;
}
.pf-chart-wrap {
  flex: 1;
  min-height: 0;
  padding: 0 14px 10px;
}
.pf-chart-plot {
  width: 100%;
  height: 220px;
}
.pf-full-panel {
  display: flex;
  flex-direction: column;
  min-height: 300px;
  margin-bottom: 12px;
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}
.pf-full-panel .pf-chart-plot {
  height: 260px;
}
.pf-tables-row {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}
.pf-table-panel {
  display: flex;
  flex-direction: column;
  min-height: 380px;
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}
.pf-rate-high {
  color: #f56c6c;
}
@media (max-width: 1280px) {
  .pf-tables-row {
    grid-template-columns: 1fr;
  }
}
</style>