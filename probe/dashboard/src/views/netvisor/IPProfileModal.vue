<template>
  <el-dialog
    v-model="visible"
    title="IP档案"
    width="1200px"
    align-center
    destroy-on-close
    class="ip-profile-dialog"
  >
    <!-- 顶部信息 -->
    <div class="ip-profile-header">
      <div class="ip-profile-info">
        <span class="ip-profile-label">IP地址:</span>
        <span class="ip-profile-value">{{ props.ip }}</span>
      </div>
      <div class="ip-profile-info" v-if="profile">
        <span class="ip-profile-label">总流量:</span>
        <span class="ip-profile-value">{{ fmtBytes(profile.total_bytes || 0) }}</span>
      </div>
      <div class="ip-profile-info" v-if="profile">
        <span class="ip-profile-label">总连接数:</span>
        <span class="ip-profile-value">{{ profile.total_flows || 0 }}</span>
      </div>
    </div>

    <el-tabs v-model="activeTab" type="border-card">
      <!-- 流量概况 Tab -->
      <el-tab-pane label="流量概况" name="traffic-overview">
        <div class="ip-profile-section">
          <h4 class="ip-section-title">流量趋势</h4>
          <div ref="trafficTrendChartRef" class="ip-chart" />
        </div>
        <div class="ip-profile-section">
          <h4 class="ip-section-title">协议分布</h4>
          <div ref="protocolDistChartRef" class="ip-chart" style="height:300px" />
        </div>
      </el-tab-pane>

      <!-- 连接信息 Tab -->
      <el-tab-pane label="连接信息" name="connection-info">
        <el-table :data="connectionList" size="small" stripe height="500" v-loading="loading">
          <template #empty>
            <el-empty description="暂无连接记录" />
          </template>
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="timestamp" label="时间" width="180" />
          <el-table-column prop="src_ip" label="源IP" width="140" />
          <el-table-column prop="dst_ip" label="目的IP" width="140" />
          <el-table-column prop="dst_port" label="目的端口" width="100" align="right" />
          <el-table-column prop="protocol" label="协议" width="100" />
          <el-table-column prop="app" label="应用" width="120" />
          <el-table-column label="状态" width="80" align="center">
            <template #default="{ row }">
              <el-tag v-if="row.failed" type="danger" size="small">失败</el-tag>
              <el-tag v-else type="success" size="small">OK</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="时延(ms)" width="100" align="right">
            <template #default="{ row }">{{ row.total_ms.toFixed(2) }}</template>
          </el-table-column>
        </el-table>
      </el-tab-pane>

      <!-- 对端概况 Tab -->
      <el-tab-pane label="对端概况" name="peer-overview">
        <div class="ip-profile-section">
          <h4 class="ip-section-title">访问的IP ({{ visitedIps.length }})</h4>
          <el-table :data="visitedIps" size="small" stripe height="250" v-loading="loading">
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
        </div>
        <div class="ip-profile-section">
          <h4 class="ip-section-title">接入的IP ({{ accessIps.length }})</h4>
          <el-table :data="accessIps" size="small" stripe height="250" v-loading="loading">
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
        </div>
      </el-tab-pane>
    </el-tabs>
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

const activeTab = ref('traffic-overview')
const loading = ref(false)
const profile = ref<IPProfile | null>(null)
const sessions = ref<SessionRecord[]>([])

// 图表 refs
const trafficTrendChartRef = ref<HTMLElement>()
const protocolDistChartRef = ref<HTMLElement>()

let trafficTrendChart: echarts.ECharts | null = null
let protocolDistChart: echarts.ECharts | null = null

// ── 数据计算 ──
const ipSessions = computed(() => {
  return sessions.value
    .filter((s) => s.src_ip === props.ip || s.dst_ip === props.ip)
    .sort((a, b) => new Date(b.timestamp).getTime() - new Date(a.timestamp).getTime())
})

// 连接信息列表
const connectionList = computed(() => {
  return ipSessions.value.slice(0, 200)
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

// ── 图表渲染 ─
function renderTrafficTrendChart() {
  if (!trafficTrendChartRef.value) return
  if (!trafficTrendChart) trafficTrendChart = echarts.init(trafficTrendChartRef.value)

  // 按小时聚合流量
  const hourMap = new Map<string, { bytesIn: number; bytesOut: number; connections: number }>()
  ipSessions.value.forEach((s) => {
    const hour = new Date(s.timestamp).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit' })
    const cur = hourMap.get(hour) || { bytesIn: 0, bytesOut: 0, connections: 0 }
    cur.bytesIn += s.bytes || 0
    cur.connections++
    hourMap.set(hour, cur)
  })

  const hours = [...hourMap.entries()].sort((a, b) => a[0].localeCompare(b[0]))

  const option = {
    tooltip: { trigger: 'axis' },
    legend: { data: ['流入流量', '连接数'], top: 0 },
    grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
    xAxis: { type: 'category', data: hours.map((h) => h[0]), axisLabel: { rotate: 30 } },
    yAxis: [
      { type: 'value', name: '流量(bytes)' },
      { type: 'value', name: '连接数', position: 'right' },
    ],
    series: [
      {
        name: '流入流量',
        type: 'line',
        data: hours.map((h) => h[1].bytesIn),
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

  trafficTrendChart.setOption(option, true)
}

function renderProtocolDistChart() {
  if (!protocolDistChartRef.value) return
  if (!protocolDistChart) protocolDistChart = echarts.init(protocolDistChartRef.value)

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

  protocolDistChart.setOption(option, true)
}

function renderCurrentTabChart() {
  nextTick(() => {
    if (activeTab.value === 'traffic-overview') {
      renderTrafficTrendChart()
      renderProtocolDistChart()
    }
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

// ─ 工具函数 ──
function fmtBytes(n: number): string {
  if (n >= 1e12) return (n / 1e12).toFixed(2) + ' TB'
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' GB'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + ' MB'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' KB'
  return n.toFixed(0) + ' B'
}

// ─ 生命周期 ──
watch(() => props.modelValue, (v) => {
  if (v) {
    activeTab.value = 'traffic-overview'
    loadData()
  }
})

watch(activeTab, () => {
  renderCurrentTabChart()
})

function handleResize() {
  trafficTrendChart?.resize()
  protocolDistChart?.resize()
}

window.addEventListener('resize', handleResize)

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  trafficTrendChart?.dispose()
  protocolDistChart?.dispose()
})
</script>

<style scoped>
.ip-profile-dialog :deep(.el-dialog__body) {
  padding: 0 20px 20px;
}
.ip-profile-dialog :deep(.el-dialog) {
  max-width: 92vw;
}

/* 顶部信息区 */
.ip-profile-header {
  display: flex;
  gap: 24px;
  padding: 16px 0;
  margin-bottom: 16px;
  border-bottom: 1px solid #ebeef5;
}
.ip-profile-info {
  display: flex;
  align-items: center;
  gap: 8px;
}
.ip-profile-label {
  font-size: 13px;
  color: #909399;
}
.ip-profile-value {
  font-size: 14px;
  font-weight: 500;
  color: #303133;
}

/* 内容区 */
.ip-profile-section {
  margin-bottom: 24px;
}
.ip-section-title {
  font-size: 14px;
  font-weight: 500;
  color: #303133;
  margin: 0 0 12px 0;
}

/* 图表容器 */
.ip-chart {
  width: 100%;
  height: 400px;
}
</style>
