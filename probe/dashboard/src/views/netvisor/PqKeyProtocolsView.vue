<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist" aria-label="重点协议">
        <button v-for="p in protocols" :key="p" type="button" class="nv-tab" :class="{ active: activeProtocol === p }" role="tab" @click="switchProtocol(p)">{{ p }}</button>
      </div>
    </div>
    <div class="nv-tabs-body">
      <div v-for="p in protocols" :key="p" class="kp-protocol-content" :class="{ active: activeProtocol === p }">
        <div class="kp-subtabs">
          <button type="button" class="kp-subtab" :class="{ active: subTab === 'realtime' }" @click="subTab = 'realtime'">实时分析</button>
          <button type="button" class="kp-subtab" :class="{ active: subTab === 'history' }" @click="subTab = 'history'">历史分析</button>
        </div>
        <div class="pq-rt-layout">
          <div class="pq-rt-left">
            <div class="pq-rt-card">
              <div class="pq-rt-card-header"><span class="pq-rt-card-title">客户时延趋势</span></div>
              <div class="pq-rt-card-body"><div ref="clientLatencyChartRef" class="pq-rt-chart"></div>
                <div class="pq-rt-stats"><span class="pq-rt-stat"><span class="pq-rt-stat-label">最大值</span><span class="pq-rt-stat-val">{{ statsData.clientMax.toFixed(1) }} ms</span></span><span class="pq-rt-stat"><span class="pq-rt-stat-label">最小值</span><span class="pq-rt-stat-val">{{ statsData.clientMin.toFixed(1) }} ms</span></span><span class="pq-rt-stat"><span class="pq-rt-stat-label">平均值</span><span class="pq-rt-stat-val">{{ statsData.clientAvg.toFixed(1) }} ms</span></span></div>
              </div>
            </div>
            <div class="pq-rt-card">
              <div class="pq-rt-card-header"><span class="pq-rt-card-title">服务时延趋势</span></div>
              <div class="pq-rt-card-body"><div ref="serverLatencyChartRef" class="pq-rt-chart"></div>
                <div class="pq-rt-stats"><span class="pq-rt-stat"><span class="pq-rt-stat-label">最大值</span><span class="pq-rt-stat-val">{{ statsData.serverMax.toFixed(1) }} ms</span></span><span class="pq-rt-stat"><span class="pq-rt-stat-label">最小值</span><span class="pq-rt-stat-val">{{ statsData.serverMin.toFixed(1) }} ms</span></span><span class="pq-rt-stat"><span class="pq-rt-stat-label">平均值</span><span class="pq-rt-stat-val">{{ statsData.serverAvg.toFixed(1) }} ms</span></span></div>
              </div>
            </div>
            <div class="pq-rt-card">
              <div class="pq-rt-card-header"><span class="pq-rt-card-title">PPS趋势</span></div>
              <div class="pq-rt-card-body"><div ref="ppsChartRef" class="pq-rt-chart"></div>
                <div class="pq-rt-stats"><span class="pq-rt-stat"><span class="pq-rt-stat-label">最大值</span><span class="pq-rt-stat-val">{{ statsData.ppsMax }}</span></span><span class="pq-rt-stat"><span class="pq-rt-stat-label">最小值</span><span class="pq-rt-stat-val">{{ statsData.ppsMin }}</span></span><span class="pq-rt-stat"><span class="pq-rt-stat-label">平均值</span><span class="pq-rt-stat-val">{{ statsData.ppsAvg }}</span></span></div>
              </div>
            </div>
            <div class="pq-rt-card">
              <div class="pq-rt-card-header"><span class="pq-rt-card-title">平均时延趋势</span></div>
              <div class="pq-rt-card-body"><div ref="avgLatencyChartRef" class="pq-rt-chart"></div>
                <div class="pq-rt-stats"><span class="pq-rt-stat"><span class="pq-rt-stat-label">最大值</span><span class="pq-rt-stat-val">{{ statsData.avgMax.toFixed(1) }} ms</span></span><span class="pq-rt-stat"><span class="pq-rt-stat-label">最小值</span><span class="pq-rt-stat-val">{{ statsData.avgMin.toFixed(1) }} ms</span></span><span class="pq-rt-stat"><span class="pq-rt-stat-label">平均值</span><span class="pq-rt-stat-val">{{ statsData.avgAvg.toFixed(1) }} ms</span></span></div>
              </div>
            </div>
          </div>
          <div class="pq-rt-right">
            <div class="pq-rt-card">
              <div class="pq-rt-card-header"><span class="pq-rt-card-title">客户时延分布</span></div>
              <div class="pq-rt-card-body pq-rt-pie-body"><div ref="clientDistChartRef" class="pq-rt-pie-chart-container"></div></div>
            </div>
            <div class="pq-rt-card">
              <div class="pq-rt-card-header"><span class="pq-rt-card-title">服务时延分布</span></div>
              <div class="pq-rt-card-body pq-rt-pie-body"><div ref="serverDistChartRef" class="pq-rt-pie-chart-container"></div></div>
            </div>
            <div class="pq-rt-card">
              <div class="pq-rt-card-header"><span class="pq-rt-card-title">质差源</span></div>
              <div class="pq-rt-card-body pq-rt-table-body">
                <table class="pq-rt-table"><thead><tr><th style="width:40px;">序号</th><th>IP地址</th><th>总请求数</th><th>失败次数</th><th>平均时延</th></tr></thead>
                <tbody>
                  <tr v-if="!protoData || !protoData.poor_sources || protoData.poor_sources.length === 0"><td colspan="5" class="ou-empty">无数据</td></tr>
                  <tr v-for="(src, idx) in (protoData?.poor_sources || [])" :key="src.ip">
                    <td>{{ idx + 1 }}</td><td>{{ src.ip }}</td><td>{{ src.requests }}</td><td>{{ src.failures }}</td><td>{{ src.avg_latency_ms.toFixed(1) }} ms</td>
                  </tr>
                </tbody></table>
              </div>
            </div>
            <div class="pq-rt-card">
              <div class="pq-rt-card-header"><span class="pq-rt-card-title">质差目标</span></div>
              <div class="pq-rt-card-body pq-rt-table-body">
                <table class="pq-rt-table"><thead><tr><th style="width:40px;">序号</th><th>IP地址</th><th>总请求数</th><th>失败次数</th><th>平均时延</th></tr></thead>
                <tbody>
                  <tr v-if="!protoData || !protoData.poor_destinations || protoData.poor_destinations.length === 0"><td colspan="5" class="ou-empty">无数据</td></tr>
                  <tr v-for="(dst, idx) in (protoData?.poor_destinations || [])" :key="dst.ip">
                    <td>{{ idx + 1 }}</td><td>{{ dst.ip }}</td><td>{{ dst.requests }}</td><td>{{ dst.failures }}</td><td>{{ dst.avg_latency_ms.toFixed(1) }} ms</td>
                  </tr>
                </tbody></table>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, nextTick, watch } from 'vue'
