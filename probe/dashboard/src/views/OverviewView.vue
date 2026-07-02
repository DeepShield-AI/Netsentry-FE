<template>
  <div class="page">
    <!-- ── KPI cards ───────────────────────────────────────────────── -->
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard
          label="包数"
          :value="formatNumber(stats?.packets ?? 0)"
          :sub="formatRate(rates.pps) + ' 实时'"
          :icon="Connection"
          tone="#3b82f6"
        />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard
          label="吞吐"
          :value="formatBytes(stats?.bytes ?? 0)"
          :sub="formatBitsPerSec(rates.bps) + ' 实时'"
          :icon="DataLine"
          tone="#22c55e"
        />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard
          label="活跃流"
          :value="formatNumber(stats?.flows ?? 0)"
          :sub="ndpiClassifiedLabel"
          :icon="Share"
          tone="#a855f7"
        />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard
          label="告警"
          :value="formatNumber(stats?.alerts_emitted ?? 0)"
          :sub="suppressedLabel"
          :icon="WarningFilled"
          tone="#ef4444"
        />
      </el-col>
    </el-row>

    <!-- ── two-column body: traffic trend + protocol pie ───────────── -->
    <el-row :gutter="14" class="body-row">
      <el-col :xs="24" :md="14">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="chart-header">
              <span>流量趋势</span>
              <span class="muted small">最近 {{ store.history.length }} 个采样点（约 2 分钟）</span>
            </div>
          </template>
          <div ref="trendEl" class="chart-canvas"></div>
        </el-card>
      </el-col>
      <el-col :xs="24" :md="10">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="chart-header">
              <span>协议分布（nDPI）</span>
              <span class="muted small">{{ topProtos.length }} 种</span>
            </div>
          </template>
          <div ref="pieEl" class="chart-canvas"></div>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── parser breakdown ──────────────────────────────────────── -->
    <el-row :gutter="14" class="body-row">
      <el-col :span="24">
        <el-card shadow="never">
          <template #header>
            <div class="chart-header"><span>协议解析</span></div>
          </template>
          <el-row :gutter="14">
            <el-col :xs="12" :md="4">
              <StatCard label="DNS" :value="formatNumber(stats?.dns_parsed ?? 0)" />
            </el-col>
            <el-col :xs="12" :md="4">
              <StatCard label="HTTP" :value="formatNumber(stats?.http_parsed ?? 0)" />
            </el-col>
            <el-col :xs="12" :md="4">
              <StatCard label="TLS" :value="formatNumber(stats?.tls_parsed ?? 0)" />
            </el-col>
            <el-col :xs="12" :md="4">
              <StatCard label="ICMP" :value="formatNumber(stats?.icmp_parsed ?? 0)" />
            </el-col>
            <el-col :xs="12" :md="4">
              <StatCard
                label="解析错误"
                :value="formatNumber(stats?.parse_errors ?? 0)"
                :sub="parseErrorRate"
                tone="#ef4444"
              />
            </el-col>
            <el-col :xs="12" :md="4">
              <StatCard
                label="IPC 丢包率"
                :value="ipcDropRateText"
                :sub="ipcDropDetail"
                :tone="ipcDropTone"
              />
            </el-col>
          </el-row>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── 事务洞察 (ClickHouse 聚合) ── -->
    <el-row v-if="!insightsDisabled" :gutter="14" class="body-row">
      <el-col :span="24">
        <el-card shadow="never">
          <template #header>
            <div class="chart-header">
              <span>事务洞察（近 {{ insightsWindowLabel }}）</span>
              <el-radio-group v-model="insightsWindow" size="small" @change="loadInsights">
                <el-radio-button value="5m">5 分钟</el-radio-button>
                <el-radio-button value="1h">1 小时</el-radio-button>
                <el-radio-button value="24h">24 小时</el-radio-button>
              </el-radio-group>
            </div>
          </template>

          <el-row :gutter="14">
            <el-col :xs="24" :md="12">
              <div class="sub-title">DNS 事务</div>
              <el-row :gutter="10">
                <el-col :span="6"><el-statistic :value="insights?.dns.total ?? 0" title="总量" /></el-col>
                <el-col :span="6"><el-statistic :value="insights?.dns.timeouts ?? 0" title="超时" :value-style="{ color: '#f59e0b' }" /></el-col>
                <el-col :span="6"><el-statistic :value="insights?.dns.p50_ms ?? 0" :precision="1" title="p50 (ms)" /></el-col>
                <el-col :span="6"><el-statistic :value="insights?.dns.p95_ms ?? 0" :precision="1" title="p95 (ms)" :value-style="{ color: '#ef4444' }" /></el-col>
              </el-row>
              <div class="muted small" style="margin-top: 6px">
                错误率 (超时+NXDOMAIN/SERVFAIL): {{ ((insights?.dns.error_rate ?? 0) * 100).toFixed(1) }}%
              </div>
            </el-col>
            <el-col :xs="24" :md="12">
              <div class="sub-title">HTTP 事务</div>
              <el-row :gutter="10">
                <el-col :span="6"><el-statistic :value="insights?.http.total ?? 0" title="总量" /></el-col>
                <el-col :span="6"><el-statistic :value="insights?.http.errors ?? 0" title="4xx/5xx" :value-style="{ color: '#ef4444' }" /></el-col>
                <el-col :span="6"><el-statistic :value="insights?.http.p50_ms ?? 0" :precision="1" title="p50 (ms)" /></el-col>
                <el-col :span="6"><el-statistic :value="insights?.http.p95_ms ?? 0" :precision="1" title="p95 (ms)" :value-style="{ color: '#ef4444' }" /></el-col>
              </el-row>
              <div class="muted small" style="margin-top: 6px">
                错误率 (超时+状态码≥4xx): {{ ((insights?.http.error_rate ?? 0) * 100).toFixed(1) }}%
              </div>
            </el-col>
          </el-row>

          <el-row :gutter="14" style="margin-top: 14px">
            <el-col :xs="24" :md="8">
              <div class="sub-title">最慢域名 Top10 (DNS p95)</div>
              <el-table :data="insights?.top_slow_domains ?? []" size="small" :show-header="false" empty-text="暂无数据">
                <el-table-column type="index" width="40" />
                <el-table-column prop="key"><template #default="{ row }"><span class="mono small">{{ ellipsis(row.key, 36) }}</span></template></el-table-column>
                <el-table-column width="100" align="right"><template #default="{ row }"><span class="mono small">{{ row.p95_ms.toFixed(1) }} ms</span></template></el-table-column>
              </el-table>
            </el-col>
            <el-col :xs="24" :md="8">
              <div class="sub-title">最慢主机 Top10 (HTTP p95)</div>
              <el-table :data="insights?.top_slow_hosts ?? []" size="small" :show-header="false" empty-text="暂无数据">
                <el-table-column type="index" width="40" />
                <el-table-column prop="key"><template #default="{ row }"><span class="mono small">{{ ellipsis(row.key, 36) }}</span></template></el-table-column>
                <el-table-column width="100" align="right"><template #default="{ row }"><span class="mono small">{{ row.p95_ms.toFixed(1) }} ms</span></template></el-table-column>
              </el-table>
            </el-col>
            <el-col :xs="24" :md="8">
              <div class="sub-title">错误主机 Top10 (HTTP)</div>
              <el-table :data="insights?.top_error_hosts ?? []" size="small" :show-header="false" empty-text="无错误">
                <el-table-column type="index" width="40" />
                <el-table-column><template #default="{ row }"><span class="mono small">{{ ellipsis(row.host, 32) }}</span></template></el-table-column>
                <el-table-column width="110" align="right"><template #default="{ row }">
                  <el-tag size="small" :type="row.worst_code >= 500 ? 'danger' : 'warning'">{{ row.errors }}/{{ row.total }} · {{ row.worst_code }}</el-tag>
                </template></el-table-column>
              </el-table>
            </el-col>
          </el-row>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── AI 建议卡片 ────────────────────────────────────────────── -->
    <el-row :gutter="14" class="body-row">
      <el-col :span="24">
        <el-card shadow="never">
          <template #header>
            <div class="chart-header">
              <span>AI 深度分析</span>
              <span class="muted small">点击卡片跳转 AI 助手自动提问</span>
            </div>
          </template>
          <div class="ai-groups">
            <div v-for="group in aiSuggestionGroups" :key="group.title" class="ai-group">
              <div class="ai-group-header">
                <el-icon :size="15"><component :is="group.icon" /></el-icon>
                <span>{{ group.title }}</span>
              </div>
              <div class="ai-group-cards">
                <div
                  v-for="card in group.items"
                  :key="card.label"
                  class="ai-card"
                  @click="askAI(card.text)"
                >
                  <span class="ai-card-label">{{ card.label }}</span>
                  <span class="ai-card-text">{{ card.text }}</span>
                </div>
              </div>
            </div>
          </div>
        </el-card>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts/core'
