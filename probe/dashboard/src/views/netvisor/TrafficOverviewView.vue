<template>
  <div class="to-page">
    <!-- 5 张统计卡片 -->
    <div class="to-summary-row">
      <div class="to-stat-card to-stat-traffic">
        <div class="to-stat-icon to-icon-traffic">
          <el-icon :size="22"><Upload /></el-icon>
        </div>
        <div class="to-stat-body">
          <div class="to-stat-metric"><span class="to-stat-key">上行</span><span class="to-stat-val">{{ fmtBps(kpi.upBps) }}</span></div>
          <div class="to-stat-metric"><span class="to-stat-key">下行</span><span class="to-stat-val">{{ fmtBps(kpi.downBps) }}</span></div>
        </div>
      </div>
      <div class="to-stat-card to-stat-conn">
        <div class="to-stat-icon to-icon-conn">
          <el-icon :size="22"><Connection /></el-icon>
        </div>
        <div class="to-stat-body">
          <div class="to-stat-metric to-stat-main"><span class="to-stat-key">连接数</span><span class="to-stat-val to-stat-val-lg">{{ fmtNum(kpi.totalConns) }}</span></div>
          <div class="to-stat-sub-grid">
            <div class="to-stat-sub"><span>TCP</span><strong>{{ fmtNum(kpi.tcpConns) }}</strong></div>
            <div class="to-stat-sub"><span>UDP</span><strong>{{ fmtNum(kpi.udpConns) }}</strong></div>
            <div class="to-stat-sub"><span>ICMP</span><strong>{{ fmtNum(kpi.icmpConns) }}</strong></div>
          </div>
        </div>
      </div>
      <div class="to-stat-card to-stat-users">
        <div class="to-stat-icon to-icon-user">
          <el-icon :size="22"><User /></el-icon>
        </div>
        <div class="to-stat-body">
          <div class="to-stat-metric"><span class="to-stat-key">当前</span><span class="to-stat-val">{{ fmtNum(kpi.currentUsers) }}</span></div>
          <div class="to-stat-metric"><span class="to-stat-key">峰值</span><span class="to-stat-val">{{ fmtNum(kpi.peakUsers) }}</span></div>
        </div>
      </div>
      <div class="to-stat-card to-stat-pps">
        <div class="to-stat-icon to-icon-pps">
          <el-icon :size="22"><DataLine /></el-icon>
        </div>
        <div class="to-stat-body">
          <div class="to-stat-metric"><span class="to-stat-key">PPS</span><span class="to-stat-val">{{ fmtNum(kpi.pps) }}</span></div>
          <div class="to-stat-metric"><span class="to-stat-key">SYN ACK</span><span class="to-stat-val">{{ fmtNum(kpi.synAck) }}</span></div>
        </div>
      </div>
      <div class="to-stat-card to-stat-refresh">
        <el-button type="primary" :icon="Refresh" circle @click="load" :loading="loading" />
      </div>
    </div>

    <!-- 第一行：上行趋势 + 流量概况组合图 -->
    <div class="to-chart-row">
      <div class="to-chart-panel to-panel-wide">
        <div class="to-panel-head"><h3 class="to-panel-title">上行趋势</h3></div>
        <div ref="upstreamRef" class="to-chart-canvas" />
      </div>
      <div class="to-chart-panel to-panel-narrow">
        <div class="to-panel-head"><h3 class="to-panel-title">流量概况</h3></div>
        <div ref="overviewRef" class="to-chart-canvas" />
      </div>
    </div>

    <!-- 第二行：下行趋势 + 流量分布饼图 -->
    <div class="to-chart-row">
      <div class="to-chart-panel to-panel-wide">
        <div class="to-panel-head"><h3 class="to-panel-title">下行趋势</h3></div>
        <div ref="downstreamRef" class="to-chart-canvas" />
      </div>
      <div class="to-chart-panel to-panel-narrow">
        <div class="to-panel-head"><h3 class="to-panel-title">流量分布</h3></div>
        <div ref="trafficPieRef" class="to-chart-canvas" />
      </div>
    </div>

    <!-- 第三行：连接趋势 + 连接分布饼图 -->
    <div class="to-chart-row">
      <div class="to-chart-panel to-panel-wide">
        <div class="to-panel-head"><h3 class="to-panel-title">连接趋势</h3></div>
        <div ref="connTrendRef" class="to-chart-canvas" />
      </div>
      <div class="to-chart-panel to-panel-narrow">
        <div class="to-panel-head"><h3 class="to-panel-title">连接分布</h3></div>
        <div ref="connPieRef" class="to-chart-canvas" />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { Refresh, Upload, Connection, User, DataLine } from '@element-plus/icons-vue'