import * as echarts from 'echarts'

const protocols = ['TCP', 'DNS', 'HTTP', 'HTTPS']
const activeProtocol = ref('TCP')
const subTab = ref('realtime')

interface ProtocolSample { ts: string; client_latency_ms: number; server_latency_ms: number; avg_latency_ms: number; pps: number }
interface ProtocolPeer { ip: string; requests: number; failures: number; avg_latency_ms: number }
interface ProtocolStats { protocol: string; samples: ProtocolSample[]; client_latency_dist: Record<string, number>; server_latency_dist: Record<string, number>; poor_sources: ProtocolPeer[]; poor_destinations: ProtocolPeer[] }

const protoData = ref<ProtocolStats | null>(null)
const statsData = ref({ clientMax: 0, clientMin: 0, clientAvg: 0, serverMax: 0, serverMin: 0, serverAvg: 0, ppsMax: 0, ppsMin: 0, ppsAvg: 0, avgMax: 0, avgMin: 0, avgAvg: 0 })

const clientLatencyChartRef = ref<HTMLElement | null>(null)
const serverLatencyChartRef = ref<HTMLElement | null>(null)
const ppsChartRef = ref<HTMLElement | null>(null)
const avgLatencyChartRef = ref<HTMLElement | null>(null)
const clientDistChartRef = ref<HTMLElement | null>(null)
const serverDistChartRef = ref<HTMLElement | null>(null)

