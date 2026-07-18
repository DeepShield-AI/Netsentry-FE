<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav nv-tabs-nav-wrap" role="tablist" aria-label="DNS隧道">
        <button v-for="t in tabs" :key="t.key" type="button" class="nv-tab" :class="{ active: activeTab === t.key }" role="tab" :aria-selected="activeTab === t.key" @click="activeTab = t.key">{{ t.label }}</button>
      </div>
    </div>
    <div class="nv-tabs-body">

      <!-- 实时概况 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'realtime-overview' }">
        <div class="tid-page dt-ro-page">
          <div class="tdh-filters">
            <div class="tdh-filter-row">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="x.x.x.x" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">源端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="0 ~ 65535" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="x.x.x.x" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">目标端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="0 ~ 65535" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">传输协议</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">解析类型</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            </div>
            <div class="tdh-filter-row">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">疑似度</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">域名</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">MAC</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">用户名称</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
              <button type="button" class="ou-search-btn" disabled>搜索</button>
              <button type="button" class="secondary td-reset-btn" disabled>重置</button>
              <button type="button" class="link-btn tid-export-btn" style="margin-left:auto" disabled>⬇ 导出</button>
            </div>
          </div>
          <div class="dt-scroll">
            <section class="tid-chart-panel">
              <div class="tid-chart-head"><h3 class="tid-mini-title">访问趋势</h3><div class="tio-range-btns"><button type="button" class="tio-range-btn active" disabled>最近三天</button><button type="button" class="tio-range-btn" disabled>最近一月</button></div></div>
              <div class="dt-chart-wrap"><v-chart class="dt-trend-chart" :option="trendChartOption" autoresize /></div>
              <div class="dtt-chart-stats"><span class="dtt-stat"><i class="dtt-stat-badge max">MAX</i>最大值 <strong>{{ trendMax }}</strong></span><span class="dtt-stat"><i class="dtt-stat-badge min">MIN</i>最小值 <strong>{{ trendMin }}</strong></span><span class="dtt-stat"><i class="dtt-stat-badge avg">AVG</i>平均值 <strong>{{ trendAvg }}</strong></span></div>
            </section>
            <div class="tid-bottom-grid">
              <section v-for="tbl in roTables" :key="tbl.title" class="tid-mini-panel">
                <div class="tid-mini-head"><h3 class="tid-mini-title">{{ tbl.title }}</h3><button type="button" class="tid-expand-btn" disabled>⛶</button></div>
                <div class="ou-table-wrap tid-mini-table-wrap">
                  <table class="ou-table tid-mini-table">
                    <thead><tr><th class="col-idx">序号</th><th class="col-name">{{ tbl.title }}</th><th class="col-metric">次数</th><th class="col-type">类型</th></tr></thead>
                    <tbody>
                      <template v-if="tbl.rows.length">
                        <tr v-for="(r, i) in tbl.rows" :key="i"><td class="col-idx">{{ i + 1 }}</td><td class="col-name"><span class="tid-link dt-ellipsis">{{ r[0] }}</span></td><td class="col-metric ou-num">{{ r[1] }}</td><td class="col-type"><span class="dt-type-bar-wrap"><span class="dt-type-bar" :style="{ width: r[2] + '%' }"></span></span></td></tr>
                      </template>
                      <tr v-else><td colspan="4" class="ou-empty">无数据</td></tr>
                    </tbody>
                  </table>
                </div>
                <div class="ou-footer">
                  <div v-if="tbl.total" class="ou-pager"><button type="button" class="ou-page-btn" disabled>‹</button><button type="button" class="ou-page-btn active" disabled>1</button><button type="button" class="ou-page-btn" disabled>›</button></div>
                  <span>共 {{ tbl.total }} 条</span>
                </div>
              </section>
            </div>
          </div>
        </div>
      </div>

      <!-- 实时会话 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'realtime-sessions' }">
        <div class="tdh-filters">
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP</span><select class="ou-toolbar-select" disabled><option>任意IP</option></select><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="任意IP" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">源端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="80 / 8000-8080" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP</span><select class="ou-toolbar-select" disabled><option>任意IP</option></select><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="任意IP" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">目标端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="80 / 8000-8080" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">传输协议</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">解析类型</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
          </div>
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">疑似度</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">域名</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">MAC</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">用户名称</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
            <button type="button" class="ou-search-btn" disabled>搜索</button>
            <button type="button" class="secondary td-reset-btn" disabled>重置</button>
            <button type="button" class="link-btn tid-export-btn" disabled>⬇ 导出</button>
          </div>
        </div>
        <div class="ou-table-wrap">
          <table class="ou-table dt-rs-table">
            <thead><tr><th class="col-idx">序号</th><th class="col-time">时间</th><th class="col-mac">MAC</th><th class="col-user">用户名称</th><th class="col-endpoint">源IP</th><th class="col-endpoint">目标IP</th><th class="col-geo">地理位置</th><th class="col-proto">传输协议</th><th class="col-resolve">解析类型</th><th class="col-suspect">疑似度</th><th class="col-domain">域名</th></tr></thead>
            <tbody>
              <tr v-for="(r, i) in rsRows" :key="i"><td class="col-idx">{{ i + 1 }}</td><td class="col-time">{{ r.t }}</td><td class="col-mac">{{ r.mac }}</td><td class="col-user">—</td><td class="col-endpoint">{{ r.src }}</td><td class="col-endpoint">{{ r.dst }}</td><td class="col-geo">{{ r.geo }}</td><td class="col-proto">UDP</td><td class="col-resolve">TXT</td><td class="col-suspect"><span class="cbm-suspect-badge cbm-suspect-high">高</span></td><td class="col-domain"><span class="dt-ellipsis tid-link">{{ r.domain }}</span></td></tr>
            </tbody>
          </table>
        </div>
        <div class="ou-footer">
          <div class="ou-footer-left"><div class="ou-pager"><button type="button" class="ou-page-btn" disabled>‹</button><button type="button" class="ou-page-btn active" disabled>1</button><button type="button" class="ou-page-btn" disabled>2</button><button type="button" class="ou-page-btn" disabled>3</button><button type="button" class="ou-page-btn" disabled>4</button><button type="button" class="ou-page-btn" disabled>5</button><span class="ou-page-ellipsis">…</span><button type="button" class="ou-page-btn" disabled>16</button><button type="button" class="ou-page-btn" disabled>›</button></div></div>
          <div class="ou-footer-right"><label class="ou-page-goto">到第 <input type="text" class="ou-page-goto-input" value="1" disabled /> 页 <button type="button" class="ou-page-goto-btn" disabled>确定</button></label><span>共 1598 条</span><label class="ou-page-size"><select disabled><option>100 条/页</option></select></label></div>
        </div>
      </div>

      <!-- 历史会话 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'history-sessions' }">
        <div class="tdh-filters">
          <div class="tdh-filter-row">
            <label class="tdh-filter-field"><span class="ou-toolbar-label">域名</span><input class="ou-toolbar-input tdh-filter-input" v-model="histFilter.domain" type="text" placeholder="模糊搜索" @keyup.enter="loadHistorySessions" /></label>
            <label class="tdh-filter-field"><span class="ou-toolbar-label">每页</span><select class="ou-toolbar-select" v-model="histFilter.limit"><option value="50">50</option><option value="100">100</option><option value="200">200</option></select></label>
            <button type="button" class="ou-search-btn" @click="loadHistorySessions">搜索</button>
            <button type="button" class="secondary td-reset-btn" @click="histFilter.domain=''; histPage=0; loadHistorySessions()">重置</button>
          </div>
        </div>
        <div class="ou-table-wrap dt-hist-table-wrap">
          <table class="ou-table dt-hist-table">
            <thead><tr><th class="col-idx">序号</th><th class="col-time">请求时间</th><th class="col-endpoint">源IP</th><th class="col-endpoint">目标IP:端口</th><th class="col-resolve">查询类型</th><th class="col-domain">请求域名</th><th class="col-resolve">响应码</th><th class="col-domain">解析结果</th><th class="col-resolve">超时</th></tr></thead>
            <tbody>
              <template v-if="histRows.length">
                <tr v-for="(r, i) in histRows" :key="i">
                  <td class="col-idx">{{ histPage * Number(histFilter.limit) + i + 1 }}</td>
                  <td class="col-time">{{ r.time }}</td>
                  <td class="col-endpoint">{{ r.clientIp }}</td>
                  <td class="col-endpoint">{{ r.serverIp }}:{{ r.serverPort }}</td>
                  <td class="col-resolve">{{ r.queryType }}</td>
                  <td class="col-domain"><span class="dt-ellipsis tid-link">{{ r.domain }}</span></td>
                  <td class="col-resolve">{{ r.rcode }}</td>
                  <td class="col-domain"><span class="dt-ellipsis">{{ r.answers }}</span></td>
                  <td class="col-resolve">{{ r.timeout ? '是' : '' }}</td>
                </tr>
              </template>
              <tr v-else><td colspan="9" class="ou-empty">{{ histLoading ? '加载中...' : '无数据' }}</td></tr>
            </tbody>
          </table>
        </div>
        <div class="ou-footer">
          <div class="ou-footer-left"><div class="ou-pager">
            <button type="button" class="ou-page-btn" :disabled="histPage===0" @click="histPage--;loadHistorySessions()">‹</button>
            <span class="ou-page-info">第 {{ histPage + 1 }} 页</span>
            <button type="button" class="ou-page-btn" :disabled="(histPage+1)*Number(histFilter.limit) >= histTotal" @click="histPage++;loadHistorySessions()">›</button>
          </div></div>
          <div class="ou-footer-right"><span>共 {{ histTotal.toLocaleString() }} 条</span></div>
        </div>
      </div>

      <!-- 历史诊断 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'history-diagnosis' }">
        <div class="tid-page">
          <div class="tdh-filters">
            <div class="tdh-filter-row">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">MAC</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">源IP</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="任意IP" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">源端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="80 / 8000-8080" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">目标IP</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="任意IP" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">目标端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="80 / 8000-8080" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">传输协议</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
            </div>
            <div class="tdh-filter-row">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">疑似度</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">解析类型</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">账号备注</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">域名</span><input class="ou-toolbar-input tdh-filter-input" type="text" disabled /></label>
            </div>
            <div class="tdh-filter-row">
              <label class="tdh-filter-field tdh-filter-time"><span class="ou-toolbar-label">时间范围</span><input class="ou-toolbar-input tdh-time-range" type="text" value="2026-06-13 23:00:18 - 2026-06-13 23:15:18" disabled /></label>
              <button type="button" class="ou-search-btn" disabled>搜索</button>
              <button type="button" class="secondary td-reset-btn" disabled>重置</button>
            </div>
          </div>
          <div class="dt-scroll">
            <section class="tid-chart-panel">
              <div class="tid-chart-head"><div class="tid-legend"><span class="tid-legend-item"><i class="tid-legend-dot" style="background:#5470c6"></i>次数</span></div></div>
              <div class="dt-chart-wrap"><v-chart class="dt-trend-chart" :option="trendChartOption" autoresize /></div>
              <div class="dtt-chart-stats"><span class="dtt-stat"><i class="dtt-stat-badge max">MAX</i>最大值 <strong>{{ trendMax }}</strong></span><span class="dtt-stat"><i class="dtt-stat-badge min">MIN</i>最小值 <strong>{{ trendMin }}</strong></span><span class="dtt-stat"><i class="dtt-stat-badge avg">AVG</i>平均值 <strong>{{ trendAvg }}</strong></span></div>
            </section>
            <div class="tid-bottom-grid">
              <section v-for="title in ['源IP', '域名 / 目标IP', '域名', '用户账号']" :key="title" class="tid-mini-panel">
                <div class="tid-mini-head"><h3 class="tid-mini-title">{{ title }}</h3><button type="button" class="tid-expand-btn" disabled>⛶</button></div>
                <div class="ou-table-wrap tid-mini-table-wrap">
                  <table class="ou-table tid-mini-table">
                    <thead>
                      <tr v-if="title === '域名 / 目标IP'"><th class="col-name">域名</th><th class="col-ip">目标IP</th><th class="col-metric">次数</th><th class="col-type">类型</th></tr>
                      <tr v-else><th class="col-idx">序号</th><th class="col-name">{{ title }}</th><th class="col-metric">次数</th><th class="col-type">类型</th></tr>
                    </thead>
                    <tbody><tr><td colspan="4" class="ou-empty">无数据</td></tr></tbody>
                  </table>
                </div>
              </section>
            </div>
          </div>
        </div>
      </div>

      <!-- 白名单 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'whitelist' }">
        <div class="ou-toolbar" style="justify-content:space-between">
          <div style="display:flex;align-items:center;gap:8px 12px;flex-wrap:wrap">
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">类型</span><select class="ou-toolbar-select" disabled><option>任意</option></select></div>
            <div class="ou-toolbar-item"><input class="ou-toolbar-input" type="search" placeholder="关键字搜索" disabled /><button type="button" class="ou-search-btn" style="margin-left:6px" disabled>搜索</button></div>
            <button type="button" class="secondary td-reset-btn" disabled>重置</button>
          </div>
          <div style="display:flex;gap:12px">
            <button type="button" class="link-btn" disabled>+ 添加</button>
            <button type="button" class="link-btn" disabled>批量删除</button>
            <button type="button" class="link-btn" disabled>清空</button>
            <button type="button" class="link-btn" disabled>导入</button>
            <button type="button" class="link-btn" disabled>导出</button>
          </div>
        </div>
        <div class="ou-table-wrap">
          <table class="ou-table">
            <thead><tr><th class="col-check" style="width:40px"><input type="checkbox" disabled /></th><th class="col-idx">序号</th><th>白名单对象</th><th class="col-actions" style="width:120px">操作</th></tr></thead>
            <tbody><tr><td colspan="4" class="ou-empty">无数据</td></tr></tbody>
          </table>
        </div>
        <div class="ou-footer">
          <div class="ou-footer-left"><div class="ou-pager"><button type="button" class="ou-page-btn" disabled>‹</button><button type="button" class="ou-page-btn active" disabled>1</button><button type="button" class="ou-page-btn" disabled>›</button></div></div>
          <div class="ou-footer-right"><label class="ou-page-goto">到第 <input type="text" class="ou-page-goto-input" value="1" disabled /> 页 <button type="button" class="ou-page-goto-btn" disabled>确定</button></label><span>共 0 条</span><label class="ou-page-size"><select disabled><option>100 条/页</option></select></label></div>
        </div>
      </div>

    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import VChart from 'vue-echarts'
