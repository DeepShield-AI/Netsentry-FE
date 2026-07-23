<template>
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="1400px"
    align-center
    destroy-on-close
    class="ip-profile-dialog"
  >
    <!-- 顶部筛选栏 -->
    <div class="ip-top-filter">
      <label class="ip-filter-field">
        <span class="ip-filter-label">IP</span>
        <el-input :model-value="props.ip" size="small" style="width:160px" readonly />
      </label>
      <label class="ip-filter-field">
        <span class="ip-filter-label">MAC地址</span>
        <el-input v-model="macFilter" size="small" style="width:160px" placeholder="MAC地址" />
      </label>
      <label class="ip-filter-field">
        <span class="ip-filter-label">用户名称</span>
        <el-input v-model="userNameFilter" size="small" style="width:140px" placeholder="用户名称" />
      </label>
      <label class="ip-filter-field">
        <span class="ip-filter-label">时间范围</span>
        <el-date-picker
          v-model="timeRange"
          type="datetimerange"
          size="small"
          style="width:340px"
          range-separator="至"
          start-placeholder="开始时间"
          end-placeholder="结束时间"
          value-format="YYYY-MM-DD HH:mm:ss"
        />
      </label>
      <el-button type="primary" size="small" @click="loadData">
        <el-icon><Search /></el-icon> 搜索
      </el-button>
      <el-button size="small" @click="resetFilters">
        <el-icon><RefreshLeft /></el-icon> 重置
      </el-button>
    </div>

    <el-tabs v-model="activeTab" type="border-card">
      <!-- 应用排行 Tab -->
      <el-tab-pane label="应用排行" name="app-rank">
        <div ref="appRankChartRef" class="ip-chart" />
      </el-tab-pane>

      <!-- 访问的域名 Tab -->
      <el-tab-pane label="访问的域名" name="visited-domains">
        <el-table :data="visitedDomains" size="small" stripe height="400" v-loading="loading">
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
        <div class="ip-table-pagination">
          <el-pagination
            v-model:current-page="vdPage"
            :page-size="vdPageSize"
            :total="visitedDomains.length"
            layout="prev, pager, next, total"
            small
          />
        </div>
      </el-tab-pane>

      <!-- 开放的域名 Tab -->
      <el-tab-pane label="开放的域名" name="open-domains">
        <el-table :data="openDomains" size="small" stripe height="400" v-loading="loading">
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="domain" label="域名" min-width="280" />
          <el-table-column prop="port" label="端口" width="100" align="right" />
          <el-table-column prop="protocol" label="协议" width="100" />
        </el-table>
      </el-tab-pane>

      <!-- 开放的端口 Tab -->
      <el-tab-pane label="开放的端口" name="open-ports">
        <el-table :data="openPorts" size="small" stripe height="400" v-loading="loading">
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="port" label="端口" width="100" align="right" sortable />
          <el-table-column prop="protocol" label="协议" width="100" />
          <el-table-column prop="service" label="服务" width="140" />
          <el-table-column prop="connections" label="连接数" width="100" align="right" sortable />
        </el-table>
      </el-tab-pane>

      <!-- 访问的ip Tab -->
      <el-tab-pane label="访问的ip" name="visited-ips">
        <el-table :data="visitedIps" size="small" stripe height="400" v-loading="loading">
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="ip" label="IP" min-width="180">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openIpProfile(row.ip)">{{ row.ip }}</el-button>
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

      <!-- 接入的ip Tab -->
      <el-tab-pane label="接入的ip" name="access-ips">
        <el-table :data="accessIps" size="small" stripe height="400" v-loading="loading">
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="ip" label="IP" min-width="180">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openIpProfile(row.ip)">{{ row.ip }}</el-button>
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

      <!-- 客户端趋势 Tab -->
      <el-tab-pane label="客户端趋势" name="client-trend">
        <div ref="clientTrendChartRef" class="ip-chart" />
      </el-tab-pane>

      <!-- 服务端趋势 Tab -->
      <el-tab-pane label="服务端趋势" name="server-trend">
        <div ref="serverTrendChartRef" class="ip-chart" />
      </el-tab-pane>

      <!-- 用户时长 Tab -->
      <el-tab-pane label="用户时长" name="user-duration">
        <el-table :data="userDurationData" size="small" stripe height="400" v-loading="loading">
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="app" label="应用" min-width="160" />
          <el-table-column prop="duration" label="时长" width="140" align="right">
            <template #default="{ row }">{{ fmtDuration(row.duration) }}</template>
          </el-table-column>
          <el-table-column prop="sessions" label="会话数" width="100" align="right" />
        </el-table>
      </el-tab-pane>

      <!-- 会话日志 Tab -->
      <el-tab-pane label="会话日志" name="session-log">
        <el-table :data="sessionLogs" size="small" stripe height="400" v-loading="loading">
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="timestamp" label="时间" width="180" />
          <el-table-column prop="src_ip" label="源IP" width="140" />
          <el-table-column prop="dst_ip" label="目的IP" width="140" />
          <el-table-column prop="app" label="应用" width="120" />
          <el-table-column prop="protocol" label="协议" width="80" />
          <el-table-column label="状态" width="80" align="center">
            <template #default="{ row }">
              <el-tag v-if="row.failed" type="danger" size="small">失败</el-tag>
              <el-tag v-else type="success" size="small">OK</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="时延(ms)" width="90" align="right">
            <template #default="{ row }">{{ row.total_ms.toFixed(2) }}</template>
          </el-table-column>
        </el-table>
      </el-tab-pane>

      <!-- 访问关系 Tab -->
      <el-tab-pane label="访问关系" name="relations">
        <div ref="sankeyChartRef" class="ip-chart" />
      </el-tab-pane>
    </el-tabs>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { Search, RefreshLeft, RefreshRight, CircleClose } from '@element-plus/icons-vue'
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

