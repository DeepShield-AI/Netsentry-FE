<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav nv-tabs-nav-wrap" role="tablist" aria-label="协议重传">
        <button v-for="t in tabs" :key="t.key" type="button" class="nv-tab" :class="{ active: activeTab === t.key }" role="tab" @click="activeTab = t.key">{{ t.label }}</button>
      </div>
    </div>
    <div class="nv-tabs-body">

      <!-- 协议重传 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'protocol' }">
        <div class="ou-toolbar">
          <div class="ou-toolbar-item"><span class="ou-toolbar-label">应用协议</span><select class="ou-toolbar-select" disabled><option>任意</option></select></div>
          <div class="ou-toolbar-item"><span class="ou-toolbar-label">重传率&gt;=</span><input class="ou-toolbar-input" placeholder="0" disabled style="width:80px" /><span class="pq-unit">%</span></div>
          <div class="ou-toolbar-item"><span class="ou-toolbar-label">关键字搜索</span><input class="ou-toolbar-input" disabled /></div>
          <button class="ou-search-btn" disabled>搜索</button>
          <button class="secondary td-reset-btn" disabled>重置</button>
        </div>
        <div class="ou-table-wrap">
          <table class="ou-table pqr-table">
            <thead><tr><th class="col-idx">序号</th><th>应用协议</th><th class="ou-num">连接数</th><th class="ou-num">总包数</th><th class="ou-num">重传包数</th><th class="ou-num">重传率</th></tr></thead>
            <tbody>
              <tr v-for="(r,i) in protoRows" :key="i"><td class="col-idx">{{ i+1 }}</td><td>{{ r.name }}</td><td class="ou-num">{{ r.conn }}</td><td class="ou-num">{{ r.total }}</td><td class="ou-num">{{ r.rt }}</td><td><span class="pq-latency-badge" :class="{ 'pq-latency-good': r.rate < 1 }">{{ r.rate }}%</span></td></tr>
            </tbody>
          </table>
        </div>
        <div class="ou-footer"><div class="ou-footer-left"><div class="ou-pager"><button class="ou-page-btn" disabled>‹</button><button class="ou-page-btn active" disabled>1</button><button class="ou-page-btn" disabled>›</button></div></div><div class="ou-footer-right"><span>共 {{ protoRows.length }} 条</span></div></div>
      </div>

      <!-- 重传趋势 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'trend' }">
        <div class="pqr-trend-grid">
          <section class="tid-chart-panel">
            <div class="tid-chart-head"><h3 class="tid-mini-title">TCP重传率趋势</h3></div>
            <div class="tid-chart-body"><div ref="trendChartRef" style="width:100%;height:180px"></div></div>
          </section>
        </div>
      </div>

      <!-- 历史重传 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'history' }">
        <div class="tdh-filters">
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">MAC</span><input class="ou-toolbar-input tdh-filter-input" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP</span><input class="ou-toolbar-input tdh-filter-input" placeholder="任意IP" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源端口</span><input class="ou-toolbar-input tdh-filter-input" placeholder="80 / 8000-8080" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP</span><input class="ou-toolbar-input tdh-filter-input" placeholder="任意IP" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标端口</span><input class="ou-toolbar-input tdh-filter-input" placeholder="80 / 8000-8080" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">传输协议</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
          </div>
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">应用协议</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP ISP</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP ISP</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP区域</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP区域</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">链路</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
          </div>
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">请求域名</span><input class="ou-toolbar-input tdh-filter-input" disabled /></label>
            <label class="tdh-filter-field tdh-filter-time"><span class="ou-toolbar-label">时间范围</span><input class="ou-toolbar-input tdh-time-range" value="2026-06-15 10:33:11 - 2026-06-15 10:48:11" disabled /></label>
            <button class="ou-search-btn" disabled>搜索</button>
            <button class="secondary td-reset-btn" disabled>重置</button>
          </div>
        </div>
        <div class="pq-scroll">
          <section class="tid-chart-panel">
            <div class="tid-chart-head"><h3 class="tid-mini-title">重传率</h3></div>
            <div class="tid-chart-body"><div class="to-chart-plot"><div class="to-chart-placeholder">趋势图占位</div></div></div>
          </section>
          <div class="pq-bottom-grid pqr-history-grid">
            <section class="tid-mini-panel" v-for="mini in historyMinis" :key="mini.title">
              <div class="tid-mini-head"><h3 class="tid-mini-title">{{ mini.title }}</h3></div>
              <div class="ou-table-wrap tid-mini-table-wrap">
                <table class="ou-table tid-mini-table pq-table">
                  <thead><tr><th class="col-idx">序号</th><th>{{ mini.title }}</th><th class="ou-num">连接数</th><th class="ou-num">总包数</th><th class="ou-num">重传包数</th><th class="ou-num">重传率</th></tr></thead>
                  <tbody><tr><td colspan="6" class="ou-empty">无数据</td></tr></tbody>
                </table>
              </div>
            </section>
          </div>
        </div>
      </div>

    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, nextTick } from 'vue'
