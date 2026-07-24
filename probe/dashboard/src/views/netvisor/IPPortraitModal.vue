<template>
  <el-dialog
    v-model="visible"
    :title="`IP画像 - ${props.ip}`"
    width="90%"
    align-center
    destroy-on-close
    class="ip-portrait-dialog"
  >
    <div class="ip-portrait-content">
      <!-- 顶部信息卡片 -->
      <div class="ip-info-cards">
        <div class="ip-info-card">
          <div class="ip-info-label">IP地址</div>
          <div class="ip-info-value">{{ props.ip }}</div>
        </div>
        <div class="ip-info-card">
          <div class="ip-info-label">总流量</div>
          <div class="ip-info-value">{{ fmtBytes(profile?.total_bytes || 0) }}</div>
        </div>
        <div class="ip-info-card">
          <div class="ip-info-label">总连接数</div>
          <div class="ip-info-value">{{ profile?.total_flows || 0 }}</div>
        </div>
        <div class="ip-info-card">
          <div class="ip-info-label">总包数</div>
          <div class="ip-info-value">{{ fmtNum(profile?.total_packets || 0) }}</div>
        </div>
        <div class="ip-info-card">
          <div class="ip-info-label">告警数</div>
          <div class="ip-info-value text-danger">{{ profile?.alert_count || 0 }}</div>
        </div>
        <div class="ip-info-card">
          <div class="ip-info-label">活跃时间</div>
          <div class="ip-info-value">{{ formatTimeRange(profile?.first_seen, profile?.last_seen) }}</div>
        </div>
      </div>

      <!-- Tab切换 -->
      <el-tabs v-model="activeTab" type="border-card" class="ip-portrait-tabs">
        <!-- 应用排行 -->
        <el-tab-pane label="应用排行" name="app-rank">
          <div ref="appRankChartRef" class="ip-chart" v-loading="loading" />
        </el-tab-pane>

        <!-- 访问域名 -->
        <el-tab-pane label="访问域名" name="visited-domains">
          <el-table :data="visitedDomains" size="small" stripe height="400" v-loading="loading">
            <template #empty>
              <el-empty description="暂无访问域名记录" />
            </template>
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ $index + 1 }}</template>
            </el-table-column>
            <el-table-column prop="domain" label="访问域名" min-width="280">
              <template #default="{ row }">
                <el-button link type="primary" size="small">{{ row.domain }}</el-button>
              </template>
            </el-table-column>
            <el-table-column label="请求/失败" width="140" align="right">
              <template #default="{ row }">
                <span>{{ row.requests }}</span>
                <span class="ip-fail-count"> / {{ row.failures }}</span>
              </template>
            </el-table-column>
            <el-table-column prop="avgLatency" label="平均时延" width="100" align="right" sortable>
              <template #default="{ row }">{{ row.avgLatency.toFixed(2) }}</template>
            </el-table-column>
          </el-table>
        </el-tab-pane>

        <!-- 开放端口 -->
        <el-tab-pane label="开放端口" name="open-ports">
          <el-table :data="openPorts" size="small" stripe height="400" v-loading="loading">
            <template #empty>
              <el-empty description="暂无开放端口记录" />
            </template>
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ $index + 1 }}</template>
            </el-table-column>
            <el-table-column prop="port" label="端口" width="100" align="right" sortable />
            <el-table-column prop="protocol" label="协议" width="100" />
            <el-table-column prop="service" label="服务" width="140" />
            <el-table-column prop="connections" label="连接数" width="100" align="right" sortable />
          </el-table>
        </el-tab-pane>

        <!-- 访问的IP -->
        <el-tab-pane label="访问的IP" name="visited-ips">
          <el-table :data="visitedIps" size="small" stripe height="400" v-loading="loading">
            <template #empty>
              <el-empty description="暂无访问IP记录" />
            </template>
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ $index + 1 }}</template>
            </el-table-column>
            <el-table-column prop="ip" label="IP" min-width="180">
              <template #default="{ row }">
                <el-button link type="primary" size="small">{{ row.ip }}</el-button>
              </template>
            </el-table-column>
            <el-table-column prop="connections" label="连接数" width="100" align="right" sortable />
            <el-table-column label="流入流量" width="110" align="right">
              <template #default="{ row }">{{ fmtBytes(row.bytesIn) }}</template>
            </el-table-column>
            <el-table-column label="流出流量" width="110" align="right">
              <template #default="{ row }">{{ fmtBytes(row.bytesOut) }}</template>
            </el-table-column>
          </el-table>
        </el-tab-pane>

        <!-- 协议分布 -->
        <el-tab-pane label="协议分布" name="protocol-dist">
          <div ref="protocolChartRef" class="ip-chart" v-loading="loading" />
        </el-tab-pane>

        <!-- 流量趋势 -->
        <el-tab-pane label="流量趋势" name="traffic-trend">
          <div ref="trendChartRef" class="ip-chart" v-loading="loading" />
        </el-tab-pane>
      </el-tabs>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onBeforeUnmount } from 'vue'