let charts: echarts.ECharts[] = []
let timer: ReturnType<typeof setInterval> | null = null

function switchProtocol(p: string) { activeProtocol.value = p; fetchData() }

function computeStats(samples: ProtocolSample[]) {
  const cl = samples.map(s => s.client_latency_ms).filter(v => v > 0)
  const sl = samples.map(s => s.server_latency_ms).filter(v => v > 0)
  const al = samples.map(s => s.avg_latency_ms).filter(v => v > 0)
  const pps = samples.map(s => s.pps)
  const stats = (arr: number[]) => arr.length ? { max: Math.max(...arr), min: Math.min(...arr), avg: arr.reduce((a, b) => a + b, 0) / arr.length } : { max: 0, min: 0, avg: 0 }
  const c = stats(cl), s = stats(sl), a = stats(al), p = stats(pps)
  statsData.value = { clientMax: c.max, clientMin: c.min, clientAvg: c.avg, serverMax: s.max, serverMin: s.min, serverAvg: s.avg, ppsMax: Math.round(p.max), ppsMin: Math.round(p.min), ppsAvg: Math.round(p.avg), avgMax: a.max, avgMin: a.min, avgAvg: a.avg }
}

function lineOpt(title: string, times: string[], data: number[], color: string, unit: string) {
  return {
    grid: { top: 10, bottom: 20, left: 45, right: 10 },
    xAxis: { type: 'category', data: times, axisLabel: { fontSize: 10, formatter: (v: string) => v.slice(11, 19) }, axisLine: { lineStyle: { color: '#e4e7ed' } } },
    yAxis: { type: 'value', axisLabel: { fontSize: 10, formatter: (v: number) => v.toFixed(1) }, splitLine: { lineStyle: { color: '#f0f2f5' } } },
    tooltip: { trigger: 'axis', formatter: (p: any) => `${p[0].axisValue}<br/>${title}: ${p[0].value.toFixed(2)} ${unit}` },
    series: [{ type: 'line', data, smooth: true, symbol: 'none', lineStyle: { width: 1.5, color }, areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [{ offset: 0, color: color + '33' }, { offset: 1, color: color + '05' }]) } }]
  }
}

function pieOpt(dist: Record<string, number>) {
  const data = Object.entries(dist).map(([name, value]) => ({ name, value })).sort((a, b) => b.value - a.value)
  return {
    tooltip: { trigger: 'item', formatter: '{b}: {c} ({d}%)' },
    series: [{ type: 'pie', radius: ['35%', '70%'], data, label: { fontSize: 10 }, itemStyle: { borderRadius: 3 } }]
  }
}

function renderCharts() {
  charts.forEach(c => c.dispose())
  charts = []
  const d = protoData.value
  if (!d) return
  const times = d.samples.map(s => s.ts)
  const initChart = (el: HTMLElement | null, opt: any) => {
    if (!el) return
    const c = echarts.init(el)
    c.setOption(opt)
    charts.push(c)
  }
  initChart(clientLatencyChartRef.value, lineOpt('客户时延', times, d.samples.map(s => s.client_latency_ms), '#5470c6', 'ms'))
  initChart(serverLatencyChartRef.value, lineOpt('服务时延', times, d.samples.map(s => s.server_latency_ms), '#91cc75', 'ms'))
  initChart(ppsChartRef.value, lineOpt('PPS', times, d.samples.map(s => s.pps), '#fac858', 'pps'))
  initChart(avgLatencyChartRef.value, lineOpt('平均时延', times, d.samples.map(s => s.avg_latency_ms), '#ee6666', 'ms'))
  initChart(clientDistChartRef.value, pieOpt(d.client_latency_dist || {}))
  initChart(serverDistChartRef.value, pieOpt(d.server_latency_dist || {}))
}

