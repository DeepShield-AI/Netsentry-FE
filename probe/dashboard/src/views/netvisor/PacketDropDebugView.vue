<template>
  <div class="pd-page">
    <!-- Header -->
    <div class="pd-header">
      <h2 class="pd-title">丢包诊断 <span class="pd-subtitle">Packet Drop Debug</span></h2>
      <div class="pd-header-right">
        <span class="pd-ts">{{ timestamp }}</span>
        <button class="pd-refresh-btn" @click="refresh" :disabled="loading">{{ loading ? '刷新中...' : '🔄 刷新' }}</button>
        <label class="pd-auto-label"><input type="checkbox" v-model="autoRefresh" /> 自动刷新 (3s)</label>
      </div>
    </div>

    <!-- Pipeline overview: horizontal stages -->
    <div class="pd-card pd-pipeline-card">
      <div class="pd-card-title">数据管线概览</div>
      <div class="pd-pipeline">
        <div class="pd-stage">
          <div class="pd-stage-label">网卡 (NIC)</div>
          <div class="pd-stage-kpi">
            <span class="pd-kpi-val">{{ fmtN(capture.rx_packets) }}</span>
            <span class="pd-kpi-unit">pkts</span>
          </div>
          <div class="pd-stage-detail">{{ fmtBytes(capture.rx_bytes) }}</div>
        </div>
        <div class="pd-arrow" :class="{ 'pd-arrow-warn': capture.ipc_drop_pct > 0 }">→</div>
        <div class="pd-stage" :class="{ 'pd-stage-warn': capture.ipc_drop_pct > 0 }">
          <div class="pd-stage-label">IPC Ring</div>
          <div class="pd-stage-kpi">
            <span class="pd-kpi-val">{{ fmtN(capture.ipc_pushed) }}</span>
            <span class="pd-kpi-unit">pushed</span>
          </div>
          <div class="pd-stage-drop" v-if="capture.ipc_drops > 0">
            ⚠ 丢弃 {{ fmtN(capture.ipc_drops) }} ({{ capture.ipc_drop_pct.toFixed(4) }}%)
          </div>
          <div class="pd-stage-ok" v-else>✓ 零丢弃</div>
        </div>
        <div class="pd-arrow" :class="{ 'pd-arrow-warn': storeData.drop_pct > 0 }">→</div>
        <div class="pd-stage" :class="{ 'pd-stage-warn': storeData.drop_pct > 0 }">
          <div class="pd-stage-label">Agent → 存储</div>
          <div class="pd-stage-kpi">
            <span class="pd-kpi-val">{{ fmtN(storeData.inserted) }}</span>
            <span class="pd-kpi-unit">inserted</span>
          </div>
          <div class="pd-stage-drop" v-if="storeData.dropped > 0">
            ⚠ 丢弃 {{ fmtN(storeData.dropped) }} ({{ storeData.drop_pct.toFixed(4) }}%)
          </div>
          <div class="pd-stage-ok" v-else>✓ 零丢弃</div>
          <div class="pd-stage-detail" v-if="storeData.last_error">❌ {{ storeData.last_error }}</div>
        </div>
      </div>
    </div>

    <!-- KPI Grid -->
    <div class="pd-row">
      <div class="pd-card pd-kpi-card" :class="{ 'pd-kpi-alert': capture.ipc_drop_pct > 0 }">
        <div class="pd-kpi-title">IPC 丢包率 <span class="pd-kpi-tag">近期</span></div>
        <div class="pd-kpi-big" :class="capture.ipc_drop_pct > 0 ? 'pd-red' : 'pd-green'">{{ capture.ipc_drop_pct.toFixed(4) }}%</div>
        <div class="pd-kpi-sub">{{ fmtN(capture.ipc_dropped_per_s) }}/s 丢 · {{ fmtN(capture.ipc_pushed_per_s) }}/s 推送</div>
        <div class="pd-kpi-hint">累计 {{ (capture.ipc_drop_pct_total || 0).toFixed(2) }}% ({{ fmtN(capture.ipc_drops) }}/{{ fmtN(capture.ipc_pushed + capture.ipc_drops) }})</div>
      </div>
      <div class="pd-card pd-kpi-card" :class="{ 'pd-kpi-alert': storeData.drop_pct > 0 }">
        <div class="pd-kpi-title">存储丢包率</div>
        <div class="pd-kpi-big" :class="storeData.drop_pct > 0 ? 'pd-red' : 'pd-green'">{{ storeData.drop_pct.toFixed(4) }}%</div>
        <div class="pd-kpi-sub">{{ fmtN(storeData.dropped) }} / {{ fmtN(storeData.pushed) }}</div>
      </div>
      <div class="pd-card pd-kpi-card">
        <div class="pd-kpi-title">SYN-ACK 应答率</div>
        <div class="pd-kpi-big" :class="synAckRate < 50 ? 'pd-yellow' : 'pd-green'">{{ synAckRate.toFixed(1) }}%</div>
        <div class="pd-kpi-sub">SYN {{ fmtN(tcp.syn_count) }} → ACK {{ fmtN(tcp.synack_count) }}</div>
        <div class="pd-kpi-hint">含扫描/探测/不可达，非真实丢包</div>
      </div>
      <div class="pd-card pd-kpi-card">
        <div class="pd-kpi-title">TCP 平均延迟</div>
        <div class="pd-kpi-big">{{ tcp.avg_latency_ms.toFixed(2) }} ms</div>
        <div class="pd-kpi-sub">重传 {{ fmtN(tcp.retransmits) }}</div>
      </div>
    </div>

    <!-- Detail tables row -->
    <div class="pd-row pd-row-2">
      <!-- Pipeline Counters -->
      <div class="pd-card">
        <div class="pd-card-title">管线计数器</div>
        <table class="pd-table">
          <thead><tr><th>指标</th><th>值</th><th>说明</th></tr></thead>
          <tbody>
            <tr v-for="c in pipelineRows" :key="c.key" :class="{ 'pd-row-warn': c.warn }">
              <td class="mono">{{ c.key }}</td>
              <td class="mono pd-val">{{ fmtN(c.val) }}</td>
              <td class="pd-desc">{{ c.desc }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Store details -->
      <div class="pd-card">
        <div class="pd-card-title">存储管线</div>
        <table class="pd-table">
          <thead><tr><th>指标</th><th>值</th></tr></thead>
          <tbody>
            <tr><td>pushed</td><td class="mono">{{ fmtN(storeData.pushed) }}</td></tr>
            <tr><td>inserted</td><td class="mono">{{ fmtN(storeData.inserted) }}</td></tr>
            <tr :class="{ 'pd-row-warn': storeData.dropped > 0 }"><td>dropped</td><td class="mono pd-red">{{ fmtN(storeData.dropped) }}</td></tr>
            <tr><td>batch_ok</td><td class="mono">{{ fmtN(storeData.batch_ok) }}</td></tr>
            <tr :class="{ 'pd-row-warn': storeData.batch_fail > 0 }"><td>batch_fail</td><td class="mono pd-red">{{ fmtN(storeData.batch_fail) }}</td></tr>
            <tr :class="{ 'pd-row-warn': storeData.backpressure_hits > 0 }"><td>backpressure_hits</td><td class="mono">{{ fmtN(storeData.backpressure_hits) }}</td></tr>
            <tr v-if="storeData.last_error"><td>last_error</td><td class="pd-err">{{ storeData.last_error }}</td></tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- NIC Drops + Softnet -->
    <div class="pd-row pd-row-2">
      <div class="pd-card">
        <div class="pd-card-title">网卡丢包 (Kernel)</div>
        <table class="pd-table" v-if="nicDrops.length">
          <thead><tr><th>接口</th><th>RX Dropped</th><th>TX Dropped</th><th>RX Errors</th><th>TX Errors</th><th>Overruns</th></tr></thead>
          <tbody>
            <tr v-for="n in nicDrops" :key="n.name" :class="{ 'pd-row-warn': n.rx_dropped > 0 || n.rx_errors > 0 }">
              <td class="mono"><strong>{{ n.name }}</strong></td>
              <td class="mono" :class="{ 'pd-red': n.rx_dropped > 0 }">{{ fmtN(n.rx_dropped) }}</td>
              <td class="mono" :class="{ 'pd-red': n.tx_dropped > 0 }">{{ fmtN(n.tx_dropped) }}</td>
              <td class="mono" :class="{ 'pd-red': n.rx_errors > 0 }">{{ fmtN(n.rx_errors) }}</td>
              <td class="mono" :class="{ 'pd-red': n.tx_errors > 0 }">{{ fmtN(n.tx_errors) }}</td>
              <td class="mono">{{ fmtN(n.rx_overruns) }}</td>
            </tr>
          </tbody>
        </table>
        <div v-else class="pd-empty">所有接口零丢包 ✓</div>
      </div>

      <div class="pd-card">
        <div class="pd-card-title">CPU Softnet 统计</div>
        <table class="pd-table" v-if="softnet.length">
          <thead><tr><th>CPU</th><th>Processed</th><th>Dropped</th><th>Time Squeeze</th></tr></thead>
          <tbody>
            <tr v-for="s in softnet" :key="s.cpu" :class="{ 'pd-row-warn': s.dropped > 0 }">
              <td class="mono">CPU {{ s.cpu }}</td>
              <td class="mono">{{ fmtN(s.processed) }}</td>
              <td class="mono" :class="{ 'pd-red': s.dropped > 0 }">{{ fmtN(s.dropped) }}</td>
              <td class="mono" :class="{ 'pd-red': s.time_squeeze > 0 }">{{ fmtN(s.time_squeeze) }}</td>
            </tr>
          </tbody>
        </table>
        <div v-else class="pd-empty">无数据</div>
      </div>
    </div>

    <!-- Drop Trend Chart -->
    <div class="pd-card">
      <div class="pd-card-title">丢包趋势 (IPC + Store)</div>
      <div class="pd-chart" ref="dropChartEl"></div>
    </div>

    <!-- Log viewer -->
    <div class="pd-card">
      <div class="pd-card-title">相关日志 <span class="pd-log-count">({{ logs.length }} 条)</span></div>
      <div class="pd-log-wrap">
        <div v-if="!logs.length" class="pd-empty">无丢包相关日志 ✓</div>
        <div v-for="(l, i) in logs" :key="i" class="pd-log-line">
          <span class="pd-log-file">{{ l.file }}</span>
          <span class="pd-log-text" :class="{ 'pd-log-err': isError(l.line) }">{{ l.line }}</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, watch, computed } from 'vue'