import * as echarts from 'echarts'
import { api } from '@/api/client'
import type { IPProfile, SessionRecord } from '@/api/types'

const props = defineProps<{
  modelValue: boolean
  ip: string
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const activeTab = ref('app-rank')
const loading = ref(false)
const profile = ref<IPProfile | null>(null)
const sessions = ref<SessionRecord[]>([])

// 图表 refs
const appRankChartRef = ref<HTMLElement>()
const protocolChartRef = ref<HTMLElement>()
const trendChartRef = ref<HTMLElement>()

let appRankChart: echarts.ECharts | null = null
let protocolChart: echarts.ECharts | null = null
let trendChart: echarts.ECharts | null = null

// 数据计算
const ipSessions = computed(() => {
  return sessions.value
    .filter((s) => s.src_ip === props.ip || s.dst_ip === props.ip)
    .sort((a, b) => new Date(b.timestamp).getTime() - new Date(a.timestamp).getTime())
})

// 访问的域名
const visitedDomains = computed(() => {
  const map = new Map<string, { domain: string; requests: number; failures: number; totalLatency: number }>()
  ipSessions.value.forEach((s) => {
    if (!s.domain) return
    const cur = map.get(s.domain) || { domain: s.domain, requests: 0, failures: 0, totalLatency: 0 }
    cur.requests++
    if (s.failed) cur.failures++
    cur.totalLatency += s.total_ms
    map.set(s.domain, cur)
  })
  return [...map.values()]
    .sort((a, b) => b.requests - a.requests)
    .map((d) => ({ ...d, avgLatency: d.requests > 0 ? d.totalLatency / d.requests : 0 }))
})

// 开放的端口
const openPorts = computed(() => {
  const map = new Map<number, { port: number; protocol: string; service: string; connections: number }>()
  ipSessions.value.forEach((s) => {
    if (s.dst_ip !== props.ip) return
    const cur = map.get(s.dst_port) || { port: s.dst_port, protocol: s.protocol, service: getServiceName(s.dst_port), connections: 0 }
    cur.connections++
    map.set(s.dst_port, cur)
  })
  return [...map.values()].sort((a, b) => b.connections - a.connections)
})

// 访问的IP
const visitedIps = computed(() => {
  const map = new Map<string, { ip: string; connections: number; bytesIn: number; bytesOut: number }>()
  ipSessions.value.forEach((s) => {
    if (s.src_ip !== props.ip) return
    const cur = map.get(s.dst_ip) || { ip: s.dst_ip, connections: 0, bytesIn: 0, bytesOut: 0 }
    cur.connections++
    map.set(s.dst_ip, cur)
  })
  return [...map.values()].sort((a, b) => b.connections - a.connections)
})

function getServiceName(port: number): string {
  const services: Record<number, string> = {
    80: 'HTTP', 443: 'HTTPS', 22: 'SSH', 21: 'FTP', 25: 'SMTP',
    53: 'DNS', 110: 'POP3', 143: 'IMAP', 3306: 'MySQL', 5432: 'PostgreSQL',
    6379: 'Redis', 27017: 'MongoDB', 8080: 'HTTP-Alt', 3389: 'RDP',
  }
  return services[port] || 'Unknown'
}

// 图表渲染
function renderAppRankChart() {
  if (!appRankChartRef.value) return
  if (!appRankChart) appRankChart = echarts.init(appRankChartRef.value)

  const appMap = new Map<string, { visits: number; failures: number }>()
  ipSessions.value.forEach((s) => {
    const app = s.app || '未知'
    const cur = appMap.get(app) || { visits: 0, failures: 0 }
    cur.visits++
    if (s.failed) cur.failures++
    appMap.set(app, cur)
  })

  const apps = [...appMap.entries()]
    .sort((a, b) => b[1].visits - a[1].visits)
    .slice(0, 10)

  const option = {
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
    legend: { data: ['访问次数', '失败次数'], top: 0 },
    grid: { left: '3%', right: '4%', bottom: '15%', containLabel: true },
    xAxis: {
      type: 'category',
      data: apps.map((a) => a[0]),
      axisLabel: { rotate: 30, interval: 0 },
    },
    yAxis: { type: 'value', name: '访问次数' },
    series: [
      {
        name: '访问次数',
        type: 'bar',
        data: apps.map((a) => a[1].visits),
        itemStyle: { color: '#5b9bd5' },
      },
      {
        name: '失败次数',
        type: 'bar',
        data: apps.map((a) => a[1].failures),
        itemStyle: { color: '#ed7d31' },
      },
    ],
  }

  appRankChart.setOption(option, true)
}

function renderProtocolChart() {
  if (!protocolChartRef.value) return
  if (!protocolChart) protocolChart = echarts.init(protocolChartRef.value)

  const protoMap = new Map<string, number>()
  ipSessions.value.forEach((s) => {
    const proto = s.protocol || '未知'
    protoMap.set(proto, (protoMap.get(proto) || 0) + 1)
  })

  const data = [...protoMap.entries()].map(([name, value]) => ({ name, value }))

  const option = {
    tooltip: { trigger: 'item', formatter: '{b}: {c} ({d}%)' },
    legend: { orient: 'vertical', left: 'left' },
    series: [
      {
        type: 'pie',
        radius: '50%',
        data: data,
        emphasis: {
          itemStyle: {
            shadowBlur: 10,
            shadowOffsetX: 0,
            shadowColor: 'rgba(0, 0, 0, 0.5)',
          },
        },
      },
    ],
  }

  protocolChart.setOption(option, true)
}

function renderTrendChart() {
  if (!trendChartRef.value) return
  if (!trendChart) trendChart = echarts.init(trendChartRef.value)

  // 按小时聚合流量
  const hourMap = new Map<string, { bytes: number; connections: number }>()
  ipSessions.value.forEach((s) => {
    const hour = new Date(s.timestamp).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit' })
    const cur = hourMap.get(hour) || { bytes: 0, connections: 0 }
    cur.bytes += s.bytes || 0
    cur.connections++
    hourMap.set(hour, cur)
  })

  const hours = [...hourMap.entries()].sort((a, b) => a[0].localeCompare(b[0]))

  const option = {
    tooltip: { trigger: 'axis' },
    legend: { data: ['流量', '连接数'], top: 0 },
    grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
    xAxis: { type: 'category', data: hours.map((h) => h[0]), axisLabel: { rotate: 30 } },
    yAxis: [
      { type: 'value', name: '流量(bytes)' },
      { type: 'value', name: '连接数', position: 'right' },
    ],
    series: [
      {
        name: '流量',
        type: 'line',
        data: hours.map((h) => h[1].bytes),
        smooth: true,
        areaStyle: { opacity: 0.3 },
        itemStyle: { color: '#5b9bd5' },
      },
      {
        name: '连接数',
        type: 'line',
        yAxisIndex: 1,
        data: hours.map((h) => h[1].connections),
        smooth: true,
        itemStyle: { color: '#ed7d31' },
      },
    ],
  }

  trendChart.setOption(option, true)
}

function renderCurrentTabChart() {
  nextTick(() => {
    if (activeTab.value === 'app-rank') renderAppRankChart()
    else if (activeTab.value === 'protocol-dist') renderProtocolChart()
    else if (activeTab.value === 'traffic-trend') renderTrendChart()
  })
}

// 数据加载
async function loadData() {
  if (!props.ip) return
  loading.value = true
  try {
    const [profileResp, sessionsResp] = await Promise.all([
      api.ipProfile(props.ip).catch(() => ({ found: false } as { found: boolean; profile?: IPProfile })),
      api.pqSessions(500).catch(() => [] as SessionRecord[]),
    ])
    profile.value = profileResp.found ? profileResp.profile || null : null
    sessions.value = Array.isArray(sessionsResp) ? sessionsResp : []
    renderCurrentTabChart()
  } finally {
    loading.value = false
  }
}

// 工具函数
function fmtBytes(n: number): string {
  if (n >= 1e12) return (n / 1e12).toFixed(2) + ' TB'
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' GB'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + ' MB'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' KB'
  return n.toFixed(0) + ' B'
}

function fmtNum(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(Math.round(n))
}

function formatTimeRange(first?: string, last?: string): string {
  if (!first || !last) return '-'
  const start = new Date(first).toLocaleString('zh-CN')
  const end = new Date(last).toLocaleString('zh-CN')
  return `${start} ~ ${end}`
}

// 监听
watch(() => props.modelValue, (v) => {
  if (v) {
    activeTab.value = 'app-rank'
    loadData()
  }
})

watch(activeTab, () => {
  renderCurrentTabChart()
})

function handleResize() {
  appRankChart?.resize()
  protocolChart?.resize()
  trendChart?.resize()
}

window.addEventListener('resize', handleResize)

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  appRankChart?.dispose()
  protocolChart?.dispose()
  trendChart?.dispose()
})
</script>

<style scoped>
.ip-portrait-dialog :deep(.el-dialog__body) {
  padding: 0 20px 20px;
}
.ip-portrait-dialog :deep(.el-dialog) {
  max-width: 92vw;
}

.ip-portrait-content {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

/* 信息卡片 */
.ip-info-cards {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 12px;
  padding: 16px;
  background: #f5f7fa;
  border-radius: 6px;
}
.ip-info-card {
  background: #fff;
  padding: 12px;
  border-radius: 4px;
  border: 1px solid #e4e7ed;
}
.ip-info-label {
  font-size: 12px;
  color: #909399;
  margin-bottom: 6px;
}
.ip-info-value {
  font-size: 16px;
  font-weight: 600;
  color: #303133;
}
.ip-info-value.text-danger {
  color: #f56c6c;
}

/* Tab样式 */
.ip-portrait-tabs {
  border: 1px solid #e4e7ed;
  border-radius: 4px;
}

/* 图表容器 */
.ip-chart {
  width: 100%;
  height: 400px;
}

/* 失败计数样式 */
.ip-fail-count {
  color: #f56c6c;
}
</style>
