<template>
  <div class="page">
    <!-- ── KPI 卡片 ──────────────────────────────────────── -->
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard label="VPN 流总数" :value="formatNumber(vpnFlowCount)"
                  :sub="vpnTypeCount + ' 种 VPN 协议'" :icon="Lock" tone="#ef4444" />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard label="匿名网络" :value="formatNumber(anonFlowCount)"
                  sub="Tor / Psiphon / Ultrasurf" :icon="View" tone="#f97316" />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard label="代理流量" :value="formatNumber(proxyFlowCount)"
                  sub="SOCKS / HTTP Proxy" :icon="SwitchButton" tone="#8b5cf6" />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard label="nDPI 可识别"
                  :value="String(allVpnProtos.length)"
                  sub="VPN + 匿名 + 代理协议" :icon="CircleCheckFilled" tone="#06b6d4" />
      </el-col>
    </el-row>

    <!-- ── 图表行 ────────────────────────────────────────── -->
    <el-row :gutter="14" class="body-row">
      <el-col :xs="24" :md="10">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="section-header">
              <el-icon><PieChart /></el-icon>
              <span>VPN / 匿名 / 代理分布</span>
            </div>
          </template>
          <div ref="pieEl" class="chart-canvas"></div>
        </el-card>
      </el-col>
      <el-col :xs="24" :md="14">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="section-header">
              <el-icon><Histogram /></el-icon>
              <span>各 VPN 协议实时流量 Top 15</span>
            </div>
          </template>
          <div ref="barEl" class="chart-canvas-tall"></div>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── 协议能力表 ─────────────────────────────────────── -->
    <el-row :gutter="14" class="body-row">
      <el-col :xs="24" :md="8">
        <el-card shadow="never">
          <template #header>
            <div class="section-header">
              <el-icon><Lock /></el-icon>
              <span>VPN 协议</span>
              <el-tag size="small" type="danger" class="count-tag">{{ vpnProtos.length }}</el-tag>
            </div>
          </template>
          <el-table :data="vpnTableData" size="small" stripe :max-height="400">
            <el-table-column prop="name" label="协议" width="140">
              <template #default="{ row }">
                <el-tag size="small" type="danger">{{ row.name }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="desc" label="说明" />
            <el-table-column prop="flows" label="流数" width="70" align="right">
              <template #default="{ row }">
                <span :class="{ active: row.flows > 0 }">{{ row.flows }}</span>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-col>
      <el-col :xs="24" :md="8">
        <el-card shadow="never">
          <template #header>
            <div class="section-header">
              <el-icon><View /></el-icon>
              <span>匿名网络</span>
              <el-tag size="small" type="warning" class="count-tag">{{ anonProtos.length }}</el-tag>
            </div>
          </template>
          <el-table :data="anonTableData" size="small" stripe>
            <el-table-column prop="name" label="协议" width="120">
              <template #default="{ row }">
                <el-tag size="small" type="warning">{{ row.name }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="desc" label="说明" />
            <el-table-column prop="flows" label="流数" width="70" align="right">
              <template #default="{ row }">
                <span :class="{ active: row.flows > 0 }">{{ row.flows }}</span>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-col>
      <el-col :xs="24" :md="8">
        <el-card shadow="never">
          <template #header>
            <div class="section-header">
              <el-icon><SwitchButton /></el-icon>
              <span>代理协议</span>
              <el-tag size="small" type="" class="count-tag">{{ proxyProtos.length }}</el-tag>
            </div>
          </template>
          <el-table :data="proxyTableData" size="small" stripe>
            <el-table-column prop="name" label="协议" width="120">
              <template #default="{ row }">
                <el-tag size="small">{{ row.name }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="desc" label="说明" />
            <el-table-column prop="flows" label="流数" width="70" align="right">
              <template #default="{ row }">
                <span :class="{ active: row.flows > 0 }">{{ row.flows }}</span>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── 实时 VPN 流表 ──────────────────────────────────── -->
    <el-card shadow="never" class="body-row">
      <template #header>
        <div class="section-header">
          <el-icon><List /></el-icon>
          <span>最近 VPN / 匿名 / 代理连接</span>
          <el-tag size="small" type="info" class="count-tag">{{ vpnFlows.length }}</el-tag>
          <el-button size="small" :icon="Refresh" style="margin-left:auto" @click="loadVpnFlows">刷新</el-button>
        </div>
      </template>
      <el-table :data="vpnFlows" size="small" stripe :max-height="400"
                empty-text="暂无检测到的 VPN/匿名/代理连接">
        <el-table-column prop="timestamp" label="时间" width="180">
          <template #default="{ row }"><span class="mono small">{{ formatTime(row.timestamp) }}</span></template>
        </el-table-column>
        <el-table-column label="协议" width="140">
          <template #default="{ row }">
            <el-tag size="small" :type="tagType(row)">{{ row.app_proto || row.master_proto }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="源" min-width="160">
          <template #default="{ row }">
            <span class="mono small">{{ prettyIP(row.five_tuple.src_ip) }}:{{ row.five_tuple.src_port }}</span>
          </template>
        </el-table-column>
        <el-table-column label="目的" min-width="160">
          <template #default="{ row }">
            <span class="mono small">{{ prettyIP(row.five_tuple.dst_ip) }}:{{ row.five_tuple.dst_port }}</span>
          </template>
        </el-table-column>
        <el-table-column label="SNI / Host" min-width="180">
          <template #default="{ row }">
            <span class="mono small">{{ ellipsis(row.host, 40) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="字节" width="100" align="right">
          <template #default="{ row }">{{ formatBytes(row.bytes_count) }}</template>
        </el-table-column>
        <el-table-column label="持续" width="90" align="right">
          <template #default="{ row }">{{ formatDurationMs(row.duration_ms) }}</template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts/core'
import { PieChart as PieChartComponent, BarChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { Lock, Refresh, View, SwitchButton, CircleCheckFilled } from '@element-plus/icons-vue'

import StatCard from '@/components/StatCard.vue'
import { useProbeStore } from '@/stores/probe'
import { api } from '@/api/client'
import type { Flow } from '@/api/types'
import {
  ellipsis,
  formatBytes,
  formatDurationMs,
  formatNumber,
  formatTime,
  prettyIP,
} from '@/utils/format'

echarts.use([PieChartComponent, BarChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])

const store = useProbeStore()

// ── 协议分类定义 ──
interface Proto { name: string; desc: string }

const vpnProtos: Proto[] = [
  { name: 'IPSec', desc: 'IP 安全协议 — ESP/AH 封装' },
  { name: 'PPTP', desc: '点对点隧道协议' },
  { name: 'OpenVPN', desc: 'OpenVPN 加密隧道' },
  { name: 'CiscoVPN', desc: 'Cisco AnyConnect / IPSec VPN' },
  { name: 'WireGuard', desc: '现代高性能 VPN' },
  { name: 'SoftEther', desc: 'SoftEther 多协议隧道' },
  { name: 'Tailscale', desc: 'WireGuard 封装的网格 VPN' },
  { name: 'Tinc', desc: 'Tinc Mesh VPN 隧道' },
  { name: 'TunnelBear', desc: 'TunnelBear VPN' },
  { name: 'Cloudflare_WARP', desc: 'Cloudflare 1.1.1.1 WARP' },
  { name: 'Hotspot_Shield', desc: 'Hotspot Shield VPN' },
  { name: 'Opera_VPN', desc: 'Opera 内置 VPN' },
  { name: 'ProtonVPN', desc: 'ProtonVPN 隧道' },
  { name: 'Mullvad', desc: 'Mullvad VPN' },
  { name: 'PIA', desc: 'Private Internet Access' },
  { name: 'NordVPN', desc: 'NordVPN 隧道' },
  { name: 'Surfshark', desc: 'Surfshark VPN' },
  { name: 'CactusVPN', desc: 'CactusVPN 隧道' },
  { name: 'Windscribe', desc: 'Windscribe VPN' },
  { name: 'ExpressVPN', desc: 'ExpressVPN 隧道' },
]
const vpnNameSet = new Set(vpnProtos.map(p => p.name))

const anonProtos: Proto[] = [
  { name: 'Tor', desc: 'Tor 洋葱路由匿名网络' },
  { name: 'Psiphon', desc: 'Psiphon 审查规避工具' },
  { name: 'Ultrasurf', desc: 'Ultrasurf 代理' },
  { name: 'I2P', desc: 'I2P 匿名网络' },
]
const anonNameSet = new Set(anonProtos.map(p => p.name))

const proxyProtos: Proto[] = [
  { name: 'SOCKS', desc: 'SOCKS4/5 代理协议' },
  { name: 'HTTP_Proxy', desc: 'HTTP CONNECT 代理' },
  { name: 'HTTP_Connect', desc: 'HTTP 隧道代理' },
  { name: 'Shadowsocks', desc: 'Shadowsocks 加密代理' },
  { name: 'V2Ray', desc: 'V2Ray / Xray 代理工具' },
]
const proxyNameSet = new Set(proxyProtos.map(p => p.name))

const allVpnProtos = [...vpnProtos, ...anonProtos, ...proxyProtos]
const allNameSet = new Set(allVpnProtos.map(p => p.name))

// ── 从 nDPI 直方图提取流量计数 ──
function flowCountsFor(nameSet: Set<string>) {
  return computed(() => {
    const rows = store.ndpi?.protocols ?? []
    const m = new Map<string, number>()
    for (const r of rows) {
      const name = r.app_name || r.master_name
      if (nameSet.has(name)) m.set(name, (m.get(name) ?? 0) + r.count)
    }
    return m
  })
}

const vpnCounts = flowCountsFor(vpnNameSet)
const anonCounts = flowCountsFor(anonNameSet)
const proxyCounts = flowCountsFor(proxyNameSet)
const allCounts = flowCountsFor(allNameSet)

function sumMap(m: Map<string, number>): number {
  let s = 0; for (const v of m.values()) s += v; return s
}

const vpnFlowCount = computed(() => sumMap(allCounts.value))
const anonFlowCount = computed(() => sumMap(anonCounts.value))
const proxyFlowCount = computed(() => sumMap(proxyCounts.value))
const vpnTypeCount = computed(() => {
  let c = 0; for (const v of allCounts.value.values()) if (v > 0) c++; return c
})

// 表格数据 = 静态描述 + 实时流数
function enrichTable(protos: Proto[], counts: Map<string, number>) {
  return protos.map(p => ({ ...p, flows: counts.get(p.name) ?? 0 }))
}
const vpnTableData = computed(() => enrichTable(vpnProtos, vpnCounts.value))
const anonTableData = computed(() => enrichTable(anonProtos, anonCounts.value))
const proxyTableData = computed(() => enrichTable(proxyProtos, proxyCounts.value))

// ── 实时 VPN 流表 ──
const vpnFlows = ref<Flow[]>([])

async function loadVpnFlows() {
  try {
    const flows = await api.recentFlows(500)
    vpnFlows.value = flows.filter(f => {
      const proto = f.app_proto || f.master_proto || ''
      return allNameSet.has(proto)
    }).slice(0, 100)
  } catch { /* ignore */ }
}

function tagType(row: Flow): string {
  const p = row.app_proto || row.master_proto || ''
  if (anonNameSet.has(p)) return 'danger'
  if (vpnNameSet.has(p)) return 'warning'
  return ''
}

// ── ECharts: 分类饼图 ──
const pieEl = ref<HTMLElement>()
let pieChart: echarts.ECharts | null = null

const pieData = computed(() => {
  const vpn = sumMap(vpnCounts.value)
  const anon = sumMap(anonCounts.value)
  const proxy = sumMap(proxyCounts.value)
  const items: { name: string; value: number; itemStyle: { color: string } }[] = []
  if (vpn > 0) items.push({ name: 'VPN', value: vpn, itemStyle: { color: '#ef4444' } })
  if (anon > 0) items.push({ name: '匿名网络', value: anon, itemStyle: { color: '#f97316' } })
  if (proxy > 0) items.push({ name: '代理', value: proxy, itemStyle: { color: '#8b5cf6' } })
  return items
})

function initPie() {
  if (!pieEl.value) return
  pieChart = echarts.init(pieEl.value)
  pieChart.setOption({
    tooltip: { trigger: 'item', formatter: '{b}: {c} 流 ({d}%)' },
    legend: { bottom: 0 },
    series: [{
      type: 'pie', radius: ['45%', '72%'], center: ['50%', '45%'],
      avoidLabelOverlap: true,
      itemStyle: { borderRadius: 4, borderColor: '#fff', borderWidth: 2 },
      label: { show: true, formatter: '{b}\n{c}', fontSize: 12 },
      data: [],
    }],
  })
}

function rebuildPie() {
  pieChart?.setOption({ series: [{ data: pieData.value }] })
}

// ── ECharts: 协议柱图 ──
const barEl = ref<HTMLElement>()
let barChart: echarts.ECharts | null = null

const barData = computed(() => {
  return [...allCounts.value.entries()]
    .filter(([, v]) => v > 0)
    .sort((a, b) => b[1] - a[1])
    .slice(0, 15)
})

function initBar() {
  if (!barEl.value) return
  barChart = echarts.init(barEl.value)
  barChart.setOption({
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
    grid: { left: 120, right: 30, top: 10, bottom: 10 },
    xAxis: { type: 'value', axisLabel: { fontSize: 11 } },
    yAxis: { type: 'category', data: [], axisLabel: { fontSize: 11 }, inverse: true },
    series: [{
      type: 'bar', barMaxWidth: 22,
      itemStyle: {
        borderRadius: [0, 3, 3, 0],
        color(params: { dataIndex: number }) {
          const colors = ['#ef4444', '#f97316', '#f59e0b', '#22c55e', '#3b82f6', '#8b5cf6', '#ec4899']
          return colors[params.dataIndex % colors.length]
        },
      },
      data: [],
    }],
  })
}

function rebuildBar() {
  if (!barChart) return
  const d = barData.value
  barChart.setOption({
    yAxis: { data: d.map(([n]) => n) },
    series: [{ data: d.map(([, v]) => v) }],
  })
}

// ── 生命周期 ──
const onResize = () => { pieChart?.resize(); barChart?.resize() }
let flowTimer: number | null = null

onMounted(() => {
  initPie(); initBar()
  rebuildPie(); rebuildBar()
  void loadVpnFlows()
  flowTimer = window.setInterval(loadVpnFlows, 5000)
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  pieChart?.dispose(); barChart?.dispose()
  pieChart = null; barChart = null
  if (flowTimer != null) window.clearInterval(flowTimer)
  window.removeEventListener('resize', onResize)
})

watch(pieData, rebuildPie, { deep: true })
watch(barData, rebuildBar, { deep: true })
</script>

<style scoped>
.kpi-row { margin-bottom: 14px; }
.body-row { margin-bottom: 14px; }
.section-header { display: flex; align-items: center; gap: 8px; font-weight: 600; }
.count-tag { margin-left: auto; }
.chart-card :deep(.el-card__body) { padding: 12px; }
.chart-canvas { width: 100%; height: 280px; }
.chart-canvas-tall { width: 100%; height: 320px; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.muted { color: var(--el-text-color-secondary); }
.active { color: var(--el-color-danger); font-weight: 600; }
</style>