import { LineChart, PieChart } from 'echarts/charts'
import {
  GridComponent,
  LegendComponent,
  TitleComponent,
  TooltipComponent,
} from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { Connection, DataLine, Share, WarningFilled, Odometer, Tickets } from '@element-plus/icons-vue'
import { useRouter } from 'vue-router'

import StatCard from '@/components/StatCard.vue'
import { useProbeStore } from '@/stores/probe'
import { ellipsis, formatBitsPerSec, formatBytes, formatNumber, formatRate } from '@/utils/format'
import { api } from '@/api/client'
import type { TxInsights } from '@/api/types'

echarts.use([
  LineChart,
  PieChart,
  GridComponent,
  LegendComponent,
  TitleComponent,
  TooltipComponent,
  CanvasRenderer,
])

const router = useRouter()
const store = useProbeStore()
const stats = computed(() => store.stats)
const rates = computed(() => store.rates)

const ndpiClassifiedLabel = computed(() => {
  const n = stats.value?.ndpi_classified ?? 0
  const pkts = stats.value?.packets ?? 0
  if (pkts === 0) return '—'
  return `${formatNumber(n)} classified (${((n / pkts) * 100).toFixed(0)}%)`
})

const suppressedLabel = computed(() => {
  const sup = stats.value?.alerts_suppressed ?? 0
  return sup ? `${formatNumber(sup)} duplicates suppressed` : 'no duplicates'
})