import * as echarts from 'echarts'

const loading = ref(false)
const upstreamRef = ref<HTMLElement | null>(null)
const downstreamRef = ref<HTMLElement | null>(null)
const overviewRef = ref<HTMLElement | null>(null)
const trafficPieRef = ref<HTMLElement | null>(null)
const connTrendRef = ref<HTMLElement | null>(null)
const connPieRef = ref<HTMLElement | null>(null)

let charts: echarts.ECharts[] = []

const kpi = ref({
  upBps: 0, downBps: 0,
  totalConns: 0, tcpConns: 0, udpConns: 0, icmpConns: 0,
  currentUsers: 0, peakUsers: 0,
  pps: 0, synAck: 0,
})

function fmtBytes(n: number): string {
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' GB'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + ' MB'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' KB'
  return n + ' B'
}
function fmtBps(n: number): string {
  if (n >= 1e9) return (n / 1e9).toFixed(2) + ' Gbps'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + ' Mbps'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + ' Kbps'
  return n + ' bps'
}
function fmtNum(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(n)
}

async function load() {
  loading.value = true
  try {
    const [bwResp, statsResp, flowsResp] = await Promise.all([
      fetch('/traffic/bandwidth?seconds=300').then(r => r.json()).catch(() => []),
      fetch('/stats').then(r => r.json()).catch(() => ({})),
      fetch('/recent/flows?n=500').then(r => r.json()).catch(() => []),
    ])

    const samples: any[] = Array.isArray(bwResp) ? bwResp : []
    const flows: any[] = Array.isArray(flowsResp) ? flowsResp : []

    // KPI
    const last = samples.length ? samples[samples.length - 1] : null
    const upBps = last ? (last.bytes_out || 0) * 8 : 0
    const downBps = last ? (last.bytes_in || 0) * 8 : 0
    const totalPkts = samples.reduce((s: number, p: any) => s + (p.pkts_in || 0) + (p.pkts_out || 0), 0)

    // 连接分类统计
    let tcpConns = 0, udpConns = 0, icmpConns = 0
    const srcIps = new Set<string>()
    flows.forEach((f: any) => {
      const proto = (f.five_tuple?.protocol || f.protocol || '').toUpperCase()
      if (proto === 'TCP' || proto === '6') tcpConns++
      else if (proto === 'UDP' || proto === '17') udpConns++
      else if (proto.includes('ICMP')) icmpConns++
      if (f.five_tuple?.src_ip) srcIps.add(f.five_tuple.src_ip)
    })

    kpi.value = {
      upBps, downBps,
      totalConns: statsResp?.active_flows || flows.length,
      tcpConns, udpConns, icmpConns,
      currentUsers: srcIps.size,
      peakUsers: Math.max(srcIps.size, statsResp?.peak_users || 0),
      pps: last ? (last.pkts_in || 0) + (last.pkts_out || 0) : 0,
      synAck: statsResp?.syn_ack || 0,
    }

    renderCharts(samples, flows)
  } catch { /* silent */ } finally { loading.value = false }
}

