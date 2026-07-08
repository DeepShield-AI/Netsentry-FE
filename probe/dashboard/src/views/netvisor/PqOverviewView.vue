<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist" aria-label="质量概况">
        <button type="button" class="nv-tab active" role="tab">实时分析</button>
      </div>
    </div>
    <div class="nv-tabs-body">
      <div class="pq-rt-layout">
        <div class="pq-rt-left">
          <div class="pq-rt-card">
            <div class="pq-rt-card-header"><span class="pq-rt-card-title">时延趋势</span><span class="pq-rt-card-badge">请求: {{ data?.total_requests || 0 }} | 失败率: {{ (data?.failure_rate || 0).toFixed(1) }}%</span></div>
            <div class="pq-rt-card-body"><div ref="latencyChartRef" class="pq-rt-chart"></div></div>
          </div>
          <div class="pq-rt-card">
            <div class="pq-rt-card-header"><span class="pq-rt-card-title">PPS趋势</span></div>
            <div class="pq-rt-card-body"><div ref="ppsChartRef" class="pq-rt-chart"></div></div>
          </div>
          <div class="pq-rt-card">
            <div class="pq-rt-card-header"><span class="pq-rt-card-title">平均时延趋势</span></div>
            <div class="pq-rt-card-body"><div ref="avgChartRef" class="pq-rt-chart"></div></div>
          </div>
        </div>
        <div class="pq-rt-right">
          <div class="pq-rt-card">
            <div class="pq-rt-card-header"><span class="pq-rt-card-title">时延分布</span></div>
            <div class="pq-rt-card-body pq-rt-pie-body"><div ref="distChartRef" class="pq-pie-container"></div></div>
          </div>
          <div class="pq-rt-card">
            <div class="pq-rt-card-header"><span class="pq-rt-card-title">质差源</span></div>
            <div class="pq-rt-card-body pq-rt-table-body">
              <table class="pq-rt-table"><thead><tr><th style="width:40px;">序号</th><th>IP地址</th><th>总请求数</th><th>失败次数</th><th>平均时延</th></tr></thead>
              <tbody>
                <tr v-if="!data?.poor_sources?.length"><td colspan="5" class="ou-empty">无数据</td></tr>
                <tr v-for="(s, i) in data?.poor_sources || []" :key="s.ip"><td>{{ i+1 }}</td><td>{{ s.ip }}</td><td>{{ s.requests }}</td><td>{{ s.failures }}</td><td>{{ s.avg_latency_ms.toFixed(1) }} ms</td></tr>
              </tbody></table>
            </div>
          </div>
          <div class="pq-rt-card">
            <div class="pq-rt-card-header"><span class="pq-rt-card-title">质差目标</span></div>
            <div class="pq-rt-card-body pq-rt-table-body">
              <table class="pq-rt-table"><thead><tr><th style="width:40px;">序号</th><th>IP地址</th><th>总请求数</th><th>失败次数</th><th>平均时延</th></tr></thead>
              <tbody>
                <tr v-if="!data?.poor_destinations?.length"><td colspan="5" class="ou-empty">无数据</td></tr>
                <tr v-for="(d2, i) in data?.poor_destinations || []" :key="d2.ip"><td>{{ i+1 }}</td><td>{{ d2.ip }}</td><td>{{ d2.requests }}</td><td>{{ d2.failures }}</td><td>{{ d2.avg_latency_ms.toFixed(1) }} ms</td></tr>
              </tbody></table>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, nextTick } from 'vue'
import * as echarts from 'echarts'

const data = ref<any>(null)
const latencyChartRef = ref<HTMLElement|null>(null)
const ppsChartRef = ref<HTMLElement|null>(null)
const avgChartRef = ref<HTMLElement|null>(null)
const distChartRef = ref<HTMLElement|null>(null)
let charts: echarts.ECharts[] = []
let timer: ReturnType<typeof setInterval>|null = null

function lineOpt(times: string[], vals: number[], color: string, unit: string) {
  return { grid:{top:10,bottom:20,left:45,right:10}, xAxis:{type:'category',data:times,axisLabel:{fontSize:10,formatter:(v:string)=>v.slice(11,19)},axisLine:{lineStyle:{color:'#e4e7ed'}}}, yAxis:{type:'value',axisLabel:{fontSize:10},splitLine:{lineStyle:{color:'#f0f2f5'}}}, tooltip:{trigger:'axis'}, series:[{type:'line',data:vals,smooth:true,symbol:'none',lineStyle:{width:1.5,color},areaStyle:{color:new echarts.graphic.LinearGradient(0,0,0,1,[{offset:0,color:color+'33'},{offset:1,color:color+'05'}])}}] }
}

