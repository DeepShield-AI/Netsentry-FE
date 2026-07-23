<template>
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="1400px"
    align-center
    destroy-on-close
    class="protocol-detail-dialog"
  >
    <el-tabs v-model="activeTab" type="border-card">
      <!-- 协议配置 Tab -->
      <el-tab-pane label="协议配置" name="config">
        <div class="pd-config-section">
          <div class="pd-config-header">
            <h4 class="pd-section-title">{{ protocol?.name || '-' }} ({{ protocolPort }})</h4>
          </div>
          <el-table :data="portConfig" size="small" stripe border>
            <el-table-column prop="port" label="检测端口" width="120" align="center" />
            <el-table-column prop="protocol" label="协议" width="100" />
            <el-table-column prop="status" label="状态" width="100" align="center">
              <template #default="{ row }">
                <el-tag :type="row.status === '启用' ? 'success' : 'info'" size="small">{{ row.status }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="140" align="center">
              <template #default="{ row }">
                <el-button link type="primary" size="small">{{ row.status === '启用' ? '禁用' : '启用' }}</el-button>
                <el-button link type="primary" size="small">编辑</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </el-tab-pane>

      <!-- 趋势图表 Tab -->
      <el-tab-pane label="趋势图表" name="trend">
        <div class="pd-chart-container">
          <div class="pd-chart-header">
            <el-radio-group v-model="trendRange" size="small" @change="renderTrendChart">
              <el-radio-button label="1h">1小时</el-radio-button>
              <el-radio-button label="6h">6小时</el-radio-button>
              <el-radio-button label="24h">24小时</el-radio-button>
            </el-radio-group>
          </div>
          <div ref="trendChartRef" class="pd-chart" />
        </div>
      </el-tab-pane>

      <!-- 在线用户 Tab -->
      <el-tab-pane label="在线用户" name="users">
        <el-table :data="onlineUsers" size="small" stripe border height="500" v-loading="loadingUsers">
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ (userPage - 1) * userPageSize + $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="ip" label="IP地址" min-width="140">
            <template #default="{ row }">
              <el-button link type="primary" size="small">{{ row.ip }}</el-button>
            </template>
          </el-table-column>
          <el-table-column prop="mac" label="MAC地址" width="140" />
          <el-table-column prop="hostname" label="主机名" width="140" />
          <el-table-column label="连接数" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.sessions) }}</template>
          </el-table-column>
          <el-table-column label="流入流量" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytes_in || 0) }}</template>
          </el-table-column>
          <el-table-column label="流出流量" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytes_out || 0) }}</template>
          </el-table-column>
          <el-table-column label="总流量" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytes || 0) }}</template>
          </el-table-column>
          <el-table-column prop="first_seen" label="首次上线" width="160" />
          <el-table-column prop="last_seen" label="最后活跃" width="160" />
        </el-table>
        <div class="pd-table-pagination">
          <el-pagination
            v-model:current-page="userPage"
            v-model:page-size="userPageSize"
            :page-sizes="[20, 50, 100]"
            :total="onlineUsers.length"
            layout="prev, pager, next, jumper, total, sizes"
            small
          />
        </div>
      </el-tab-pane>

      <!-- 连接排名 Tab -->
      <el-tab-pane label="连接排名" name="connections">
        <el-table :data="topConnections" size="small" stripe border height="500" v-loading="loadingConnections">
          <el-table-column label="排名" width="60" align="center">
            <template #default="{ $index }">{{ (connPage - 1) * connPageSize + $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="key" label="连接" min-width="280">
            <template #default="{ row }">
              <span class="pd-connection-key">{{ row.key }}</span>
            </template>
          </el-table-column>
          <el-table-column label="连接数" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.sessions) }}</template>
          </el-table-column>
          <el-table-column label="流入流量" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytes_in || 0) }}</template>
          </el-table-column>
          <el-table-column label="流出流量" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytes_out || 0) }}</template>
          </el-table-column>
          <el-table-column label="总流量" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytes || 0) }}</template>
          </el-table-column>
          <el-table-column label="流量占比" width="120" align="right">
            <template #default="{ row }">
              <el-progress
                :percentage="getConnPct(row.bytes)"
                :stroke-width="12"
                :show-text="true"
                :color="'#409eff'"
              />
            </template>
          </el-table-column>
          <el-table-column prop="first_seen" label="首次出现" width="160" />
          <el-table-column prop="last_seen" label="最后出现" width="160" />
        </el-table>
        <div class="pd-table-pagination">
          <el-pagination
            v-model:current-page="connPage"
            v-model:page-size="connPageSize"
            :page-sizes="[20, 50, 100]"
            :total="topConnections.length"
            layout="prev, pager, next, jumper, total, sizes"
            small
          />
        </div>
      </el-tab-pane>
    </el-tabs>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted, onBeforeUnmount } from 'vue'