import * as echarts from 'echarts'

const timestamp = ref('—')
const loading = ref(false)
const autoRefresh = ref(true)
let timer: ReturnType<typeof setInterval> | null = null

const capture = ref<any>({ rx_packets: 0, rx_bytes: 0, ipc_pushed: 0, ipc_drops: 0, ipc_drop_pct: 0, ipc_drop_pct_total: 0, ipc_pushed_per_s: 0, ipc_dropped_per_s: 0, flow_count: 0 })
const storeData = ref<any>({ pushed: 0, dropped: 0, drop_pct: 0, inserted: 0, batch_ok: 0, batch_fail: 0, backpressure_hits: 0, last_error: '' })
const tcp = ref<any>({ syn_count: 0, synack_count: 0, syn_loss_pct: 0, retransmits: 0, avg_latency_ms: 0 })
const pipelineData = ref<any>({})
const nicDrops = ref<any[]>([])
const softnet = ref<any[]>([])
const logs = ref<any[]>([])

// Drop trend buffers
const trendBuf: { t: string; ipc: number; store: number }[] = []
const dropChartEl = ref<HTMLElement | null>(null)
let dropChart: echarts.ECharts | null = null

const synAckRate = computed(() => {
  const s = tcp.value.syn_count || 0
  if (s === 0) return 100
  return (tcp.value.synack_count || 0) / s * 100
})

