<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav nv-tabs-nav-wrap" role="tablist" aria-label="遥测服务">
        <button type="button" class="nv-tab" :class="{ active: tab === 'service-list' }" role="tab" @click="tab = 'service-list'">服务列表</button>
        <button type="button" class="nv-tab" :class="{ active: tab === 'service-map' }" role="tab" @click="tab = 'service-map'">服务映射</button>
        <button type="button" class="nv-tab" :class="{ active: tab === 'online-users' }" role="tab" @click="tab = 'online-users'">在线用户</button>
        <button type="button" class="nv-tab" :class="{ active: tab === 'service-log' }" role="tab" @click="tab = 'service-log'">服务日志</button>
      </div>
    </div>
    <div class="nv-tabs-body">
      <div class="om-oms-page">
        <!-- 服务列表 -->
        <div class="om-oms-panel" :class="{ active: tab === 'service-list' }" role="tabpanel">
          <div class="ou-toolbar om-oms-toolbar"><div class="om-oms-toolbar-left"><label class="tdh-filter-field dba-refresh-field"><span class="ou-toolbar-label">自动刷新</span><select class="ou-toolbar-select" disabled><option selected>10 秒</option></select></label><input class="ou-toolbar-input" type="search" placeholder="关键字搜索" disabled /><button type="button" class="ou-search-btn" disabled title="暂未开放">搜索</button></div><div class="om-oms-toolbar-right"><button type="button" class="link-btn" disabled title="暂未开放">⏸ 禁用</button><button type="button" class="link-btn" disabled title="暂未开放">▶ 启用</button><button type="button" class="link-btn" disabled title="暂未开放">删除</button><button type="button" class="link-btn" disabled title="暂未开放">+ 添加</button><button type="button" class="link-btn" disabled title="暂未开放" aria-label="筛选">☰</button></div></div>
          <div class="ou-table-wrap"><table class="ou-table"><thead><tr><th class="col-check"><input type="checkbox" disabled aria-label="全选" /></th><th class="col-idx">序号</th><th class="col-name">名称</th><th class="col-gw">服务网关</th><th class="col-dns">DNS</th><th class="col-mtu">MTU</th><th class="col-group">用户组</th><th class="col-auth">认证方式</th><th class="col-radius">RADIUS</th><th class="col-online">在线用户</th><th class="col-rate">流入速率</th><th class="col-rate">流出速率</th><th class="col-lines">可访问线路</th><th class="col-actions">操作</th></tr></thead><tbody><tr><td colspan="14" class="ou-empty">无数据</td></tr></tbody></table></div>
          <div class="ou-footer ou-footer-td om-footer"><div class="ou-footer-left"><div class="ou-pager ou-pager-static"><button type="button" class="ou-page-btn" disabled>‹</button><button type="button" class="ou-page-btn" disabled>›</button></div></div><div class="ou-footer-right"><label class="ou-page-goto">到第 <input type="text" class="ou-page-goto-input" value="1" disabled /> 页 <button type="button" class="ou-page-goto-btn" disabled>确定</button></label><span>共 0 条</span><label class="ou-page-size"><select disabled><option selected>100 条/页</option></select></label></div></div>
        </div>
        <!-- 服务映射 -->
        <div class="om-oms-panel" :class="{ active: tab === 'service-map' }" role="tabpanel">
          <div class="om-oms-map-card"><div class="ou-table-wrap"><table class="ou-table om-oms-map-table"><thead><tr><th class="col-line">映射线路</th><th class="col-port">映射端口</th><th class="col-svc">iWAN服务</th><th class="col-count">访问次数</th><th class="col-actions">操作</th></tr></thead><tbody><tr><td><select class="ou-toolbar-select" disabled><option selected>请选择</option></select></td><td><input class="ou-toolbar-input" type="text" value="8000" disabled /></td><td><select class="ou-toolbar-select" disabled><option selected>请选择</option></select></td><td>—</td><td class="col-actions"><button type="button" class="link-btn" disabled title="暂未开放">添加</button></td></tr></tbody></table></div></div>
        </div>
        <!-- 在线用户 -->
        <div class="om-oms-panel" :class="{ active: tab === 'online-users' }" role="tabpanel">
          <div class="ou-toolbar ou-toolbar-v2">
            <div class="ou-toolbar-left">
              <label class="ou-filter-field">
                <span class="ou-filter-label">自动刷新</span>
                <el-select v-model="autoRefresh" size="small" style="width:110px" @change="onAutoRefreshChange">
                  <el-option label="不刷新" :value="0" />
                  <el-option label="10 秒" :value="10" />
                  <el-option label="30 秒" :value="30" />
                  <el-option label="60 秒" :value="60" />
                </el-select>
              </label>
              <label class="ou-filter-field">
                <span class="ou-filter-label">用户类型</span>
                <el-select v-model="userTypeFilter" size="small" style="width:110px" clearable>
                  <el-option label="所有类型" value="" />
                  <el-option label="内网" value="internal" />
                  <el-option label="外网" value="external" />
                </el-select>
              </label>
              <label class="ou-filter-field">
                <span class="ou-filter-label">所有类型</span>
                <el-select v-model="allTypeFilter" size="small" style="width:110px" clearable>
                  <el-option label="全部" value="" />
                </el-select>
              </label>
              <label class="ou-filter-field">
                <span class="ou-filter-label">防护组</span>
                <el-select v-model="groupFilter" size="small" style="width:110px" clearable>
                  <el-option label="全部" value="" />
                </el-select>
              </label>
              <el-input
                v-model="keyword"
                placeholder="关键字"
                size="small"
                clearable
                style="width:160px"
                @keyup.enter="doSearch"
              >
                <template #prefix><el-icon><Search /></el-icon></template>
              </el-input>
              <el-button type="primary" size="small" @click="doSearch">
                <el-icon><Search /></el-icon> 搜索
              </el-button>
            </div>
            <div class="ou-toolbar-right">
              <el-button size="small" :icon="MoreFilled">更多条件</el-button>
              <el-button size="small" :icon="DataAnalysis">IP统计</el-button>
              <el-button size="small" :icon="Document">查看日志</el-button>
              <el-button-group size="small">
                <el-button :type="viewMode === 'list' ? 'primary' : 'default'" :icon="List" @click="viewMode = 'list'" />
                <el-button :type="viewMode === 'arch' ? 'primary' : 'default'" :icon="Grid" @click="viewMode = 'arch'" />
              </el-button-group>
            </div>
          </div>

          <el-table
            :data="pagedUsers"
            size="small"
            stripe
            v-loading="loading"
            height="calc(100vh - 320px)"
            style="width:100%"
            @selection-change="onSelectionChange"
          >
            <el-table-column type="selection" width="40" fixed />
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ (currentPage - 1) * pageSize + $index + 1 }}</template>
            </el-table-column>
            <el-table-column prop="ip" label="IP" min-width="150" sortable>
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="openIpProfile(row.ip)">{{ row.ip }}</el-button>
              </template>
            </el-table-column>
            <el-table-column prop="mac" label="MAC" min-width="140" sortable>
              <template #default="{ row }">{{ row.mac || '-' }}</template>
            </el-table-column>
            <el-table-column prop="sessions" label="连接数" width="90" align="right" sortable>
              <template #default="{ row }">{{ fmtNum(row.sessions) }}</template>
            </el-table-column>
            <el-table-column label="流入bps" width="110" align="right" sortable>
              <template #default="{ row }">{{ fmtBps(row.bpsIn) }}</template>
            </el-table-column>
            <el-table-column label="流出bps" width="110" align="right" sortable>
              <template #default="{ row }">{{ fmtBps(row.bpsOut) }}</template>
            </el-table-column>
            <el-table-column label="流入流量" width="110" align="right" sortable>
              <template #default="{ row }">{{ fmtBytes(row.bytesIn) }}</template>
            </el-table-column>
            <el-table-column label="流出流量" width="110" align="right" sortable>
              <template #default="{ row }">{{ fmtBytes(row.bytesOut) }}</template>
            </el-table-column>
            <el-table-column label="身份状态" width="90" align="center">
              <template #default><span class="ou-empty-text">-</span></template>
            </el-table-column>
            <el-table-column label="移动终端" width="90" align="center">
              <template #default><span class="ou-empty-text">-</span></template>
            </el-table-column>
            <el-table-column label="共享" width="70" align="center">
              <template #default><span class="ou-empty-text">-</span></template>
            </el-table-column>
            <el-table-column label="在线时长" width="120" sortable>
              <template #default="{ row }">{{ fmtDuration(row.onlineSeconds) }}</template>
            </el-table-column>
            <el-table-column label="链路" width="80" align="center">
              <template #default><span class="ou-empty-text">-</span></template>
            </el-table-column>
            <el-table-column label="账号备注" min-width="120">
              <template #default><span class="ou-empty-text">-</span></template>
            </el-table-column>
          </el-table>

          <div class="ou-pagination">
            <el-pagination
              v-model:current-page="currentPage"
              v-model:page-size="pageSize"
              :page-sizes="[50, 100, 200, 500]"
              :total="filteredUsers.length"
              layout="prev, pager, next, jumper, total, sizes"
              small
            />
          </div>
        </div>
        <!-- 服务日志 -->
        <div class="om-oms-panel" :class="{ active: tab === 'service-log' }" role="tabpanel">
          <div class="ou-toolbar om-oms-toolbar"><input class="ou-toolbar-input" type="search" placeholder="关键字搜索" disabled /><button type="button" class="ou-search-btn" disabled title="暂未开放">搜索</button></div>
          <div class="ou-table-wrap"><table class="ou-table"><thead><tr><th class="col-idx">序号</th><th class="col-time">时间</th><th class="col-account">账号</th><th class="col-content">内容</th></tr></thead><tbody><tr><td colspan="4" class="ou-empty">无数据</td></tr></tbody></table></div>
          <div class="ou-footer ou-footer-td om-footer"><div class="ou-footer-left"><div class="ou-pager ou-pager-static"><button type="button" class="ou-page-btn" disabled>‹</button><button type="button" class="ou-page-btn" disabled>›</button></div></div><div class="ou-footer-right"><label class="ou-page-goto">到第 <input type="text" class="ou-page-goto-input" value="1" disabled /> 页 <button type="button" class="ou-page-goto-btn" disabled>确定</button></label><span>共 0 条</span><label class="ou-page-size"><select disabled><option selected>100 条/页</option></select></label></div></div>
        </div>
      </div>
    </div>
  </div>

  <!-- IP 画像弹窗 -->
  <IpProfileModal v-model="ipModalVisible" :ip="selectedIp" />