// 筛选
const ipType = ref('ip')
const macFilter = ref('')
const userNameFilter = ref('')
const timeRange = ref<[string, string] | null>(null)

// 图表 refs
const appRankChartRef = ref<HTMLElement>()
const clientTrendChartRef = ref<HTMLElement>()
const serverTrendChartRef = ref<HTMLElement>()
const sankeyChartRef = ref<HTMLElement>()

let appRankChart: echarts.ECharts | null = null
let clientTrendChart: echarts.ECharts | null = null
let serverTrendChart: echarts.ECharts | null = null
let sankeyChart: echarts.ECharts | null = null

// 分页
const vdPage = ref(1)
const vdPageSize = ref(20)

const dialogTitle = computed(() => 'IP画像')

// ── 数据计算 ──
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

// 开放的域名（该IP作为服务端）
const openDomains = computed(() => {
  const map = new Map<string, { domain: string; port: number; protocol: string }>()
  ipSessions.value.forEach((s) => {
    if (s.dst_ip !== props.ip || !s.domain) return
    const key = `${s.domain}:${s.dst_port}`
    if (!map.has(key)) {
      map.set(key, { domain: s.domain, port: s.dst_port, protocol: s.protocol })
    }
  })
  return [...map.values()]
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

// 访问的IP（该IP作为客户端访问的目标）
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

// 接入的IP（访问该IP的源）
const accessIps = computed(() => {
  const map = new Map<string, { ip: string; connections: number; bytesIn: number; bytesOut: number }>()
  ipSessions.value.forEach((s) => {
    if (s.dst_ip !== props.ip) return
    const cur = map.get(s.src_ip) || { ip: s.src_ip, connections: 0, bytesIn: 0, bytesOut: 0 }
    cur.connections++
    map.set(s.src_ip, cur)
  })
  return [...map.values()].sort((a, b) => b.connections - a.connections)
})

// 用户时长
const userDurationData = computed(() => {
  const map = new Map<string, { app: string; duration: number; sessions: number }>()
  ipSessions.value.forEach((s) => {
    const app = s.app || '未知'
    const cur = map.get(app) || { app, duration: 0, sessions: 0 }
    cur.duration += s.total_ms / 1000
    cur.sessions++
    map.set(app, cur)
  })
  return [...map.values()].sort((a, b) => b.duration - a.duration)
})

// 会话日志
const sessionLogs = computed(() => {
  return ipSessions.value.slice(0, 200)
})

// 威胁情报（空数据，API未提供）
const threatData = ref<any[]>([])

// 跨境日志（空数据，API未提供）
const crossBorderData = ref<any[]>([])

function getServiceName(port: number): string {
  const services: Record<number, string> = {
    80: 'HTTP', 443: 'HTTPS', 22: 'SSH', 21: 'FTP', 25: 'SMTP',
    53: 'DNS', 110: 'POP3', 143: 'IMAP', 3306: 'MySQL', 5432: 'PostgreSQL',
    6379: 'Redis', 27017: 'MongoDB', 8080: 'HTTP-Alt', 3389: 'RDP',
  }
  return services[port] || 'Unknown'
}

// ── 图表渲染 ─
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
    legend: { data: ['访问次数', '失败次数', '时延'], top: 0 },
    grid: { left: '3%', right: '4%', bottom: '15%', containLabel: true },
    xAxis: {
      type: 'category',
      data: apps.map((a) => a[0]),
      axisLabel: { rotate: 30, interval: 0 },
    },
    yAxis: [
      { type: 'value', name: '访问次数' },
      { type: 'value', name: '时延', position: 'right' },
    ],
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
      {
        name: '时延',
        type: 'line',
        yAxisIndex: 1,
        data: apps.map((a) => {
          const appSessions = ipSessions.value.filter((s) => s.app === a[0])
          const avg = appSessions.reduce((sum, s) => sum + s.total_ms, 0) / (appSessions.length || 1)
          return Math.round(avg)
        }),
        itemStyle: { color: '#ffc000' },
        lineStyle: { width: 2 },
        symbol: 'none',
      },
    ],
  }

  appRankChart.setOption(option, true)
}