const pipelineDesc: Record<string, string> = {
  packets_received: '从 IPC 接收的数据包总数',
  bytes_received: '累计接收字节数',
  flows_seen: '已识别的流快照帧',
  parse_errors: '协议解析错误数',
  tcp_retransmits: 'TCP 重传计数',
  ipc_backpressure: 'IPC 环形缓冲背压事件',
  flow_evictions: '流表驱逐（容量满）',
  flow_filtered: 'TCP 流过滤（SYN扫描等）',
  worker_restarts: 'Capture worker 重启次数',
  worker_stalls: 'Worker 停顿检测次数',
  iface_down_seconds: '网卡 down 累计秒数',
  pcap_skipped: 'PCAP 存储跳过帧数',
  dropped_ipc: 'IPC 报告的丢弃帧数',
  syn_count: 'TCP SYN 包总数',
  synack_count: 'TCP SYN-ACK 包总数',
}

const pipelineRows = computed(() => {
  const d = pipelineData.value || {}
  return Object.keys(pipelineDesc).map(k => ({
    key: k,
    val: d[k] || 0,
    desc: pipelineDesc[k],
    warn: (k === 'parse_errors' || k === 'ipc_backpressure' || k === 'flow_evictions' ||
           k === 'worker_restarts' || k === 'worker_stalls' || k === 'dropped_ipc') && d[k] > 0,
  }))
})