// ── parse error & IPC drop rate ────────────────────────────────────────
const parseErrorRate = computed(() => {
  const errs = stats.value?.parse_errors ?? 0
  const pkts = stats.value?.packets ?? 0
  if (pkts === 0) return '—'
  return `${((errs / pkts) * 100).toFixed(3)}%`
})

const ipcDropRateText = computed(() => {
  const rate = stats.value?.ipc_drop_rate ?? 0
  return `${(rate * 100).toFixed(3)}%`
})

const ipcDropDetail = computed(() => {
  const drops = stats.value?.capture_ipc_drops ?? 0
  const pushed = stats.value?.capture_ipc_pushed ?? 0
  return `${formatNumber(drops)} / ${formatNumber(pushed + drops)}`
})

const ipcDropTone = computed(() => {
  const rate = stats.value?.ipc_drop_rate ?? 0
  if (rate >= 0.01) return '#ef4444' // ≥1% red
  if (rate >= 0.001) return '#f59e0b' // ≥0.1% amber
  return '#22c55e' // green
})

// ── AI suggestion groups ────────────────────────────────────────────────
const aiSuggestionGroups = [
  {
    title: '整体性能',
    icon: Odometer,
    items: [
      { label: '数据量', text: '当前总共收到了多少数据包和字节？丢弃了多少？IPC丢包率是多少？' },
      { label: '处理速率', text: '当前的平均处理速率(pps/bps)是多少？各worker的负载均衡情况如何？' },
      { label: '流统计', text: '当前活跃的流有多少条？过去1小时新建和结束了多少条流？' },
      { label: '告警概览', text: '当前共产生了多少告警？各级别分布如何？最近有哪些高危告警？' },
    ],
  },
  {
    title: '协议解析',
    icon: Connection,
    items: [
      { label: '网络层', text: '网络中一共出现了多少个不同的源IP和目的IP？IPv4和IPv6各占多少？' },
      { label: '传输层', text: '有多少TCP连接和UDP连接？使用最多的目的端口Top10是哪些？' },
      { label: '应用层', text: 'DNS解析了多少条？HTTP请求有多少？TLS连接有多少？各应用协议(nDPI)分布是什么样的？' },
      { label: '风险流量', text: '有多少流量被nDPI标记了风险？按风险类别统计分布' },
    ],
  },
  {
    title: '事务分析',
    icon: Tickets,
    items: [
      { label: 'DNS事务', text: 'DNS事务成功配对了多少？超时了多少？平均DNS响应延迟是多少毫秒？' },
      { label: 'HTTP事务', text: 'HTTP事务成功配对了多少？平均HTTP响应延迟是多少？状态码分布如何？' },
      { label: 'TLS握手', text: 'TLS握手延迟分布如何？有没有使用过时TLS版本或弱加密套件的连接？' },
      { label: '因果链', text: '有没有可疑的攻击链路？比如DNS查询后立即发起连接的关联行为' },
    ],
  },
]