function renderClientTrendChart() {
  if (!clientTrendChartRef.value) return
  if (!clientTrendChart) clientTrendChart = echarts.init(clientTrendChartRef.value)

  // 按小时聚合客户端发起的连接数
  const hourMap = new Map<string, number>()
  ipSessions.value.forEach((s) => {
    if (s.src_ip !== props.ip) return
    const hour = new Date(s.timestamp).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit' })
    hourMap.set(hour, (hourMap.get(hour) || 0) + 1)
  })

  const hours = [...hourMap.entries()].sort((a, b) => a[0].localeCompare(b[0]))

  const option = {
    tooltip: { trigger: 'axis' },
    grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
    xAxis: { type: 'category', data: hours.map((h) => h[0]), axisLabel: { rotate: 30 } },
    yAxis: { type: 'value', name: '连接数' },
    series: [{
      name: '连接数',
      type: 'line',
      data: hours.map((h) => h[1]),
      smooth: true,
      areaStyle: { opacity: 0.3 },
      itemStyle: { color: '#5b9bd5' },
    }],
  }

  clientTrendChart.setOption(option, true)
}

function renderServerTrendChart() {
  if (!serverTrendChartRef.value) return
  if (!serverTrendChart) serverTrendChart = echarts.init(serverTrendChartRef.value)

  const hourMap = new Map<string, number>()
  ipSessions.value.forEach((s) => {
    if (s.dst_ip !== props.ip) return
    const hour = new Date(s.timestamp).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit' })
    hourMap.set(hour, (hourMap.get(hour) || 0) + 1)
  })

  const hours = [...hourMap.entries()].sort((a, b) => a[0].localeCompare(b[0]))

  const option = {
    tooltip: { trigger: 'axis' },
    grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
    xAxis: { type: 'category', data: hours.map((h) => h[0]), axisLabel: { rotate: 30 } },
    yAxis: { type: 'value', name: '连接数' },
    series: [{
      name: '连接数',
      type: 'line',
      data: hours.map((h) => h[1]),
      smooth: true,
      areaStyle: { opacity: 0.3 },
      itemStyle: { color: '#ed7d31' },
    }],
  }

  serverTrendChart.setOption(option, true)
}