import * as echarts from 'echarts'
import './nv-shared.css'

const tabs = [{ key: 'protocol', label: '协议重传' }, { key: 'trend', label: '重传趋势' }, { key: 'history', label: '历史重传' }]
const activeTab = ref('protocol')
const trendChartRef = ref<HTMLElement|null>(null)
const protoRows = ref<any[]>([])
const historyMinis = [{ title: '应用协议' }, { title: '源IP' }, { title: '目标IP' }, { title: '目标域名' }]
let charts: echarts.ECharts[] = []
let timer: ReturnType<typeof setInterval>|null = null

function fmtPkts(n: number) {
  if (n >= 1e6) return (n/1e6).toFixed(2) + ' M'
  if (n >= 1e3) return (n/1e3).toFixed(1) + ' K'
  return n.toString()
}

async function fetchData() {
  try {
    const r = await fetch('/traffic/pq-retransmission?seconds=300')
    if (!r.ok) return
    const d = await r.json()
    protoRows.value = (d.entries||[]).map((e: any) => ({
      name: e.name, conn: e.connections, total: fmtPkts(e.total_pkts), rt: e.retrans_pkts, rate: e.rate?.toFixed(2) || 0
    }))
    await nextTick()
    renderTrendChart(d.samples || [])
  } catch(e) {}
}

function renderTrendChart(samples: any[]) {
  charts.forEach(c=>c.dispose()); charts=[]
  if (!samples.length || !trendChartRef.value) return
  const times = samples.map((s:any)=>s.ts)
  const rates = samples.map((s:any)=>s.rate)
  const c = echarts.init(trendChartRef.value)
  c.setOption({ grid:{top:10,bottom:20,left:50,right:10}, xAxis:{type:'category',data:times,axisLabel:{fontSize:10,formatter:(v:string)=>v.slice(11,19)}}, yAxis:{type:'value',name:'%',axisLabel:{fontSize:10},splitLine:{lineStyle:{color:'#f0f2f5'}}}, tooltip:{trigger:'axis'}, series:[{type:'line',data:rates,smooth:true,symbol:'none',lineStyle:{width:1.5,color:'#ee6666'},areaStyle:{color:new echarts.graphic.LinearGradient(0,0,0,1,[{offset:0,color:'#ee666633'},{offset:1,color:'#ee666605'}])}}] })
  charts.push(c)
}

onMounted(()=>{ fetchData(); timer=setInterval(fetchData,5000) })
onBeforeUnmount(()=>{ if(timer)clearInterval(timer); charts.forEach(c=>c.dispose()) })
</script>

<style scoped>
.pqr-table th, .pqr-table td { font-size:12px; padding:6px 8px; }
.pqr-trend-grid { display:grid; grid-template-columns:repeat(2, 1fr); gap:12px; padding:12px; }
.pq-scroll { flex:1; min-height:0; overflow:auto; display:flex; flex-direction:column; gap:12px; padding:12px; }
.pq-bottom-grid { display:grid; grid-template-columns:repeat(2, minmax(0,1fr)); gap:12px; }
.pq-unit { font-size:12px; color:#909399; margin-left:-4px; }
.pq-latency-badge { display:inline-block; padding:1px 8px; border-radius:2px; font-size:11px; font-weight:600; background:#fef0f0; color:#f56c6c; }
.pq-latency-good { background:#f0f9eb; color:#67c23a; }
.pq-table th, .pq-table td { font-size:12px; padding:6px 8px; }
@media (max-width:1200px){ .pqr-trend-grid { grid-template-columns:1fr; } .pq-bottom-grid { grid-template-columns:1fr; } }
</style>