function fmtN(n: number): string {
  if (n == null) return '0'
  if (n >= 1e9) return (n / 1e9).toFixed(2) + 'G'
  if (n >= 1e6) return (n / 1e6).toFixed(2) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(Math.round(n))
}
function fmtBytes(b: number): string {
  if (b >= 1e12) return (b / 1e12).toFixed(1) + ' TB'
  if (b >= 1e9) return (b / 1e9).toFixed(1) + ' GB'
  if (b >= 1e6) return (b / 1e6).toFixed(1) + ' MB'
  return (b / 1e3).toFixed(0) + ' KB'
}
function isError(line: string): boolean {
  const l = line.toLowerCase()
  return l.includes('error') || l.includes('fail') || l.includes('drop')
}
function tsLabel(): string {
  return new Date().toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

function initChart() {
  if (!dropChartEl.value) return
  dropChart = echarts.init(dropChartEl.value)
  dropChart.setOption({
    tooltip: { trigger: 'axis' },
    legend: { data: ['IPC 丢弃', 'Store 丢弃'], top: 4 },
    grid: { left: 60, right: 20, top: 36, bottom: 28 },
    xAxis: { type: 'category', data: [], boundaryGap: false },
    yAxis: { type: 'value', axisLabel: { fontSize: 10 }, splitLine: { lineStyle: { type: 'dashed' } } },
    series: [
      { name: 'IPC 丢弃', type: 'line', data: [], smooth: true, symbol: 'none', itemStyle: { color: '#f56c6c' }, areaStyle: { opacity: 0.15, color: '#f56c6c' } },
      { name: 'Store 丢弃', type: 'line', data: [], smooth: true, symbol: 'none', itemStyle: { color: '#e6a23c' }, areaStyle: { opacity: 0.15, color: '#e6a23c' } },
    ],
  })
}

function updateChart() {
  if (!dropChart) return
  dropChart.setOption({
    xAxis: { data: trendBuf.map(p => p.t) },
    series: [
      { data: trendBuf.map(p => p.ipc) },
      { data: trendBuf.map(p => p.store) },
    ],
  })
}

let prevIpcDrops = 0
let prevStoreDrops = 0

async function refresh() {
  loading.value = true
  try {
    const [mainResp, softnetResp] = await Promise.all([
      fetch('/debug/packet-drops').then(r => r.json()).catch(() => ({})),
      fetch('/debug/softnet').then(r => r.json()).catch(() => ({})),
    ])

    timestamp.value = mainResp.timestamp || '—'
    capture.value = mainResp.capture || capture.value
    storeData.value = mainResp.store || storeData.value
    tcp.value = mainResp.tcp || tcp.value
    pipelineData.value = mainResp.pipeline || {}
    nicDrops.value = mainResp.nic_drops || []
    logs.value = mainResp.logs || []
    softnet.value = softnetResp.softnet || []

    // Update trend
    const curIpc = capture.value.ipc_drops || 0
    const curStore = storeData.value.dropped || 0
    const deltaIpc = prevIpcDrops > 0 ? Math.max(0, curIpc - prevIpcDrops) : 0
    const deltaStore = prevStoreDrops > 0 ? Math.max(0, curStore - prevStoreDrops) : 0
    prevIpcDrops = curIpc
    prevStoreDrops = curStore
    trendBuf.push({ t: tsLabel(), ipc: deltaIpc, store: deltaStore })
    if (trendBuf.length > 120) trendBuf.shift()
    updateChart()
  } catch (e) {
    console.error('packet-drop refresh failed', e)
  }
  loading.value = false
}

watch(autoRefresh, (v) => {
  if (timer) clearInterval(timer)
  timer = null
  if (v) timer = setInterval(refresh, 3000)
})

function handleResize() { dropChart?.resize() }

onMounted(() => {
  initChart()
  refresh()
  timer = setInterval(refresh, 3000)
  window.addEventListener('resize', handleResize)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  dropChart?.dispose()
  window.removeEventListener('resize', handleResize)
})
</script>

<style scoped>
.pd-page { padding: 0 4px; }
.pd-header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 16px; }
.pd-title { font-size: 18px; font-weight: 700; color: #303133; margin: 0; }
.pd-subtitle { font-size: 12px; color: #909399; font-weight: 400; margin-left: 8px; }
.pd-header-right { display: flex; align-items: center; gap: 12px; }
.pd-ts { font-size: 12px; color: #909399; }
.pd-refresh-btn { padding: 4px 14px; border: 1px solid #dcdfe6; border-radius: 4px; background: #fff; cursor: pointer; font-size: 13px; }
.pd-refresh-btn:hover { border-color: #409eff; color: #409eff; }
.pd-auto-label { font-size: 12px; color: #606266; display: flex; align-items: center; gap: 4px; }

/* Pipeline */
.pd-pipeline-card { margin-bottom: 16px; }
.pd-pipeline { display: flex; align-items: stretch; gap: 0; }
.pd-stage { flex: 1; text-align: center; padding: 16px 12px; background: #f8fafb; border: 1px solid #e8e8e8; border-radius: 6px; transition: all 0.3s; }
.pd-stage-warn { background: #fff6f6; border-color: #f56c6c; }
.pd-stage-label { font-size: 12px; color: #909399; font-weight: 600; margin-bottom: 6px; text-transform: uppercase; }
.pd-stage-kpi { margin: 4px 0; }
.pd-kpi-val { font-size: 22px; font-weight: 700; color: #303133; }
.pd-kpi-unit { font-size: 11px; color: #909399; margin-left: 4px; }
.pd-stage-detail { font-size: 11px; color: #909399; margin-top: 4px; }
.pd-stage-drop { font-size: 12px; color: #f56c6c; font-weight: 600; margin-top: 4px; }
.pd-stage-ok { font-size: 12px; color: #67c23a; margin-top: 4px; }
.pd-arrow { display: flex; align-items: center; font-size: 24px; color: #c0c4cc; padding: 0 8px; font-weight: 700; }
.pd-arrow-warn { color: #f56c6c; }

/* Rows */
.pd-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: 16px; margin-bottom: 16px; }
.pd-row-2 { grid-template-columns: repeat(2, 1fr); }
.pd-card { background: #fff; border-radius: 6px; padding: 16px; box-shadow: 0 1px 4px rgba(0,0,0,0.06); border: 1px solid #e8e8e8; margin-bottom: 16px; }
.pd-card-title { font-size: 14px; font-weight: 600; color: #303133; margin-bottom: 12px; }

/* KPI Cards */
.pd-kpi-card { text-align: center; }
.pd-kpi-alert { border-color: #f56c6c; background: #fff6f6; }
.pd-kpi-title { font-size: 12px; color: #909399; }
.pd-kpi-big { font-size: 28px; font-weight: 700; margin: 6px 0 4px; }
.pd-kpi-sub { font-size: 11px; color: #909399; }
.pd-green { color: #67c23a; }
.pd-yellow { color: #e6a23c; }
.pd-red { color: #f56c6c; }
.pd-kpi-hint { font-size: 10px; color: #b0b0b0; margin-top: 4px; }
.pd-kpi-tag { font-size: 10px; color: #409eff; background: #ecf5ff; border-radius: 3px; padding: 1px 5px; margin-left: 4px; vertical-align: middle; }

/* Tables */
.pd-table { width: 100%; border-collapse: collapse; font-size: 13px; }
.pd-table th { text-align: left; padding: 8px; background: #fafafa; color: #606266; font-weight: 600; border-bottom: 1px solid #ebeef5; }
.pd-table td { padding: 8px; border-bottom: 1px solid #ebeef5; color: #303133; }
.pd-table tr:last-child td { border-bottom: none; }
.pd-row-warn { background: #fff8f0; }
.pd-val { font-weight: 600; }
.pd-desc { font-size: 11px; color: #909399; }
.pd-err { color: #f56c6c; font-size: 12px; word-break: break-all; }
.pd-empty { text-align: center; color: #67c23a; padding: 16px; font-size: 13px; }
.mono { font-family: 'SF Mono', 'Menlo', 'Consolas', monospace; font-size: 12px; }

/* Chart */
.pd-chart { height: 200px; width: 100%; }

/* Log viewer */
.pd-log-count { font-size: 12px; color: #909399; font-weight: 400; }
.pd-log-wrap { max-height: 400px; overflow-y: auto; background: #1e1e1e; border-radius: 4px; padding: 8px; }
.pd-log-line { display: flex; gap: 8px; font-family: 'SF Mono', 'Menlo', 'Consolas', monospace; font-size: 11px; line-height: 1.6; color: #d4d4d4; padding: 1px 4px; border-bottom: 1px solid #2d2d2d; }
.pd-log-file { color: #569cd6; min-width: 140px; flex-shrink: 0; }
.pd-log-text { white-space: pre-wrap; word-break: break-all; }
.pd-log-err { color: #f56c6c; }
</style>