function renderCharts(samples: any[], flows: any[]) {
  charts.forEach(c => c.dispose())
  charts = []

  const xLabels = samples.map((p: any) => {
    const d = new Date(p.ts)
    return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  })
  const upData = samples.map((p: any) => +((p.bytes_out || 0) * 8 / 1000).toFixed(1))
  const downData = samples.map((p: any) => +((p.bytes_in || 0) * 8 / 1000).toFixed(1))
  const connData = samples.map((p: any) => (p.active_flows || p.flows || 0))
  const totalData = samples.map((p: any) => +(((p.bytes_in || 0) + (p.bytes_out || 0)) * 8 / 1000).toFixed(1))

  const areaBase = { type: 'line' as const, smooth: true, areaStyle: { opacity: 0.3 }, symbol: 'none' }
  const gridBase = { left: 60, right: 20, top: 30, bottom: 30 }

  // 上行趋势
  if (upstreamRef.value) {
    const c = echarts.init(upstreamRef.value)
    charts.push(c)
    c.setOption({
      tooltip: { trigger: 'axis' },
      grid: gridBase,
      xAxis: { type: 'category', data: xLabels, axisLabel: { fontSize: 10 } },
      yAxis: { type: 'value', name: 'Kbps', nameTextStyle: { fontSize: 10 } },
      series: [{ ...areaBase, data: upData, itemStyle: { color: '#91cc75' }, areaStyle: { opacity: 0.3, color: '#91cc75' } }],
    })
  }

  // 下行趋势
  if (downstreamRef.value) {
    const c = echarts.init(downstreamRef.value)
    charts.push(c)
    c.setOption({
      tooltip: { trigger: 'axis' },
      grid: gridBase,
      xAxis: { type: 'category', data: xLabels, axisLabel: { fontSize: 10 } },
      yAxis: { type: 'value', name: 'Kbps', nameTextStyle: { fontSize: 10 } },
      series: [{ ...areaBase, data: downData, itemStyle: { color: '#5470c6' }, areaStyle: { opacity: 0.3, color: '#5470c6' } }],
    })
  }

  // 流量概况组合图（bps + session）
  if (overviewRef.value) {
    const c = echarts.init(overviewRef.value)
    charts.push(c)
    c.setOption({
      tooltip: { trigger: 'axis' },
      legend: { data: ['带宽', '连接数'], top: 0, textStyle: { fontSize: 11 } },
      grid: { left: 50, right: 50, top: 30, bottom: 30 },
      xAxis: { type: 'category', data: xLabels, axisLabel: { fontSize: 9 } },
      yAxis: [
        { type: 'value', name: 'Kbps', nameTextStyle: { fontSize: 10 }, splitLine: { lineStyle: { type: 'dashed' } } },
        { type: 'value', name: 'Session#', nameTextStyle: { fontSize: 10 }, splitLine: { show: false } },
      ],
      series: [
        { name: '带宽', ...areaBase, data: totalData, yAxisIndex: 0, itemStyle: { color: '#fac858' }, areaStyle: { opacity: 0.2, color: '#fac858' } },
        { name: '连接数', type: 'bar', data: connData, yAxisIndex: 1, itemStyle: { color: 'rgba(84,112,198,0.5)' }, barWidth: '40%' },
      ],
    })
  }

  // 连接趋势
  if (connTrendRef.value) {
    const c = echarts.init(connTrendRef.value)
    charts.push(c)
    c.setOption({
      tooltip: { trigger: 'axis' },
      grid: gridBase,
      xAxis: { type: 'category', data: xLabels, axisLabel: { fontSize: 10 } },
      yAxis: { type: 'value', name: 'Session#', nameTextStyle: { fontSize: 10 } },
      series: [{ ...areaBase, data: connData, itemStyle: { color: '#ee6666' }, areaStyle: { opacity: 0.3, color: '#ee6666' } }],
    })
  }

  // 流量分布饼图（按协议）
  if (trafficPieRef.value) {
    const c = echarts.init(trafficPieRef.value)
    charts.push(c)
    const protoBytes = new Map<string, number>()
    flows.forEach((f: any) => {
      const proto = f.app_proto || f.master_proto || 'Other'
      protoBytes.set(proto, (protoBytes.get(proto) || 0) + (f.bytes_count || 0))
    })
    const pieData = [...protoBytes.entries()]
      .sort((a, b) => b[1] - a[1])
      .slice(0, 8)
      .map(([name, value]) => ({ name, value }))
    c.setOption({
      tooltip: { trigger: 'item', formatter: '{b}: {d}%' },
      series: [{ type: 'pie', radius: ['30%', '60%'], label: { fontSize: 10 }, data: pieData }],
    })
  }

  // 连接分布饼图（TCP/UDP/ICMP/Other）
  if (connPieRef.value) {
    const c = echarts.init(connPieRef.value)
    charts.push(c)
    const connPieData = [
      { name: 'TCP', value: kpi.value.tcpConns, itemStyle: { color: '#5470c6' } },
      { name: 'UDP', value: kpi.value.udpConns, itemStyle: { color: '#91cc75' } },
      { name: 'ICMP', value: kpi.value.icmpConns, itemStyle: { color: '#fac858' } },
      { name: 'Other', value: Math.max(0, kpi.value.totalConns - kpi.value.tcpConns - kpi.value.udpConns - kpi.value.icmpConns), itemStyle: { color: '#ee6666' } },
    ].filter(d => d.value > 0)
    c.setOption({
      tooltip: { trigger: 'item', formatter: '{b}: {c} ({d}%)' },
      series: [{ type: 'pie', radius: ['30%', '60%'], label: { fontSize: 10 }, data: connPieData }],
    })
  }
}

