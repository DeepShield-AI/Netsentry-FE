<template>
  <div class="page">
    <!-- ── L7 KPI 卡片 ──────────────────────────────────── -->
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="HTTP 请求" :value="formatNumber(stats?.http_parsed ?? 0)"
                  sub="深度解析" :icon="ChromeFilled" tone="#3b82f6" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="DNS 查询" :value="formatNumber(stats?.dns_parsed ?? 0)"
                  sub="深度解析" :icon="Search" tone="#22c55e" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="TLS 握手" :value="formatNumber(stats?.tls_parsed ?? 0)"
                  sub="JA3 / SNI" :icon="Lock" tone="#f59e0b" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="nDPI 已识别" :value="formatNumber(stats?.ndpi_classified ?? 0)"
                  sub="应用协议分类" :icon="Promotion" tone="#8b5cf6" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="风险标记" :value="formatNumber(stats?.ndpi_risk_flagged ?? 0)"
                  sub="安全告警" :icon="WarningFilled" tone="#ef4444" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="活跃应用" :value="formatNumber(activeAppCount)"
                  :sub="'Top: ' + topAppName" :icon="DataLine" tone="#64748b" />
      </el-col>
    </el-row>

    <!-- ── 图表行：应用协议分布 + Top 应用排行 ──────────── -->
    <el-row :gutter="14" class="body-row">
      <el-col :xs="24" :md="12">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="section-header">
              <el-icon><PieChart /></el-icon>
              <span>应用协议分布（nDPI 实时）</span>
              <span class="muted small">Top {{ appPieData.length }}</span>
            </div>
          </template>
          <div ref="pieEl" class="chart-canvas"></div>
        </el-card>
      </el-col>
      <el-col :xs="24" :md="12">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="section-header">
              <el-icon><Histogram /></el-icon>
              <span>Top 应用协议流量排行</span>
              <span class="muted small">实时</span>
            </div>
          </template>
          <div ref="barEl" class="chart-canvas"></div>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── 应用层流表（全量 nDPI 深度提取）──────────────── -->
    <el-card shadow="never" class="body-row">
      <template #header>
        <div class="section-header">
          <el-icon><Grid /></el-icon>
          <span>应用层流量明细</span>
          <el-tag size="small" :type="mode === 'history' ? 'success' : 'info'" class="count-tag" disable-transitions>
            {{ mode === 'history' ? `历史 ${historyTotal} 条` : `${tableRows.length} / ${allFlows.length}` }}
          </el-tag>
          <div class="table-toolbar">
            <el-radio-group v-model="mode" size="small" @change="onModeChange">
              <el-radio-button value="live">实时</el-radio-button>
              <el-radio-button value="history" :disabled="chDisabled">历史</el-radio-button>
            </el-radio-group>
            <el-date-picker v-if="mode === 'history' && !chDisabled"
              v-model="range" type="datetimerange" size="small" range-separator="至"
              start-placeholder="开始" end-placeholder="结束" :shortcuts="rangeShortcuts"
              value-format="YYYY-MM-DDTHH:mm:ss.SSSZ" @change="onRangeChange" style="width: 360px" />
            <el-input v-model="flowSearch" placeholder="搜索协议 / IP / 主机名…" clearable
                      :prefix-icon="Search" size="small" style="width: 220px" />
            <el-select v-model="flowCategoryFilter" placeholder="分类" clearable size="small" style="width: 120px">
              <el-option v-for="c in categoryOptions" :key="c" :label="c" :value="c" />
            </el-select>
            <el-select v-model="flowDirectionFilter" placeholder="方向" clearable size="small" style="width: 100px">
              <el-option label="入站" value="inbound" />
              <el-option label="出站" value="outbound" />
              <el-option label="内部" value="internal" />
            </el-select>
            <el-button size="small" :icon="Refresh" @click="reload">刷新</el-button>
          </div>
        </div>
      </template>

      <el-table :data="tableRows" v-loading="detailLoading" size="small" stripe :max-height="520"
                :default-sort="{ prop: 'timestamp', order: 'descending' }"
                :row-class-name="riskRowClass"
                empty-text="暂无数据，等待 Capture 抓包…">
        <el-table-column prop="timestamp" label="时间" width="170" sortable>
          <template #default="{ row }"><span class="mono xs">{{ formatTime(row.timestamp) }}</span></template>
        </el-table-column>
        <el-table-column label="L4" width="62" align="center">
          <template #default="{ row }">
            <el-tag size="small" :type="l4TagType(row.five_tuple.protocol)" disable-transitions>
              {{ row.five_tuple.protocol }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="源地址" min-width="140">
          <template #default="{ row }">
            <span class="mono xs">{{ prettyIP(row.five_tuple.src_ip) }}<span class="port">:{{ row.five_tuple.src_port }}</span></span>
          </template>
        </el-table-column>
        <el-table-column label="目的地址" min-width="140">
          <template #default="{ row }">
            <span class="mono xs">{{ prettyIP(row.five_tuple.dst_ip) }}<span class="port">:{{ row.five_tuple.dst_port }}</span></span>
          </template>
        </el-table-column>
        <el-table-column label="应用协议" width="195">
          <template #default="{ row }">
            <span class="proto-stack">
              <el-tag v-if="row.master_proto" size="small" type="info" disable-transitions>{{ row.master_proto }}</el-tag>
              <span v-if="row.master_proto && row.app_proto && row.master_proto !== row.app_proto" class="proto-sep">/</span>
              <el-tag v-if="row.app_proto && row.app_proto !== row.master_proto" size="small" type="success" disable-transitions>{{ row.app_proto }}</el-tag>
            </span>
          </template>
        </el-table-column>
        <el-table-column prop="category" label="分类" width="100">
          <template #default="{ row }">
            <span class="small muted">{{ row.category || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="主机名 / SNI" min-width="170">
          <template #default="{ row }">
            <span class="mono xs host-cell" :title="row.host">{{ ellipsis(row.host, 34) || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="方向" width="70" align="center">
          <template #default="{ row }">
            <span :class="'dir dir-' + (row.direction || 'unknown')">{{ dirLabel(row.direction) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="packet_count" label="包数" width="72" align="right" sortable>
          <template #default="{ row }">{{ formatNumber(row.packet_count) }}</template>
        </el-table-column>
        <el-table-column prop="bytes_count" label="字节" width="90" align="right" sortable>
          <template #default="{ row }">{{ formatBytes(row.bytes_count) }}</template>
        </el-table-column>
        <el-table-column prop="duration_ms" label="时长" width="82" align="right" sortable>
          <template #default="{ row }">{{ formatDurationMs(row.duration_ms) }}</template>
        </el-table-column>
        <el-table-column label="nDPI 风险" width="160">
          <template #default="{ row }">
            <template v-if="row.ndpi_risk">
              <el-tag v-for="r in decodeRisks(row.ndpi_risk)" :key="r.bit" size="small"
                      :type="r.severity === 'critical' ? 'danger' : r.severity === 'error' ? 'danger' : r.severity === 'warning' ? 'warning' : 'info'"
                      class="risk-tag" disable-transitions :title="r.name">
                {{ r.short }}
              </el-tag>
            </template>
            <span v-else class="muted small">—</span>
          </template>
        </el-table-column>
        <el-table-column label="进程" width="100">
          <template #default="{ row }">
            <span v-if="row.process_name" class="mono xs" :title="row.process_exe">{{ ellipsis(row.process_name, 14) }}</span>
            <span v-else class="muted small">—</span>
          </template>
        </el-table-column>
      </el-table>

      <div v-if="mode === 'history'" class="pager">
        <el-pagination size="small" layout="total, sizes, prev, pager, next, jumper"
          :total="historyTotal" :page-sizes="[50, 100, 200, 500]" :page-size="pageSize" :current-page="page"
          @size-change="onPageSizeChange" @current-change="onPageChange" />
      </div>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts/core'
import { PieChart as PieChartComponent, BarChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { ChromeFilled, DataLine, Lock, Promotion, Refresh, Search, WarningFilled } from '@element-plus/icons-vue'

import StatCard from '@/components/StatCard.vue'
import { useProbeStore } from '@/stores/probe'
import { api } from '@/api/client'
import type { Flow, HistoryQuery } from '@/api/types'
import { ellipsis, formatBytes, formatDurationMs, formatNumber, formatTime, prettyIP } from '@/utils/format'

echarts.use([PieChartComponent, BarChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])

const store = useProbeStore()
const stats = computed(() => store.stats)

// ── 应用协议统计（从 nDPI 直方图）──
const appPieData = computed(() => {
  const rows = store.ndpi?.protocols ?? []
  const totals = new Map<string, number>()
  for (const r of rows) {
    const name = r.app_name || r.master_name
    if (name) totals.set(name, (totals.get(name) ?? 0) + r.count)
  }
  return [...totals.entries()]
    .sort((a, b) => b[1] - a[1])
    .slice(0, 15)
    .map(([name, value]) => ({ name, value }))
})

const appBarData = computed(() => {
  const rows = store.ndpi?.protocols ?? []
  const totals = new Map<string, number>()
  for (const r of rows) {
    const name = r.app_name || r.master_name
    if (name && r.count > 0) totals.set(name, (totals.get(name) ?? 0) + r.count)
  }
  return [...totals.entries()]
    .sort((a, b) => b[1] - a[1])
    .slice(0, 15)
    .reverse()
})

const activeAppCount = computed(() => {
  const rows = store.ndpi?.protocols ?? []
  const seen = new Set<string>()
  for (const r of rows) {
    const name = r.app_name || r.master_name
    if (name && r.count > 0) seen.add(name)
  }
  return seen.size
})

const topAppName = computed(() => appPieData.value[0]?.name ?? '—')

// ── 流加载 ──
const allFlows = ref<Flow[]>([])

async function loadFlows() {
  try { allFlows.value = await api.recentFlows(500) } catch { /* ignore */ }
}

// ── 分类选项（从流数据动态提取）──
const categoryOptions = computed(() => {
  const cats = new Set<string>()
  for (const f of allFlows.value) {
    if (f.category) cats.add(f.category)
  }
  return [...cats].sort()
})

// ── 流表筛选 ──
const flowSearch = ref('')
const flowCategoryFilter = ref('')
const flowDirectionFilter = ref('')

function applyClientFilters(src: Flow[]): Flow[] {
  let list = src
  const cat = flowCategoryFilter.value
  const dir = flowDirectionFilter.value
  const q = flowSearch.value.toLowerCase().trim()

  if (cat) list = list.filter(f => f.category === cat)
  if (dir) list = list.filter(f => f.direction === dir)

  if (q) {
    list = list.filter(f => {
      const haystack = [
        f.five_tuple.src_ip, f.five_tuple.dst_ip,
        f.master_proto, f.app_proto, f.category,
        f.host, f.process_name, f.five_tuple.protocol,
      ].filter(Boolean).join(' ').toLowerCase()
      return haystack.includes(q)
    })
  }
  return list
}
const filteredFlows = computed(() => applyClientFilters(allFlows.value))

// ── 实时/历史 数据源（仅作用于明细表；图表/KPI 始终用实时样本）──
type Mode = 'live' | 'history'
const mode = ref<Mode>('live')
const chDisabled = ref(false)
const range = ref<[string, string] | null>(null)
const page = ref(1)
const pageSize = ref(100)
const historyTotal = ref(0)
const detailRows = ref<Flow[]>([])
const detailLoading = ref(false)
const rangeShortcuts = [
  { text: '最近 1 小时', value: () => rangeFromMin(60) },
  { text: '最近 24 小时', value: () => rangeFromMin(60 * 24) },
  { text: '最近 7 天', value: () => rangeFromMin(60 * 24 * 7) },
]
function rangeFromMin(min: number): [Date, Date] {
  const end = new Date()
  return [new Date(end.getTime() - min * 60 * 1000), end]
}
const tableRows = computed(() =>
  mode.value === 'history' ? applyClientFilters(detailRows.value) : filteredFlows.value,
)
async function fetchHistory() {
  detailLoading.value = true
  try {
    const params: HistoryQuery = {
      since: range.value?.[0],
      until: range.value?.[1],
      q: flowSearch.value.trim() || undefined,
      dir: flowDirectionFilter.value || undefined,
      limit: pageSize.value,
      offset: (page.value - 1) * pageSize.value,
    }
    const env = await api.historyFlows(params)
    if (env.disabled) { chDisabled.value = true; mode.value = 'live'; return }
    detailRows.value = env.items
    historyTotal.value = env.total
  } catch { detailRows.value = []; historyTotal.value = 0 } finally { detailLoading.value = false }
}
function reload() {
  if (mode.value === 'history') void fetchHistory()
  else void loadFlows()
}
function onModeChange() {
  page.value = 1
  if (mode.value === 'history' && !range.value) {
    const [s, e] = rangeFromMin(60 * 24)
    range.value = [s.toISOString(), e.toISOString()]
  }
  reload()
}
function onRangeChange() { page.value = 1; void fetchHistory() }
function onPageChange(p: number) { page.value = p; void fetchHistory() }
function onPageSizeChange(s: number) { pageSize.value = s; page.value = 1; void fetchHistory() }
let searchTimer: number | null = null
watch([flowSearch, flowDirectionFilter], () => {
  if (mode.value !== 'history') return
  if (searchTimer != null) window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => { page.value = 1; void fetchHistory() }, 300)
})

// ── 标签 helpers ──
function l4TagType(proto: string): string {
  if (proto === 'TCP') return 'primary'
  if (proto === 'UDP') return 'success'
  if (proto === 'ICMP') return 'warning'
  return 'info'
}
function dirLabel(dir?: string): string {
  if (dir === 'inbound') return '↓ 入'
  if (dir === 'outbound') return '↑ 出'
  if (dir === 'internal') return '↔ 内'
  return '?'
}

// ── nDPI 风险位图解码 ──
interface DecodedRisk { bit: number; name: string; short: string; severity: string }

const RISK_CATALOGUE: { bit: number; name: string; short: string; severity: string }[] = [
  { bit: 1, name: 'URL Possible XSS', short: 'XSS', severity: 'critical' },
  { bit: 2, name: 'URL Possible SQL Injection', short: 'SQLi', severity: 'critical' },
  { bit: 3, name: 'URL Possible RCE Injection', short: 'RCE', severity: 'critical' },
  { bit: 4, name: 'Binary Application Transfer', short: 'BinXfer', severity: 'warning' },
  { bit: 5, name: 'Known Proto on Non-Std Port', short: 'NonStd', severity: 'info' },
  { bit: 6, name: 'TLS Self-Signed Cert', short: 'SelfSign', severity: 'warning' },
  { bit: 7, name: 'TLS Obsolete Version', short: 'OldTLS', severity: 'error' },
  { bit: 8, name: 'TLS Weak Cipher', short: 'WeakCiph', severity: 'error' },
  { bit: 9, name: 'TLS Certificate Expired', short: 'CertExp', severity: 'error' },
  { bit: 10, name: 'TLS Certificate Mismatch', short: 'CertMis', severity: 'error' },
  { bit: 11, name: 'Suspicious User Agent', short: 'SusUA', severity: 'warning' },
  { bit: 12, name: 'Numeric IP Host', short: 'NumIP', severity: 'warning' },
  { bit: 13, name: 'Suspicious URL', short: 'SusURL', severity: 'warning' },
  { bit: 14, name: 'Suspicious Header', short: 'SusHdr', severity: 'warning' },
  { bit: 15, name: 'TLS Not Carrying HTTPS', short: 'NoHTTPS', severity: 'info' },
  { bit: 16, name: 'Suspicious DGA Domain', short: 'DGA', severity: 'error' },
  { bit: 17, name: 'Malformed Packet', short: 'Malform', severity: 'warning' },
  { bit: 18, name: 'SSH Obsolete Client', short: 'OldSSHc', severity: 'warning' },
  { bit: 19, name: 'SSH Obsolete Server', short: 'OldSSHs', severity: 'warning' },
  { bit: 20, name: 'SMB Insecure Version', short: 'OldSMB', severity: 'error' },
  { bit: 21, name: 'TLS Suspicious ESNI', short: 'ESNI', severity: 'warning' },
  { bit: 22, name: 'Unsafe Protocol', short: 'Unsafe', severity: 'warning' },
  { bit: 23, name: 'DNS Suspicious Traffic', short: 'DnsSus', severity: 'warning' },
  { bit: 24, name: 'TLS Missing SNI', short: 'NoSNI', severity: 'info' },
  { bit: 25, name: 'HTTP Suspicious Content', short: 'SusCont', severity: 'warning' },
  { bit: 26, name: 'Risky ASN', short: 'BadASN', severity: 'warning' },
  { bit: 27, name: 'Risky Domain', short: 'BadDom', severity: 'error' },
  { bit: 28, name: 'Malicious JA3', short: 'BadJA3', severity: 'error' },
  { bit: 29, name: 'Malicious SHA1 Cert', short: 'BadCert', severity: 'error' },
  { bit: 30, name: 'Desktop/File Sharing', short: 'RDP/SMB', severity: 'info' },
  { bit: 31, name: 'TLS Uncommon ALPN', short: 'ALPN', severity: 'info' },
  { bit: 32, name: 'TLS Cert Validity Too Long', short: 'LongCrt', severity: 'warning' },
  { bit: 33, name: 'TLS Suspicious Extension', short: 'SusExt', severity: 'warning' },
  { bit: 34, name: 'TLS Fatal Alert', short: 'TLSFat', severity: 'error' },
  { bit: 35, name: 'Suspicious Entropy', short: 'Entropy', severity: 'warning' },
  { bit: 36, name: 'Clear-Text Credentials', short: 'Creds!', severity: 'error' },
  { bit: 37, name: 'DNS Large Packet', short: 'DnsLrg', severity: 'info' },
  { bit: 38, name: 'DNS Fragmented', short: 'DnsFrag', severity: 'info' },
  { bit: 39, name: 'Invalid Characters', short: 'BadChar', severity: 'warning' },
  { bit: 40, name: 'Possible Exploit', short: 'Exploit', severity: 'critical' },
  { bit: 41, name: 'TLS Cert About to Expire', short: 'CrtSoon', severity: 'warning' },
  { bit: 42, name: 'Punycode/IDN', short: 'IDN', severity: 'info' },
  { bit: 43, name: 'Error Code Detected', short: 'ErrCode', severity: 'info' },
  { bit: 44, name: 'Crawler/Bot', short: 'Bot', severity: 'info' },
  { bit: 45, name: 'Anonymous Subscriber', short: 'AnonSub', severity: 'warning' },
  { bit: 46, name: 'Unidirectional Traffic', short: 'UniDir', severity: 'info' },
  { bit: 47, name: 'HTTP Obsolete Server', short: 'OldHTTP', severity: 'warning' },
  { bit: 48, name: 'Periodic Flow', short: 'Beacon', severity: 'warning' },
  { bit: 49, name: 'Minor Issues', short: 'Minor', severity: 'info' },
  { bit: 50, name: 'TCP Issues', short: 'TCPIss', severity: 'info' },
  { bit: 51, name: 'Fully Encrypted', short: 'FullEnc', severity: 'info' },
  { bit: 52, name: 'TLS ALPN SNI Mismatch', short: 'ALPNMis', severity: 'warning' },
  { bit: 53, name: 'Malware Host Contacted', short: 'Malware', severity: 'critical' },
  { bit: 54, name: 'Binary Data Transfer', short: 'Binary', severity: 'info' },
  { bit: 55, name: 'Probing Attempt', short: 'Probe', severity: 'warning' },
  { bit: 56, name: 'Obfuscated Traffic', short: 'Obfusc', severity: 'warning' },
]

function decodeRisks(bitmap: number): DecodedRisk[] {
  if (!bitmap) return []
  const result: DecodedRisk[] = []
  for (const r of RISK_CATALOGUE) {
    if (bitmap & (1 << r.bit)) result.push(r)
    if (result.length >= 3) break
  }
  return result
}

function riskRowClass({ row }: { row: Flow }): string {
  if (!row.ndpi_risk) return ''
  const risks = decodeRisks(row.ndpi_risk)
  if (risks.some(r => r.severity === 'critical')) return 'risk-row-critical'
  if (risks.some(r => r.severity === 'error')) return 'risk-row-error'
  return ''
}

// ── ECharts ──
const pieEl = ref<HTMLElement>()
const barEl = ref<HTMLElement>()
let pieChart: echarts.ECharts | null = null
let barChart: echarts.ECharts | null = null

function initPie() {
  if (!pieEl.value) return
  pieChart = echarts.init(pieEl.value)
  pieChart.setOption({
    tooltip: { trigger: 'item', formatter: '{b}: {c} 流 ({d}%)' },
    legend: { bottom: 0, type: 'scroll' },
    series: [{
      type: 'pie', radius: ['40%', '70%'], center: ['50%', '45%'],
      avoidLabelOverlap: true,
      itemStyle: { borderRadius: 4, borderColor: '#fff', borderWidth: 1 },
      label: { show: false }, data: [],
    }],
  })
}

function initBar() {
  if (!barEl.value) return
  barChart = echarts.init(barEl.value)
  barChart.setOption({
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
    grid: { left: 100, right: 20, top: 10, bottom: 10 },
    xAxis: { type: 'value', axisLabel: { fontSize: 11 } },
    yAxis: { type: 'category', data: [], axisLabel: { fontSize: 11 }, inverse: true },
    series: [{
      type: 'bar', barMaxWidth: 24,
      itemStyle: { borderRadius: [0, 3, 3, 0], color: '#3b82f6' },
      data: [],
    }],
  })
}

function rebuildPie() {
  pieChart?.setOption({ series: [{ data: appPieData.value }] })
}
function rebuildBar() {
  if (!barChart) return
  const d = appBarData.value
  barChart.setOption({
    yAxis: { data: d.map(([n]) => n) },
    series: [{ data: d.map(([, v]) => v) }],
  })
}

const onResize = () => { pieChart?.resize(); barChart?.resize() }
let flowTimer: number | null = null

onMounted(() => {
  initPie(); initBar()
  rebuildPie(); rebuildBar()
  void loadFlows()
  flowTimer = window.setInterval(loadFlows, 5000)
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  pieChart?.dispose(); barChart?.dispose()
  pieChart = null; barChart = null
  if (flowTimer != null) window.clearInterval(flowTimer)
  if (searchTimer != null) window.clearTimeout(searchTimer)
  window.removeEventListener('resize', onResize)
})

watch(appPieData, rebuildPie, { deep: true })
watch(appBarData, rebuildBar, { deep: true })
</script>

<style scoped>
.kpi-row { margin-bottom: 14px; }
.body-row { margin-bottom: 14px; }
.section-header { display: flex; align-items: center; gap: 8px; font-weight: 600; flex-wrap: wrap; }
.count-tag { margin-left: auto; }
.chart-card :deep(.el-card__body) { padding: 12px; }
.chart-canvas { width: 100%; height: 260px; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.xs { font-size: 11px; }
.muted { color: var(--el-text-color-secondary); }
.table-toolbar { display: flex; align-items: center; gap: 8px; margin-left: auto; flex-wrap: wrap; }
.pager { margin-top: 12px; display: flex; justify-content: flex-end; }
.proto-stack { display: inline-flex; align-items: center; gap: 2px; flex-wrap: wrap; }
.proto-sep { color: var(--el-text-color-placeholder); font-size: 11px; }
.port { color: var(--el-text-color-secondary); }
.host-cell { word-break: break-all; }
.dir { font-size: 12px; font-weight: 600; }
.dir-inbound { color: #3b82f6; }
.dir-outbound { color: #22c55e; }
.dir-internal { color: #a855f7; }
.dir-unknown { color: var(--el-text-color-placeholder); }
.risk-tag { margin: 1px 2px; cursor: default; }
:deep(.risk-row-critical) { background-color: rgba(239, 68, 68, 0.08) !important; }
:deep(.risk-row-error) { background-color: rgba(245, 158, 11, 0.06) !important; }
</style>