import { use } from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'
import { LineChart } from 'echarts/charts'
import { GridComponent, TooltipComponent, LegendComponent } from 'echarts/components'
import '../netvisor/nv-shared.css'

use([CanvasRenderer, LineChart, GridComponent, TooltipComponent, LegendComponent])

const activeTab = ref('realtime-overview')
const tabs = [
  { key: 'realtime-overview', label: '实时概况' },
  { key: 'realtime-sessions', label: '实时会话' },
  { key: 'history-sessions', label: '历史会话' },
  { key: 'history-diagnosis', label: '历史诊断' },
  { key: 'whitelist', label: '白名单' },
]

const roTables = ref([
  { title: '源IP', total: 0, rows: [] as any[][] },
  { title: '目标IP', total: 0, rows: [] as any[][] },
  { title: '域名', total: 0, rows: [] as any[][] },
  { title: '用户账号', total: 0, rows: [] as any[][] },
])

const rsRows = ref<{t:string;mac:string;src:string;dst:string;geo:string;domain:string}[]>([])

const trendData = ref<{time:string;count:number}[]>([])
const trendMax = computed(() => trendData.value.length ? Math.max(...trendData.value.map(b => b.count)) : 0)
const trendMin = computed(() => trendData.value.length ? Math.min(...trendData.value.map(b => b.count)) : 0)
const trendAvg = computed(() => {
  if (!trendData.value.length) return 0
  return Math.round(trendData.value.reduce((s, b) => s + b.count, 0) / trendData.value.length)
})