async function fetchData() {
  try {
    const res = await fetch(`/traffic/key-protocols?proto=${activeProtocol.value}&seconds=300`)
    if (!res.ok) return
    const data: ProtocolStats = await res.json()
    protoData.value = data
    computeStats(data.samples || [])
    await nextTick()
    renderCharts()
  } catch (e) { /* silent */ }
}

onMounted(() => { fetchData(); timer = setInterval(fetchData, 5000) })
onBeforeUnmount(() => { if (timer) clearInterval(timer); charts.forEach(c => c.dispose()) })
watch(activeProtocol, () => fetchData())
</script>

<style scoped>
.nv-border-card { display:flex; flex-direction:column; height:100%; min-height:0; border:1px solid #e4e7ed; border-radius:4px; background:#fff; overflow:hidden; }
.nv-tabs-header { flex-shrink:0; padding:0 16px; border-bottom:1px solid #e4e7ed; background:#fafafa; }
.nv-tabs-nav { display:flex; gap:0; }
.nv-tab { position:relative; padding:12px 20px; border:none; background:transparent; font-size:14px; font-weight:600; color:#606266; cursor:pointer; white-space:nowrap; }
.nv-tab.active { color:#409eff; }
.nv-tab.active::after { content:''; position:absolute; bottom:0; left:20px; right:20px; height:2px; background:#409eff; border-radius:1px 1px 0 0; }
.nv-tabs-body { flex:1; min-height:0; overflow:hidden; }

.kp-protocol-content { display:none; height:100%; flex-direction:column; overflow:auto; }
.kp-protocol-content.active { display:flex; }
.kp-subtabs { display:flex; gap:0; padding:0 16px; border-bottom:1px solid #ebeef5; }
.kp-subtab { padding:10px 18px; border:none; background:transparent; font-size:13px; font-weight:500; color:#606266; cursor:pointer; position:relative; }
.kp-subtab.active { color:#409eff; }
.kp-subtab.active::after { content:''; position:absolute; bottom:0; left:18px; right:18px; height:2px; background:#409eff; border-radius:1px 1px 0 0; }

.pq-rt-layout { display:grid; grid-template-columns:1fr 1fr; gap:12px; padding:12px; align-content:start; }
.pq-rt-left, .pq-rt-right { display:flex; flex-direction:column; gap:12px; }
.pq-rt-card { border:1px solid #ebeef5; border-radius:4px; background:#fff; display:flex; flex-direction:column; }
.pq-rt-card-header { display:flex; align-items:center; justify-content:space-between; padding:10px 14px; border-bottom:1px solid #f0f2f5; }
.pq-rt-card-title { font-size:13px; font-weight:600; color:#303133; }
.pq-rt-card-body { padding:10px 14px; flex:1; }
.pq-rt-chart { height:120px; border-radius:4px; }
.pq-rt-pie-body { display:flex; align-items:center; justify-content:center; min-height:140px; }
.pq-rt-pie-chart-container { width:100%; height:160px; }
.pq-rt-table-body { padding:0; }
.pq-rt-table { width:100%; border-collapse:collapse; font-size:12px; }
.pq-rt-table th { background:#fafbfc; border-bottom:1px solid #ebeef5; padding:6px 10px; text-align:left; font-weight:600; color:#606266; white-space:nowrap; }
.pq-rt-table td { border-bottom:1px solid #f0f2f5; padding:6px 10px; color:#303133; }
.ou-empty { text-align:center; color:#909399; padding:24px 10px !important; }
.pq-rt-stats { display:flex; gap:16px; padding:8px 0 0; }
.pq-rt-stat { display:inline-flex; align-items:center; gap:4px; font-size:12px; color:#606266; }
.pq-rt-stat-label { color:#909399; }
.pq-rt-stat-val { font-weight:600; color:#303133; }
</style>
