<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist" aria-label="质量诊断">
        <button type="button" class="nv-tab active" role="tab" aria-selected="true">质量诊断</button>
      </div>
    </div>
    <div class="nv-tabs-body">
      <div class="tid-page pqd-page">
        <div class="tdh-filters">
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP</span><select class="ou-toolbar-select" disabled><option>任意IP</option></select><input class="ou-toolbar-input tdh-filter-input" placeholder="任意IP" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">过滤源</span><select class="ou-toolbar-select" disabled><option>否</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源端口</span><input class="ou-toolbar-input tdh-filter-input" placeholder="80 / 8000-8080" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP</span><select class="ou-toolbar-select" disabled><option>任意IP</option></select><input class="ou-toolbar-input tdh-filter-input" placeholder="任意IP" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">过滤目标</span><select class="ou-toolbar-select" disabled><option>否</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标端口</span><input class="ou-toolbar-input tdh-filter-input" placeholder="80 / 8000-8080" disabled /></label>
            <div class="tio-range-btns"><button class="tio-range-btn active" disabled>IPv4</button><button class="tio-range-btn" disabled>IPv6</button></div>
          </div>
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">MAC</span><input class="ou-toolbar-input tdh-filter-input" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">应用协议</span><select class="ou-toolbar-select" disabled><option>任意协议</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP ISP</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP ISP</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP区域</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP区域</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
          </div>
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">传输协议</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">域名</span><input class="ou-toolbar-input tdh-filter-input" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">客户时延&gt;=</span><input class="ou-toolbar-input tdh-filter-input pq-unit-input" disabled /><span class="pq-unit">ms</span></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">服务时延&gt;=</span><input class="ou-toolbar-input tdh-filter-input pq-unit-input" disabled /><span class="pq-unit">ms</span></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">应用时延&gt;=</span><input class="ou-toolbar-input tdh-filter-input pq-unit-input" disabled /><span class="pq-unit">ms</span></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">账号备注</span><input class="ou-toolbar-input tdh-filter-input" disabled /></label>
          </div>
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">链路</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field tdh-filter-time"><span class="ou-toolbar-label">时间范围</span><input class="ou-toolbar-input tdh-time-range" value="2026-06-15 10:33:11 - 2026-06-15 10:48:11" disabled /></label>
            <button class="ou-search-btn" disabled>搜索</button>
            <button class="secondary td-reset-btn" disabled>重置</button>
            <button class="link-btn" disabled>⬇ 导出</button>
          </div>
        </div>

        <div class="pq-scroll">
          <div class="pq-mid-grid">
            <section class="tid-chart-panel">
              <div class="tid-chart-head"><h3 class="tid-mini-title">会话趋势</h3></div>
              <div class="tid-chart-body"><div ref="trendChartRef" style="width:100%;height:120px"></div></div>
            </section>
            <section class="tid-mini-panel">
              <div class="tid-mini-head"><h3 class="tid-mini-title">应用协议</h3><button class="tid-expand-btn" disabled>⛶</button></div>
              <div class="ou-table-wrap tid-mini-table-wrap">
                <table class="ou-table tid-mini-table pq-table">
                  <thead><tr><th class="col-idx">序号</th><th>应用协议</th><th class="ou-num">总请求数</th><th class="ou-num">失败次数</th><th class="ou-num">平均时延</th></tr></thead>
                  <tbody>
                    <tr v-for="(r,i) in protos" :key="i"><td class="col-idx">{{ i+1 }}</td><td>{{ r.name }}</td><td class="pq-bar-col"><span class="pq-bar-cell"><span class="pq-bar-track"><span class="pq-bar-fill" :style="{ width: r.reqW + '%' }"></span></span><span class="pq-bar-val">{{ r.req }}</span></span></td><td class="pq-bar-col"><span class="pq-bar-cell"><span class="pq-bar-track"><span class="pq-bar-fill pq-bar-fill-fail" :style="{ width: r.failW + '%' }"></span></span><span class="pq-bar-val">{{ r.fail }}</span></span></td><td><span class="pq-latency-badge" :class="{ 'pq-latency-good': r.good }">{{ r.lat }}</span></td></tr>
                  </tbody>
                </table>
              </div>
              <div class="ou-footer"><div class="ou-pager"><button class="ou-page-btn" disabled>‹</button><button class="ou-page-btn active" disabled>1</button><button class="ou-page-btn" disabled>2</button><button class="ou-page-btn" disabled>›</button></div><span>共 193 条</span></div>
            </section>
          </div>

          <div class="pq-bottom-grid">
            <section class="tid-mini-panel" v-for="mini in minis" :key="mini.title">
              <div class="tid-mini-head"><h3 class="tid-mini-title">{{ mini.title }}</h3><button class="tid-expand-btn" disabled>⛶</button></div>
              <div class="ou-table-wrap tid-mini-table-wrap">
                <table class="ou-table tid-mini-table pq-table">
                  <thead><tr><th class="col-idx">序号</th><th>{{ mini.title }}</th><th class="ou-num">总请求数</th><th class="ou-num">失败次数</th><th class="ou-num">平均时延</th></tr></thead>
                  <tbody>
                    <tr v-for="(r,i) in mini.rows" :key="i"><td class="col-idx">{{ i+1 }}</td><td><span class="tid-link dt-ellipsis">{{ r.name }}</span></td><td class="pq-bar-col"><span class="pq-bar-cell"><span class="pq-bar-track"><span class="pq-bar-fill" :style="{ width: r.reqW + '%' }"></span></span><span class="pq-bar-val">{{ r.req }}</span></span></td><td class="pq-bar-col"><span class="pq-bar-cell"><span class="pq-bar-track"><span class="pq-bar-fill pq-bar-fill-fail" :style="{ width: r.failW + '%' }"></span></span><span class="pq-bar-val">{{ r.fail }}</span></span></td><td><span class="pq-latency-badge" :class="{ 'pq-latency-good': r.good }">{{ r.lat }}</span></td></tr>
                  </tbody>
                </table>
              </div>
              <div class="ou-footer"><div class="ou-pager"><button class="ou-page-btn" disabled>‹</button><button class="ou-page-btn active" disabled>1</button><button class="ou-page-btn" disabled>2</button><button class="ou-page-btn" disabled>3</button><span class="ou-page-ellipsis">…</span><button class="ou-page-btn" disabled>{{ mini.pages }}</button><button class="ou-page-btn" disabled>›</button></div><span>共 {{ mini.total }} 条</span></div>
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