function handleResize() { charts.forEach(c => c.resize()) }

let timer: any = null
onMounted(() => {
  load()
  timer = setInterval(load, 5000)
  window.addEventListener('resize', handleResize)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  charts.forEach(c => c.dispose())
  window.removeEventListener('resize', handleResize)
})
</script>

<style scoped>
.to-page {
  padding: 20px;
  height: calc(100vh - 100px);
  overflow-y: auto;
}

/* 统计卡片行 */
.to-summary-row {
  display: flex;
  gap: 12px;
  margin-bottom: 20px;
  flex-wrap: wrap;
}
.to-stat-card {
  flex: 1;
  min-width: 180px;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 16px 18px;
  border-radius: 10px;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color-light);
  box-shadow: 0 2px 8px rgba(0,0,0,0.04);
}
.to-stat-icon {
  width: 44px; height: 44px;
  border-radius: 10px;
  display: flex; align-items: center; justify-content: center;
  color: white; flex-shrink: 0;
}
.to-icon-traffic { background: linear-gradient(135deg, #61afef, #4596d9); }
.to-icon-conn { background: linear-gradient(135deg, #c678dd, #b562cc); }
.to-icon-user { background: linear-gradient(135deg, #98c379, #7eb368); }
.to-icon-pps { background: linear-gradient(135deg, #e5c07b, #d5ad65); }
.to-stat-body { flex: 1; min-width: 0; }
.to-stat-metric { display: flex; justify-content: space-between; align-items: baseline; margin-bottom: 2px; }
.to-stat-key { font-size: 12px; color: var(--el-text-color-secondary); }
.to-stat-val { font-size: 15px; font-weight: 700; color: var(--el-text-color-primary); }
.to-stat-val-lg { font-size: 20px; }
.to-stat-sub-grid { display: flex; gap: 10px; margin-top: 4px; }
.to-stat-sub { font-size: 11px; color: var(--el-text-color-secondary); }
.to-stat-sub strong { color: var(--el-text-color-primary); margin-left: 3px; }
.to-stat-refresh { flex: 0 0 auto; min-width: auto; justify-content: center; }

/* 图表行 */
.to-chart-row {
  display: flex;
  gap: 12px;
  margin-bottom: 16px;
}
.to-chart-panel {
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color-light);
  border-radius: 10px;
  padding: 14px;
  box-shadow: 0 2px 8px rgba(0,0,0,0.04);
}
.to-panel-wide { flex: 2; }
.to-panel-narrow { flex: 1; }
.to-panel-head { margin-bottom: 8px; }
.to-panel-title { font-size: 14px; font-weight: 600; color: var(--el-text-color-primary); margin: 0; }
.to-chart-canvas { height: 220px; }
</style>