function renderSankeyChart() {
  if (!sankeyChartRef.value) return
  if (!sankeyChart) sankeyChart = echarts.init(sankeyChartRef.value)

  const nodes: { name: string }[] = []
  const links: { source: string; target: string; value: number }[] = []
  const nodeSet = new Set<string>()

  const limitedSessions = ipSessions.value.slice(0, 100)
  limitedSessions.forEach((s) => {
    const src = s.src_ip === props.ip ? '源' : s.dst_ip
    const dst = s.src_ip === props.ip ? s.dst_ip : '目标'
    const app = s.app || '未知'

    if (!nodeSet.has(src)) { nodeSet.add(src); nodes.push({ name: src }) }
    if (!nodeSet.has(app)) { nodeSet.add(app); nodes.push({ name: app }) }
    if (!nodeSet.has(dst)) { nodeSet.add(dst); nodes.push({ name: dst }) }

    links.push({ source: src, target: app, value: 1 })
    links.push({ source: app, target: dst, value: 1 })
  })

  const option = {
    tooltip: { trigger: 'item', triggerOn: 'mousemove' },
    series: [{
      type: 'sankey',
      layout: 'none',
      emphasis: { focus: 'adjacency' },
      data: nodes,
      links: links,
      lineStyle: { color: 'source', curveness: 0.5 },
    }],
  }

  sankeyChart.setOption(option, true)
}

function renderCurrentTabChart() {
  nextTick(() => {
    if (activeTab.value === 'app-rank') renderAppRankChart()
    else if (activeTab.value === 'client-trend') renderClientTrendChart()
    else if (activeTab.value === 'server-trend') renderServerTrendChart()
    else if (activeTab.value === 'relations') renderSankeyChart()
  })
}

// ── 数据加载 ──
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

function resetFilters() {
  userNameFilter.value = ''
  timeRange.value = null
  loadData()
}

function openIpProfile(ip: string) {
  // 可以在这里打开新的IP画像弹窗
  console.log('Open IP profile for:', ip)
}

// ─ 工具函数 ──
function fmtBytes(n: number): string {
  if (n >= 1e12) return (n / 1e12).toFixed(2) + ' TB'
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' GB'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + ' MB'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' KB'
  return n.toFixed(0) + ' B'
}

function fmtDuration(sec: number): string {
  if (sec <= 0) return '0s'
  if (sec < 60) return `${sec.toFixed(1)}s`
  const m = Math.floor(sec / 60)
  const s = Math.floor(sec % 60)
  if (m < 60) return `${m}m ${s}s`
  const h = Math.floor(m / 60)
  const mm = m % 60
  return `${h}h ${mm}m`
}

// ─ 生命周期 ──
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
  clientTrendChart?.resize()
  serverTrendChart?.resize()
  sankeyChart?.resize()
}

onMounted(() => {
  window.addEventListener('resize', handleResize)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  appRankChart?.dispose()
  clientTrendChart?.dispose()
  serverTrendChart?.dispose()
  sankeyChart?.dispose()
})
</script>

<style scoped>
.ip-profile-dialog :deep(.el-dialog__body) {
  padding: 0 20px 20px;
}
.ip-profile-dialog :deep(.el-dialog) {
  max-width: 92vw;
}

/* 顶部筛选栏 */
.ip-top-filter {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  padding: 12px 0;
  margin-bottom: 12px;
  border-bottom: 1px solid #ebeef5;
}
.ip-filter-field {
  display: flex;
  align-items: center;
  gap: 6px;
}
.ip-filter-label {
  font-size: 12px;
  color: #606266;
  white-space: nowrap;
}
.ip-clear-icon {
  cursor: pointer;
  color: #909399;
}
.ip-clear-icon:hover {
  color: #409eff;
}

/* 图表容器 */
.ip-chart {
  width: 100%;
  height: 400px;
}

/* 表格分页 */
.ip-table-pagination {
  display: flex;
  justify-content: flex-end;
  padding: 10px 0;
}

/* 失败计数样式 */
.ip-fail-count {
  color: #f56c6c;
}
</style>