</template>

<script setup lang="ts">
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { Search, MoreFilled, DataAnalysis, Document, List, Grid } from '@element-plus/icons-vue'
import { api } from '@/api/client'
import IpProfileModal from './IPProfileModal.vue'
import '@/views/netvisor/nv-shared.css'

const tab = ref('service-list')

// ── Online Users ──
interface OnlineUser {
  ip: string
  mac?: string
  bytes: number
  packets: number
  sessions: number
  first_seen: string
  last_seen: string
  bpsIn: number
  bpsOut: number
  bytesIn: number
  bytesOut: number
  onlineSeconds: number
}

const loading = ref(false)
const rawUsers = ref<OnlineUser[]>([])
const autoRefresh = ref(0)
const userTypeFilter = ref('')
const allTypeFilter = ref('')
const groupFilter = ref('')
const keyword = ref('')
const viewMode = ref<'list' | 'arch'>('list')
const currentPage = ref(1)
const pageSize = ref(100)
const selectedRows = ref<OnlineUser[]>([])

let refreshTimer: number | null = null

const filteredUsers = computed(() => {
  let rows = rawUsers.value
  const kw = keyword.value.trim().toLowerCase()
  if (kw) {
    rows = rows.filter((r) => r.ip.toLowerCase().includes(kw) || (r.mac || '').toLowerCase().includes(kw))
  }
  return rows
})