const trendChartOption = computed(() => {
  const times = trendData.value.map(b => b.time)
  const counts = trendData.value.map(b => b.count)
  return {
    tooltip: { trigger: 'axis', backgroundColor: 'rgba(255,255,255,0.95)', borderColor: '#e4e7ed', borderWidth: 1, textStyle: { color: '#303133', fontSize: 12 } },
    grid: { left: 50, right: 20, top: 20, bottom: 30 },
    xAxis: { type: 'category', data: times, axisLine: { lineStyle: { color: '#c8ccd0' } }, axisLabel: { fontSize: 11 } },
    yAxis: { type: 'value', name: '#Session', nameTextStyle: { fontSize: 11, color: '#909399' }, axisLine: { show: false }, splitLine: { lineStyle: { color: '#f0f2f5', type: 'dashed' } } },
    series: [{
      name: 'DNS会话数', type: 'line', smooth: true, data: counts,
      lineStyle: { color: '#5470c6', width: 2 },
      areaStyle: { color: { type: 'linear', x: 0, y: 0, x2: 0, y2: 1, colorStops: [{ offset: 0, color: 'rgba(84,112,198,0.25)' }, { offset: 1, color: 'rgba(84,112,198,0.02)' }] } },
      symbol: 'circle', symbolSize: 4, itemStyle: { color: '#5470c6' },
    }],
  }
})