import * as echarts from 'echarts'
import { api } from '@/api/client'

interface AppEntry {
  name: string
  sessions: number
  bytes: number
  bytesIn: number
  bytesOut: number
  packets: number
  bpsIn: number
  bpsOut: number
  pct: number
  bytes10m: number
  pct10m: number
  first_seen: string
  last_seen: string
}

const props = defineProps<{
  modelValue: boolean
  protocol: AppEntry | null
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const activeTab = ref('config')
const trendRange = ref('1h')

// 图表
const trendChartRef = ref<HTMLElement>()
let trendChart: echarts.ECharts | null = null

// 在线用户
const onlineUsers = ref<any[]>([])
const loadingUsers = ref(false)
const userPage = ref(1)
const userPageSize = ref(20)

// 连接排名
const topConnections = ref<any[]>([])
const loadingConnections = ref(false)
const connPage = ref(1)
const connPageSize = ref(20)

const dialogTitle = computed(() => `协议详情 - ${props.protocol?.name || ''}`)

const protocolType = computed(() => {
  const name = props.protocol?.name || ''
  if (name.includes('TCP')) return 'TCP'
  if (name.includes('UDP')) return 'UDP'
  if (name.includes('HTTP')) return 'HTTP'
  if (name.includes('DNS')) return 'DNS'
  return '其他'
})

const protocolPort = computed(() => {
  const name = props.protocol?.name || ''
  if (name.includes('HTTP') || name === 'HTTP') return '80'
  if (name.includes('HTTPS') || name.includes('TLS')) return '443'
  if (name.includes('DNS')) return '53'
  if (name.includes('SSH')) return '22'
  if (name.includes('FTP')) return '21'
  if (name.includes('SMTP')) return '25'
  if (name.includes('POP3')) return '110'
  if (name.includes('IMAP')) return '143'
  return '-'
})

// 端口配置（基于协议名称推断）
const portConfig = computed(() => {
  const name = props.protocol?.name || ''
  const configs: any[] = []
  
  if (name.includes('HTTP') || name === 'HTTP') {
    configs.push({ port: 80, protocol: 'TCP', service: 'HTTP', status: '启用' })
    configs.push({ port: 8080, protocol: 'TCP', service: 'HTTP-Alt', status: '启用' })
  }
  if (name.includes('HTTPS') || name.includes('TLS')) {
    configs.push({ port: 443, protocol: 'TCP', service: 'HTTPS', status: '启用' })
  }
  if (name.includes('DNS')) {
    configs.push({ port: 53, protocol: 'UDP', service: 'DNS', status: '启用' })
    configs.push({ port: 53, protocol: 'TCP', service: 'DNS', status: '启用' })
  }
  if (name.includes('SSH')) {
    configs.push({ port: 22, protocol: 'TCP', service: 'SSH', status: '启用' })
  }
  if (name.includes('FTP')) {
    configs.push({ port: 21, protocol: 'TCP', service: 'FTP', status: '启用' })
  }
  if (name.includes('SMTP')) {
    configs.push({ port: 25, protocol: 'TCP', service: 'SMTP', status: '启用' })
  }
  if (name.includes('POP3')) {
    configs.push({ port: 110, protocol: 'TCP', service: 'POP3', status: '启用' })
  }
  if (name.includes('IMAP')) {
    configs.push({ port: 143, protocol: 'TCP', service: 'IMAP', status: '启用' })
  }
  
  if (configs.length === 0) {
    configs.push({ port: '-', protocol: '-', service: name, status: '未知' })
  }
  
  return configs
})

// ── 工具函数 ──
function fmtNum(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(Math.round(n))
}

function fmtBps(n: number): string {
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' Gbps'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + ' Mbps'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' Kbps'
  return n.toFixed(0) + ' bps'
}

function fmtBytes(n: number): string {
  if (n >= 1e12) return (n / 1e12).toFixed(2) + ' TB'
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' GB'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + ' MB'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' KB'
  return n.toFixed(0) + ' B'
}

function getConnPct(bytes: number): number {
  const total = topConnections.value.reduce((s, c) => s + (c.bytes || 0), 0) || 1
  return Math.round((bytes / total) * 100)
}

// ── 图表渲染 ──
function renderTrendChart() {
  if (!trendChartRef.value) return
  if (!trendChart) trendChart = echarts.init(trendChartRef.value)

  // 根据时间范围确定秒数
  let seconds = 3600
  if (trendRange.value === '6h') seconds = 21600
  else if (trendRange.value === '24h') seconds = 86400

  const appName = props.protocol?.name || ''
  if (!appName) return

  // 使用 per-app bandwidth API 获取趋势数据
  api.trafficAppBandwidth(appName, seconds).then((data) => {
    const arr = Array.isArray(data) ? data : []
    
    const timestamps = arr.map((p) => new Date(p.ts).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' }))
    const bytesIn = arr.map((p) => ((p.bytes_in || 0) * 8) / 1000) // 转换为 Kbps
    const bytesOut = arr.map((p) => ((p.bytes_out || 0) * 8) / 1000)

    const option = {
      tooltip: {
        trigger: 'axis',
        axisPointer: { type: 'cross' },
        formatter: (params: any) => {
          const time = params[0].axisValue
          let html = `<div style="font-weight:600;margin-bottom:4px">${time}</div>`
          params.forEach((p: any) => {
            const value = p.value >= 1000 ? (p.value / 1000).toFixed(2) + ' Mbps' : p.value.toFixed(2) + ' Kbps'
            html += `<div>${p.marker} ${p.seriesName}: ${value}</div>`
          })
          return html
        },
      },
      legend: { data: ['流入', '流出'], top: 0 },
      grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
      xAxis: {
        type: 'category',
        data: timestamps,
        boundaryGap: false,
      },
      yAxis: {
        type: 'value',
        name: 'Kbps',
      },
      series: [
        {
          name: '流入',
          type: 'line',
          data: bytesIn,
          smooth: true,
          showSymbol: false,
          areaStyle: { opacity: 0.3 },
          itemStyle: { color: '#409eff' },
        },
        {
          name: '流出',
          type: 'line',
          data: bytesOut,
          smooth: true,
          showSymbol: false,
          areaStyle: { opacity: 0.3 },
          itemStyle: { color: '#67c23a' },
        },
      ],
    }

    trendChart.setOption(option, true)
  }).catch(() => {
    trendChart.setOption({
      title: { text: '暂无数据', left: 'center', top: 'center', textStyle: { color: '#909399', fontSize: 14 } },
    }, true)
  })
}

// ── 数据加载 ──
async function loadOnlineUsers() {
  loadingUsers.value = true
  try {
    const appName = props.protocol?.name || ''
    if (!appName) {
      onlineUsers.value = []
      return
    }
    
    const data = await api.trafficAppOnlineUsers(appName).catch(() => [])
    const arr = Array.isArray(data) ? data : []
    
    onlineUsers.value = arr.map((u) => ({
      ip: u.ip,
      mac: u.mac || '-',
      hostname: u.hostname || '-',
      sessions: u.sessions || 0,
      bytes_in: u.bytes_in || 0,
      bytes_out: u.bytes_out || 0,
      bytes: u.bytes || 0,
      first_seen: u.first_seen || '-',
      last_seen: u.last_seen || '-',
    }))
    
    userPage.value = 1
  } finally {
    loadingUsers.value = false
  }
}

async function loadTopConnections() {
  loadingConnections.value = true
  try {
    const appName = props.protocol?.name || ''
    if (!appName) {
      topConnections.value = []
      return
    }
    
    const data = await api.trafficAppTopConnections(appName, 200).catch(() => [])
    const arr = Array.isArray(data) ? data : []
    
    topConnections.value = arr.map((c) => ({
      key: c.key,
      sessions: c.sessions || 0,
      bytes_in: c.bytes_in || 0,
      bytes_out: c.bytes_out || 0,
      bytes: c.bytes || 0,
      first_seen: c.first_seen || '-',
      last_seen: c.last_seen || '-',
    }))
    
    connPage.value = 1
  } finally {
    loadingConnections.value = false
  }
}

function loadCurrentTabData() {
  if (activeTab.value === 'trend') {
    nextTick(() => renderTrendChart())
  } else if (activeTab.value === 'users') {
    loadOnlineUsers()
  } else if (activeTab.value === 'connections') {
    loadTopConnections()
  }
}

// ── 生命周期 ──
watch(() => props.modelValue, (v) => {
  if (v) {
    activeTab.value = 'config'
    trendRange.value = '1h'
    userPage.value = 1
    connPage.value = 1
    onlineUsers.value = []
    topConnections.value = []
  }
})

watch(activeTab, () => {
  loadCurrentTabData()
})

function handleResize() {
  trendChart?.resize()
}

onMounted(() => {
  window.addEventListener('resize', handleResize)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  trendChart?.dispose()
})
</script>

<style scoped>
.protocol-detail-dialog :deep(.el-dialog__body) {
  padding: 0 20px 20px;
}
.protocol-detail-dialog :deep(.el-dialog) {
  max-width: 92vw;
}

.pd-config-section {
  margin-bottom: 20px;
}

.pd-config-header {
  margin-bottom: 12px;
}

.pd-section-title {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.pd-chart-container {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.pd-chart-header {
  display: flex;
  justify-content: flex-end;
}

.pd-chart {
  width: 100%;
  height: 400px;
}

.pd-table-pagination {
  display: flex;
  justify-content: flex-end;
  padding: 10px 0;
}

.pd-connection-key {
  font-family: 'Courier New', monospace;
  font-size: 12px;
  color: #606266;
  word-break: break-all;
}
</style>