function askAI(question: string) {
  router.push({ path: '/chat', query: { q: question } })
}

// ── traffic trend chart ───────────────────────────────────────────────
const trendEl = ref<HTMLElement>()
let trendChart: echarts.ECharts | null = null

function rebuildTrend() {
  if (!trendChart) return
  const h = store.history
  if (h.length < 2) {
    trendChart.setOption({ series: [{ data: [] }, { data: [] }] }, false)
    return
  }
  const pps: [number, number][] = []
  const bps: [number, number][] = []
  for (let i = 1; i < h.length; i++) {
    const a = h[i - 1]
    const b = h[i]
    const dt = (b.ts - a.ts) / 1000
    if (dt <= 0) continue
    pps.push([b.ts, Math.max(0, (b.packets - a.packets) / dt)])
    bps.push([b.ts, Math.max(0, (b.bytes - a.bytes) / dt * 8 / 1e6)])
  }
  trendChart.setOption({
    series: [
      { name: 'Packets/s', data: pps },
      { name: 'Mbps', data: bps },
    ],
  })
}

function initTrend() {
  if (!trendEl.value) return
  trendChart = echarts.init(trendEl.value)
  trendChart.setOption({
    tooltip: { trigger: 'axis' },
    legend: { bottom: 0 },
    grid: { left: 55, right: 65, top: 30, bottom: 40 },
    xAxis: { type: 'time' },
    yAxis: [
      { type: 'value', name: 'pps', position: 'left', nameGap: 28 },
      { type: 'value', name: 'Mbps', position: 'right', nameGap: 28, axisLabel: { formatter: (v: number) => v.toFixed(1) } },
    ],
    series: [
      {
        name: 'Packets/s',
        type: 'line',
        smooth: true,
        showSymbol: false,
        yAxisIndex: 0,
        itemStyle: { color: '#3b82f6' },
        areaStyle: { opacity: 0.15 },
        data: [],
      },
      {
        name: 'Mbps',
        type: 'line',
        smooth: true,
        showSymbol: false,
        yAxisIndex: 1,
        itemStyle: { color: '#22c55e' },
        data: [],
      },
    ],
  })
}

// ── protocol pie ──────────────────────────────────────────────────────
const pieEl = ref<HTMLElement>()
let pieChart: echarts.ECharts | null = null