async function loadDnsTunnel() {
  try {
    const data = await fetch('/sec2/dns-tunnel').then(r => r.json())
    if (data.trend && data.trend.length) {
      trendData.value = data.trend
    }
    if (data.top_src_ips && data.top_src_ips.length) {
      const maxCnt = data.top_src_ips[0].count || 1
      roTables.value[0] = { title: '源IP', total: data.top_src_ips.length, rows: data.top_src_ips.slice(0, 8).map((i: any) => [i.ip, i.count, Math.round(i.count / maxCnt * 100)]) }
    }
    if (data.top_dst_ips && data.top_dst_ips.length) {
      const maxCnt = data.top_dst_ips[0].count || 1
      roTables.value[1] = { title: '目标IP', total: data.top_dst_ips.length, rows: data.top_dst_ips.slice(0, 8).map((i: any) => [i.ip, i.count, Math.round(i.count / maxCnt * 100)]) }
    }
    if (data.top_domains && data.top_domains.length) {
      const maxCnt = data.top_domains[0].count || 1
      roTables.value[2] = { title: '域名', total: data.top_domains.length, rows: data.top_domains.slice(0, 8).map((i: any) => [i.domain, i.count, Math.round(i.count / maxCnt * 100)]) }
    }
    if (data.overview) {
      // overview stats available for future use
    }
    if (data.sessions && data.sessions.length) {
      rsRows.value = data.sessions.slice(0, 20).map((s: any) => ({
        t: s.time, mac: '-', src: s.client_ip, dst: s.server_ip + ':' + s.server_port,
        geo: s.direction || '-', domain: s.domain,
      }))
    }
  } catch { /* silent */ }
}