const pagedUsers = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredUsers.value.slice(start, start + pageSize.value)
})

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

function fmtDuration(sec: number): string {
  if (sec <= 0) return '-'
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
  return `${m}:${String(s).padStart(2, '0')}`
}

async function loadUsers() {
  loading.value = true
  try {
    const data = await api.trafficOnlineUsers().catch(() => [] as any[])
    const now = Date.now()
    rawUsers.value = (Array.isArray(data) ? data : []).map((u: any) => {
      const firstTs = new Date(u.first_seen).getTime()
      const lastTs = new Date(u.last_seen).getTime()
      const onlineSec = Math.max(1, Math.floor((now - firstTs) / 1000))
      const totalBps = Math.round((u.bytes * 8) / onlineSec)
      return {
        ...u,
        bpsIn: Math.round(totalBps * 0.6),
        bpsOut: Math.round(totalBps * 0.4),
        bytesIn: Math.round(u.bytes * 0.6),
        bytesOut: Math.round(u.bytes * 0.4),
        onlineSeconds: onlineSec,
      }
    })
  } finally {
    loading.value = false
  }
}

function doSearch() {
  currentPage.value = 1
}

function onAutoRefreshChange(val: number) {
  if (refreshTimer != null) {
    window.clearInterval(refreshTimer)
    refreshTimer = null
  }
  if (val > 0) {
    refreshTimer = window.setInterval(() => loadUsers(), val * 1000)
  }
}

function onSelectionChange(rows: OnlineUser[]) {
  selectedRows.value = rows
}

// ── IP Profile Modal ──
const ipModalVisible = ref(false)
const selectedIp = ref('')

function openIpProfile(ip: string) {
  selectedIp.value = ip
  ipModalVisible.value = true
}

watch(() => tab.value, (v) => {
  if (v === 'online-users') {
    loadUsers()
  }
})

onBeforeUnmount(() => {
  if (refreshTimer != null) window.clearInterval(refreshTimer)
})
</script>

<style scoped>
.om-oms-page { display:flex; flex-direction:column; height:100%; }
.om-oms-panel { display:none; flex-direction:column; flex:1; min-height:0; }
.om-oms-panel.active { display:flex; }
.om-oms-toolbar { display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:8px; }
.om-oms-toolbar-left, .om-oms-toolbar-right { display:flex; align-items:center; gap:8px; flex-wrap:wrap; }
.om-oms-map-card { padding:15px; }
.om-th-info { color:#909399; cursor:help; }

/* Online Users Toolbar */
.ou-toolbar-v2 {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 10px 14px;
  background: #fff;
  border-bottom: 1px solid #e4e7ed;
}
.ou-toolbar-left, .ou-toolbar-right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.ou-filter-field {
  display: flex;
  align-items: center;
  gap: 6px;
}
.ou-filter-label {
  font-size: 12px;
  color: #606266;
  white-space: nowrap;
}
.ou-empty-text {
  color: #c0c4cc;
}
.ou-pagination {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  padding: 10px 0;
  gap: 12px;
}
</style>