const topProtos = computed(() => {
  const rows = store.ndpi?.protocols ?? []
  // Roll up by app_name (master is often empty until classification finalises).
  const totals = new Map<string, number>()
  for (const r of rows) {
    const name = r.app_name || r.master_name || `app#${r.app}`
    totals.set(name, (totals.get(name) ?? 0) + r.count)
  }
  return [...totals.entries()]
    .sort((a, b) => b[1] - a[1])
    .slice(0, 8)
    .map(([name, value]) => ({ name, value }))
})

function rebuildPie() {
  if (!pieChart) return
  pieChart.setOption({ series: [{ data: topProtos.value }] })
}

function initPie() {
  if (!pieEl.value) return
  pieChart = echarts.init(pieEl.value)
  pieChart.setOption({
    tooltip: { trigger: 'item', formatter: '{b}: {c} ({d}%)' },
    legend: { bottom: 0, type: 'scroll' },
    series: [
      {
        type: 'pie',
        radius: ['40%', '70%'],
        center: ['50%', '45%'],
        avoidLabelOverlap: true,
        itemStyle: { borderRadius: 4, borderColor: '#fff', borderWidth: 1 },
        label: { show: false },
        data: [],
      },
    ],
  })
}

// ── lifecycle ─────────────────────────────────────────────────────────
const onResize = () => {
  trendChart?.resize()
  pieChart?.resize()
}

onMounted(() => {
  initTrend()
  initPie()
  rebuildTrend()
  rebuildPie()
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  trendChart?.dispose()
  pieChart?.dispose()
  trendChart = null
  pieChart = null
  window.removeEventListener('resize', onResize)
})

watch(() => store.history.length, rebuildTrend)
watch(topProtos, rebuildPie, { deep: true })

// ── 事务洞察（调 /insights/transactions）──
const insights = ref<TxInsights | null>(null)
const insightsDisabled = ref(false)
const insightsWindow = ref<'5m' | '1h' | '24h'>('5m')
const insightsWindowLabel = computed(() =>
  ({ '5m': '5 分钟', '1h': '1 小时', '24h': '24 小时' })[insightsWindow.value],
)
async function loadInsights() {
  try {
    const data = await api.insights(insightsWindow.value)
    if (data.disabled) {
      insightsDisabled.value = true
      insights.value = null
    } else {
      insightsDisabled.value = false
      insights.value = data
    }
  } catch (err) {
    console.warn('insights fetch failed', err)
  }
}
let insightsTimer: number | null = null
onMounted(() => {
  void loadInsights()
  insightsTimer = window.setInterval(() => void loadInsights(), 10_000)
})
onBeforeUnmount(() => {
  if (insightsTimer != null) window.clearInterval(insightsTimer)
})
</script>

<style scoped>
.kpi-row {
  margin-bottom: 14px;
}
.body-row {
  margin-bottom: 14px;
}
.chart-card :deep(.el-card__body) {
  padding: 8px 12px 12px;
}
.chart-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-weight: 600;
}
.small {
  font-size: 12px;
}
.chart-canvas {
  width: 100%;
  height: 280px;
}
.sub-title {
  font-weight: 600;
  margin-bottom: 8px;
  color: var(--el-text-color-primary);
  border-left: 3px solid var(--el-color-primary);
  padding-left: 8px;
  font-size: 13px;
}
.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.ai-groups {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.ai-group-header {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 600;
  color: #555;
  margin-bottom: 8px;
}
.ai-group-cards {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 8px;
}
@media (max-width: 768px) {
  .ai-group-cards {
    grid-template-columns: repeat(2, 1fr);
  }
}
.ai-card {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  cursor: pointer;
  transition: all 0.15s;
  background: #fafafa;
}
.ai-card:hover {
  border-color: var(--el-color-primary-light-3);
  background: var(--el-color-primary-light-9);
  box-shadow: 0 2px 8px rgba(64,158,255,0.08);
}
.ai-card-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--el-color-primary);
}
.ai-card-text {
  font-size: 12px;
  color: #888;
  line-height: 1.5;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
</style>