const data = ref<any>(null)
const trendChartRef = ref<HTMLElement|null>(null)
let charts: echarts.ECharts[] = []
let timer: ReturnType<typeof setInterval>|null = null

interface Row { name: string; req: number; reqW: number; fail: number; failW: number; lat: string; good: boolean }

const protos = ref<Row[]>([])
const minis = ref<{title:string;total:number;pages:number;rows:Row[]}[]>([
  { title: '源IP', total: 0, pages: 0, rows: [] },
  { title: '目标IP', total: 0, pages: 0, rows: [] },
  { title: '目标域名', total: 0, pages: 0, rows: [] },
])

function toRows(arr: any[]): Row[] {
  if (!arr || !arr.length) return []
  const maxReq = Math.max(...arr.map((r:any) => r.requests))
  return arr.map((r:any) => ({
    name: r.name, req: r.requests, reqW: maxReq ? Math.round(r.requests/maxReq*100) : 0,
    fail: r.failures, failW: r.requests ? Math.round(r.failures/r.requests*100) : 0,
    lat: (r.avg_ms||0).toFixed(2), good: (r.avg_ms||0) < 100
  }))
}

function renderChart() {
  charts.forEach(c=>c.dispose()); charts=[]
  if (!data.value?.session_trend?.length || !trendChartRef.value) return
  const times = data.value.session_trend.map((s:any)=>s.ts)
  const vals = data.value.session_trend.map((s:any)=>s.pps)
  const c = echarts.init(trendChartRef.value)
  c.setOption({ grid:{top:10,bottom:20,left:50,right:10}, xAxis:{type:'category',data:times,axisLabel:{fontSize:10,formatter:(v:string)=>v.slice(11,19)}}, yAxis:{type:'value',axisLabel:{fontSize:10},splitLine:{lineStyle:{color:'#f0f2f5'}}}, tooltip:{trigger:'axis'}, series:[{type:'line',data:vals,smooth:true,symbol:'none',lineStyle:{width:1.5,color:'#5470c6'},areaStyle:{color:new echarts.graphic.LinearGradient(0,0,0,1,[{offset:0,color:'#5470c633'},{offset:1,color:'#5470c605'}])}}] })
  charts.push(c)
}

async function fetchData() {
  try {
    const r = await fetch('/traffic/pq-diagnosis?seconds=300')
    if (!r.ok) return
    const d = await r.json()
    data.value = d
    protos.value = toRows(d.by_protocol || [])
    minis.value = [
      { title: '源IP', total: (d.by_src_ip||[]).length, pages: 1, rows: toRows(d.by_src_ip||[]) },
      { title: '目标IP', total: (d.by_dst_ip||[]).length, pages: 1, rows: toRows(d.by_dst_ip||[]) },
      { title: '目标域名', total: (d.by_domain||[]).length, pages: 1, rows: toRows(d.by_domain||[]) },
    ]
    await nextTick()
    renderChart()
  } catch(e) {}
}

onMounted(()=>{ fetchData(); timer=setInterval(fetchData,5000) })
onBeforeUnmount(()=>{ if(timer)clearInterval(timer); charts.forEach(c=>c.dispose()) })
</script>

<style scoped>
.pq-scroll { flex:1; min-height:0; overflow:auto; display:flex; flex-direction:column; gap:12px; padding:12px; }
.pq-mid-grid { display:grid; grid-template-columns:1fr 1fr; gap:12px; }
.pq-bottom-grid { display:grid; grid-template-columns:repeat(3, minmax(0,1fr)); gap:12px; }
.pq-unit { font-size:12px; color:#909399; margin-left:-4px; }
.pq-unit-input { width:80px; }
.pq-table th, .pq-table td { font-size:12px; padding:6px 8px; }
.pq-bar-col { width:150px; }
.pq-bar-cell { display:flex; align-items:center; gap:6px; }
.pq-bar-track { flex:1; height:6px; background:#f0f2f5; border-radius:3px; overflow:hidden; min-width:40px; }
.pq-bar-fill { display:block; height:100%; background:#409eff; border-radius:3px; }
.pq-bar-fill-fail { background:#f56c6c; }
.pq-bar-val { font-variant-numeric:tabular-nums; min-width:56px; text-align:right; font-size:11px; color:#606266; }
.pq-latency-badge { display:inline-block; padding:1px 8px; border-radius:2px; font-size:11px; font-weight:600; background:#fef0f0; color:#f56c6c; font-variant-numeric:tabular-nums; }
.pq-latency-good { background:#f0f9eb; color:#67c23a; }
.dt-ellipsis { display:inline-block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; vertical-align:bottom; max-width:180px; }
@media (max-width:1200px){ .pq-mid-grid,.pq-bottom-grid { grid-template-columns:1fr; } }
</style>