// ── History sessions (历史会话) ──
const histFilter = ref({ domain: '', limit: '100' })
const histPage = ref(0)
const histTotal = ref(0)
const histLoading = ref(false)
const histRows = ref<{time:string;clientIp:string;serverIp:string;serverPort:number;queryType:string;domain:string;rcode:string;answers:string;timeout:boolean}[]>([])

async function loadHistorySessions() {
  histLoading.value = true
  try {
    const params = new URLSearchParams({ limit: histFilter.value.limit, offset: String(histPage.value * Number(histFilter.value.limit)) })
    if (histFilter.value.domain) params.set('q', histFilter.value.domain)
    const data = await fetch('/history/dns_transactions?' + params).then(r => r.json())
    histTotal.value = data.total || 0
    histRows.value = (data.items || []).map((i: any) => ({
      time: i.query_ts ? new Date(i.query_ts).toLocaleString('zh-CN', { hour12: false }) : '-',
      clientIp: i.client_ip,
      serverIp: i.server_ip,
      serverPort: i.server_port,
      queryType: i.query_type || '-',
      domain: i.domain || '-',
      rcode: i.rcode_text || '-',
      answers: (i.response_ips || []).join(', ') || '-',
      timeout: !!i.timeout,
    }))
  } catch { histRows.value = [] }
  histLoading.value = false
}

onMounted(() => { loadDnsTunnel(); loadHistorySessions() })
</script>

<style scoped>
.dt-scroll { flex:1; min-height:0; overflow:auto; display:flex; flex-direction:column; gap:12px; padding:12px; }
.dt-ellipsis { display:inline-block; max-width:100%; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; vertical-align:bottom; }
.dt-type-bar-wrap { display:inline-block; width:80px; height:6px; background:#f0f2f5; border-radius:3px; overflow:hidden; vertical-align:middle; }
.dt-type-bar { display:block; height:100%; background:linear-gradient(90deg,#5470c6,#409eff); }
.dt-rs-table th, .dt-rs-table td { font-size:12px; }
.dt-chart-wrap { position:relative; width:100%; height:210px; padding:8px 12px; box-sizing:border-box; }
.dt-trend-chart { position:absolute; inset:0; width:100%; height:100%; }
.dt-hist-table-wrap { flex:1; min-height:0; overflow:auto; max-height:calc(100vh - 280px); }
.dt-hist-table th, .dt-hist-table td { font-size:12px; white-space:nowrap; }
.ou-page-info { font-size:12px; color:#606266; padding:0 8px; }
</style>