function render() {
  charts.forEach(c=>c.dispose()); charts=[]
  const d = data.value; if(!d) return
  const times = (d.samples||[]).map((s:any)=>s.ts)
  const init = (el:HTMLElement|null,opt:any) => { if(!el)return; const c=echarts.init(el);c.setOption(opt);charts.push(c) }
  init(latencyChartRef.value, lineOpt(times, (d.samples||[]).map((s:any)=>s.client_latency_ms), '#5470c6', 'ms'))
  init(ppsChartRef.value, lineOpt(times, (d.samples||[]).map((s:any)=>s.pps), '#fac858', 'pps'))
  init(avgChartRef.value, lineOpt(times, (d.samples||[]).map((s:any)=>s.avg_latency_ms), '#ee6666', 'ms'))
  if(distChartRef.value && d.latency_dist) {
    const dd = Object.entries(d.latency_dist).map(([name,value])=>({name,value}))
    const c = echarts.init(distChartRef.value)
    c.setOption({tooltip:{trigger:'item',formatter:'{b}: {c} ({d}%)'},series:[{type:'pie',radius:['35%','70%'],data:dd,label:{fontSize:10},itemStyle:{borderRadius:3}}]})
    charts.push(c)
  }
}

async function fetchData() {
  try { const r = await fetch('/traffic/pq-overview?seconds=300'); if(!r.ok)return; data.value = await r.json(); await nextTick(); render() } catch(e){}
}

onMounted(()=>{ fetchData(); timer=setInterval(fetchData,5000) })
onBeforeUnmount(()=>{ if(timer)clearInterval(timer); charts.forEach(c=>c.dispose()) })
</script>

<style scoped>
.nv-border-card { display:flex; flex-direction:column; height:100%; min-height:0; border:1px solid #e4e7ed; border-radius:4px; background:#fff; overflow:hidden; }
.nv-tabs-header { flex-shrink:0; padding:0 16px; border-bottom:1px solid #e4e7ed; background:#fafafa; }
.nv-tabs-nav { display:flex; gap:0; }
.nv-tab { position:relative; padding:12px 20px; border:none; background:transparent; font-size:14px; font-weight:600; color:#606266; cursor:pointer; white-space:nowrap; }
.nv-tab.active { color:#409eff; }
.nv-tab.active::after { content:''; position:absolute; bottom:0; left:20px; right:20px; height:2px; background:#409eff; border-radius:1px 1px 0 0; }
.nv-tabs-body { flex:1; min-height:0; overflow:auto; }
.pq-rt-layout { display:grid; grid-template-columns:1fr 1fr; gap:12px; padding:12px; align-content:start; }
.pq-rt-left, .pq-rt-right { display:flex; flex-direction:column; gap:12px; }
.pq-rt-card { border:1px solid #ebeef5; border-radius:4px; background:#fff; display:flex; flex-direction:column; }
.pq-rt-card-header { display:flex; align-items:center; justify-content:space-between; padding:10px 14px; border-bottom:1px solid #f0f2f5; }
.pq-rt-card-title { font-size:13px; font-weight:600; color:#303133; }
.pq-rt-card-badge { font-size:11px; color:#909399; }
.pq-rt-card-body { padding:10px 14px; flex:1; }
.pq-rt-chart { height:120px; border-radius:4px; }
.pq-rt-pie-body { display:flex; align-items:center; justify-content:center; min-height:160px; }
.pq-pie-container { width:100%; height:160px; }
.pq-rt-table-body { padding:0; }
.pq-rt-table { width:100%; border-collapse:collapse; font-size:12px; }
.pq-rt-table th { background:#fafbfc; border-bottom:1px solid #ebeef5; padding:6px 10px; text-align:left; font-weight:600; color:#606266; white-space:nowrap; }
.pq-rt-table td { border-bottom:1px solid #f0f2f5; padding:6px 10px; color:#303133; }
.ou-empty { text-align:center; color:#909399; padding:24px 10px !important; }
</style>
