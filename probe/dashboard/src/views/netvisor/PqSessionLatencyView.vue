<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist" aria-label="会话时延">
        <button type="button" class="nv-tab active" role="tab" aria-selected="true">会话时延</button>
      </div>
    </div>
    <div class="nv-tabs-body">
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
          <label class="tdh-filter-field"><span class="ou-toolbar-label">域名</span><select class="ou-toolbar-select" disabled><option>任意</option></select><input class="ou-toolbar-input tdh-filter-input" disabled /></label>
          <label class="tdh-filter-field"><span class="ou-toolbar-label">应用协议</span><select class="ou-toolbar-select" disabled><option>应用协议</option></select></label>
          <label class="tdh-filter-field"><span class="ou-toolbar-label">客户时延&gt;=</span><input class="ou-toolbar-input tdh-filter-input pq-unit-input" disabled /><span class="pq-unit">ms</span></label>
          <label class="tdh-filter-field"><span class="ou-toolbar-label">服务时延&gt;=</span><input class="ou-toolbar-input tdh-filter-input pq-unit-input" disabled /><span class="pq-unit">ms</span></label>
          <label class="tdh-filter-field"><span class="ou-toolbar-label">应用时延&gt;=</span><input class="ou-toolbar-input tdh-filter-input pq-unit-input" disabled /><span class="pq-unit">ms</span></label>
        </div>
        <div class="tdh-filter-row">
          <label class="tdh-filter-field"><span class="ou-toolbar-label">传输协议</span><select class="ou-toolbar-select" disabled><option>任意</option></select></label>
          <label class="tdh-filter-field"><span class="ou-toolbar-label">连接类型</span><select class="ou-toolbar-select" disabled><option>所有</option></select></label>
          <label class="tdh-filter-field"><span class="ou-toolbar-label">条件关系</span><select class="ou-toolbar-select" disabled><option>与</option><option>或</option></select></label>
          <label class="tdh-filter-field tdh-filter-time"><span class="ou-toolbar-label">时间范围</span><input class="ou-toolbar-input tdh-time-range" value="2026-06-15 10:33:30 - 2026-06-15 10:48:30" disabled /></label>
          <button class="ou-search-btn" disabled>搜索</button>
          <button class="secondary td-reset-btn" disabled>重置</button>
          <button class="secondary" disabled>更多条件 ▾</button>
        </div>
      </div>

      <div class="td-toolbar-actions pqsl-toolbar">
        <button class="td-icon-btn" disabled title="播放">▶</button>
        <button class="td-icon-btn" disabled title="导出">⬇</button>
        <button class="td-icon-btn" disabled title="刷新">↻</button>
        <button class="td-icon-btn" disabled title="列设置">☰</button>
      </div>

      <div class="ou-table-wrap">
        <table class="ou-table pqsl-table">
          <thead><tr><th class="col-check"><input type="checkbox" disabled /></th><th>请求时间</th><th>源IP</th><th>目标IP</th><th>传输协议</th><th>应用协议</th><th>请求域名</th><th>客户时延</th><th>服务时延</th><th>总时延</th></tr></thead>
          <tbody>
            <tr v-if="!rows.length"><td colspan="10" class="ou-empty">无数据</td></tr>
            <tr v-for="(r,i) in rows" :key="i">
              <td><input type="checkbox" disabled /></td><td>{{ r.t }}</td><td>{{ r.src }}</td><td>{{ r.dst }}</td><td>{{ r.proto }}</td><td>{{ r.app }}</td><td><span class="dt-ellipsis">{{ r.domain }}</span></td><td>{{ r.clientMs }} ms</td><td>{{ r.serverMs }} ms</td><td>{{ r.totalMs }} ms</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="ou-footer">
        <div class="ou-footer-left"><div class="ou-pager"><button class="ou-page-btn active" disabled>1</button></div></div>
        <div class="ou-footer-right"><span>共 {{ rows.length }} 条</span></div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import './nv-shared.css'

const rows = ref<any[]>([])
let timer: ReturnType<typeof setInterval>|null = null

async function fetchData() {
  try {
    const r = await fetch('/traffic/pq-sessions?limit=100')
    if (!r.ok) return
    const d: any[] = await r.json()
    rows.value = d.map((s: any) => ({
      t: s.timestamp?.slice(0, 19)?.replace('T', ' ') || '',
      mac: '—', vendor: '—',
      src: `${s.src_ip}:${s.src_port || 0}`,
      dst: `${s.dst_ip}:${s.dst_port || 0}`,
      proto: s.protocol || 'TCP',
      app: s.app || s.protocol || '—',
      clientMs: (s.client_ms || 0).toFixed(1),
      serverMs: (s.server_ms || 0).toFixed(1),
      totalMs: (s.total_ms || 0).toFixed(1),
      domain: s.domain || '—',
    }))
  } catch(e) {}
}

onMounted(() => { fetchData(); timer = setInterval(fetchData, 5000) })
onBeforeUnmount(() => { if (timer) clearInterval(timer) })
</script>

<style scoped>
.pqsl-toolbar { display:flex; gap:6px; padding:6px 12px; border-bottom:1px solid #ebeef5; background:#fafbfc; justify-content:flex-end; }
.pqsl-table th, .pqsl-table td { font-size:12px; padding:6px 8px; }
.pqsl-table { min-width:1400px; }
.pq-unit { font-size:12px; color:#909399; margin-left:-4px; }
.pq-unit-input { width:80px; }
.dt-ellipsis { display:inline-block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; vertical-align:bottom; max-width:120px; }
</style>
