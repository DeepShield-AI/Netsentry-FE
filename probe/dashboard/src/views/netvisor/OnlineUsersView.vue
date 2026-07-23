<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist">
        <button type="button" class="nv-tab" :class="{ active: activeTab === 'online-users' }" role="tab" @click="activeTab = 'online-users'">在线用户</button>
        <button type="button" class="nv-tab" :class="{ active: activeTab === 'traffic-stats' }" role="tab" @click="activeTab = 'traffic-stats'">流量统计</button>
      </div>
      <!-- 在线用户 tab 的工具栏 -->
      <div v-if="activeTab === 'online-users'" class="ou-toolbar">
        <div class="ou-toolbar-left">
          <label class="ou-filter-field">
            <span class="ou-filter-label">自动刷新</span>
            <el-select v-model="autoRefresh" size="default" style="width:120px" @change="onAutoRefreshChange">
              <el-option label="不刷新" :value="0" />
              <el-option label="10 秒" :value="10" />
              <el-option label="30 秒" :value="30" />
              <el-option label="60 秒" :value="60" />
            </el-select>
          </label>
          <label class="ou-filter-field">
            <span class="ou-filter-label">用户类型</span>
            <el-select v-model="userTypeFilter" size="default" style="width:120px" clearable>
              <el-option label="所有类型" value="" />
              <el-option label="内网用户" value="internal" />
              <el-option label="外网用户" value="external" />
            </el-select>
          </label>
          <label class="ou-filter-field">
            <span class="ou-filter-label">所有类型</span>
            <el-select v-model="allTypeFilter" size="default" style="width:120px" clearable>
              <el-option label="全部" value="" />
              <el-option label="有线" value="wired" />
              <el-option label="无线" value="wireless" />
            </el-select>
          </label>
          <label class="ou-filter-field">
            <span class="ou-filter-label">防护组</span>
            <el-select v-model="groupFilter" size="default" style="width:120px" clearable>
              <el-option label="全部" value="" />
              <el-option label="默认组" value="default" />
              <el-option label="VIP组" value="vip" />
            </el-select>
          </label>
          <el-input
            v-model="keyword"
            placeholder="关键字"
            size="default"
            clearable
            style="width:180px"
            @keyup.enter="doSearch"
          >
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
          <el-button type="primary" size="default" @click="doSearch">
            <el-icon><Search /></el-icon> 搜索
          </el-button>
        </div>
        <div class="ou-toolbar-right">
          <el-dropdown trigger="click" :hide-on-click="false" @visible-change="onColumnFilterVisibleChange">
            <el-button size="default" :type="columnFilterChanged ? 'primary' : 'default'" :icon="Grid">列展示</el-button>
            <template #dropdown>
              <el-dropdown-menu class="ou-column-filter-menu">
                <div class="ou-column-filter-title">显示列</div>
                <el-checkbox-group v-model="visibleColumns" class="ou-column-filter-group">
                  <el-checkbox v-for="col in columnOptions" :key="col.key" :label="col.key">{{ col.label }}</el-checkbox>
                </el-checkbox-group>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </div>
      <!-- 流量统计 tab 的工具栏 -->
      <div v-if="activeTab === 'traffic-stats'" class="ou-toolbar">
        <div class="ou-toolbar-left">
          <label class="ou-filter-field">
            <span class="ou-filter-label">源IP</span>
            <el-select v-model="tsIpFilter" size="default" style="width:160px" clearable filterable>
              <el-option label="任意IP" value="" />
              <el-option v-for="ip in uniqueIps" :key="ip" :label="ip" :value="ip" />
            </el-select>
          </label>
          <label class="ou-filter-field">
            <span class="ou-filter-label">时间范围</span>
            <el-date-picker
              v-model="tsTimeRange"
              type="datetimerange"
              size="default"
              style="width:360px"
              range-separator="至"
              start-placeholder="开始时间"
              end-placeholder="结束时间"
              value-format="YYYY-MM-DD HH:mm:ss"
            />
          </label>
          <el-button type="primary" size="default" @click="loadTrafficStats">
            <el-icon><Search /></el-icon> 搜索
          </el-button>
          <el-button size="default" @click="resetTsFilters">
            <el-icon><RefreshLeft /></el-icon> 重置
          </el-button>
        </div>
        <div class="ou-toolbar-right">
          <el-button-group size="default">
            <el-button :type="tsIpVersion === 'ipv4' ? 'primary' : 'default'" @click="tsIpVersion = 'ipv4'">IPv4</el-button>
            <el-button :type="tsIpVersion === 'ipv6' ? 'primary' : 'default'" @click="tsIpVersion = 'ipv6'">IPv6</el-button>
          </el-button-group>
        </div>
      </div>
    </div>

    <div class="nv-tabs-body">
      <!-- 在线用户 tab -->
      <div v-show="activeTab === 'online-users'" class="ou-table-wrap">
        <el-table
          :data="pagedUsers"
          size="small"
          stripe
          v-loading="loading"
          height="calc(100vh - 220px)"
          style="width:100%"
          @selection-change="onSelectionChange"
          :row-style="{ height: '44px' }"
          :cell-style="{ padding: '10px 0' }"
        >
          <el-table-column type="selection" width="40" fixed />
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ (currentPage - 1) * pageSize + $index + 1 }}</template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('ip')" prop="ip" label="IP" min-width="150" sortable>
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openIpProfile(row.ip)">{{ row.ip }}</el-button>
            </template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('mac')" prop="mac" label="MAC" min-width="140" sortable>
            <template #default="{ row }">{{ row.mac || '-' }}</template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('sessions')" prop="sessions" label="连接数" width="90" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.sessions) }}</template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('bpsIn')" label="流入bps" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBps(row.bpsIn) }}</template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('bpsOut')" label="流出bps" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBps(row.bpsOut) }}</template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('bytesIn')" label="流入流量" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytesIn) }}</template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('bytesOut')" label="流出流量" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytesOut) }}</template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('identity')" label="身份状态" width="90" align="center">
            <template #default><span class="ou-empty-text">-</span></template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('mobile')" label="移动终端" width="90" align="center">
            <template #default><span class="ou-empty-text">-</span></template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('share')" label="共享" width="70" align="center">
            <template #default><span class="ou-empty-text">-</span></template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('onlineDuration')" label="在线时长" width="120" sortable>
            <template #default="{ row }">{{ fmtDuration(row.onlineSeconds) }}</template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('link')" label="链路" width="80" align="center">
            <template #default><span class="ou-empty-text">-</span></template>
          </el-table-column>
          <el-table-column v-if="visibleColumns.includes('remark')" label="账号备注" min-width="120">
            <template #default><span class="ou-empty-text">-</span></template>
          </el-table-column>
        </el-table>

        <!-- 分页 -->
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

      <!-- 流量统计 tab -->
      <div v-show="activeTab === 'traffic-stats'" class="ou-table-wrap">
        <el-table
          :data="pagedTrafficStats"
          size="small"
          stripe
          v-loading="tsLoading"
          height="calc(100vh - 220px)"
          style="width:100%"
          :row-style="{ height: '44px' }"
          :cell-style="{ padding: '10px 0' }"
        >
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ (tsCurrentPage - 1) * tsPageSize + $index + 1 }}</template>
          </el-table-column>
          <el-table-column prop="ip" label="IP" min-width="150" sortable>
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openTrafficIpProfile(row.ip)">{{ row.ip }}</el-button>
            </template>
          </el-table-column>
          <el-table-column prop="sessions" label="连接数" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.sessions) }}</template>
          </el-table-column>
          <el-table-column prop="packets" label="数据包" width="110" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.packets) }}</template>
          </el-table-column>
          <el-table-column prop="bytesIn" label="流入流量" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytesIn) }}</template>
          </el-table-column>
          <el-table-column prop="bytesOut" label="流出流量" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtBytes(row.bytesOut) }}</template>
          </el-table-column>
          <el-table-column prop="bpsIn" label="流入bps" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtBps(row.bpsIn) }}</template>
          </el-table-column>
          <el-table-column prop="bpsOut" label="流出bps" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtBps(row.bpsOut) }}</template>
          </el-table-column>
          <el-table-column prop="onlineSeconds" label="在线时长" width="120" sortable>
            <template #default="{ row }">{{ fmtDuration(row.onlineSeconds) }}</template>
          </el-table-column>
          <el-table-column prop="first_seen" label="首次出现" width="180" sortable />
          <el-table-column prop="last_seen" label="最后出现" width="180" sortable />
          <el-table-column label="操作" width="80" align="center">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openTrafficIpProfile(row.ip)">详情</el-button>
            </template>
          </el-table-column>
        </el-table>

        <!-- 分页 -->
        <div class="ou-pagination">
          <el-pagination
            v-model:current-page="tsCurrentPage"
            v-model:page-size="tsPageSize"
            :page-sizes="[50, 100, 200, 500]"
            :total="filteredTrafficStats.length"
            layout="prev, pager, next, jumper, total, sizes"
            small
          />
        </div>
      </div>
    </div>
  </div>

  <!-- IP 画像弹窗 -->
  <IpProfileModal v-model="ipModalVisible" :ip="selectedIp" />
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { Search, Grid, RefreshLeft } from '@element-plus/icons-vue'
import { api } from '@/api/client'
import IpProfileModal from './IPProfileModal.vue'
import '@/views/netvisor/nv-shared.css'

interface OnlineUser {
  ip: string
  mac?: string
  hostname?: string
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

interface TrafficStat {
  ip: string
  hostname?: string
  sessions: number
  bytes: number
  packets: number
  bps: number
  first_seen: string
  last_seen: string
  onlineSeconds: number
}

const activeTab = ref('online-users')
const loading = ref(false)
const rawUsers = ref<OnlineUser[]>([])
const autoRefresh = ref(0)
const userTypeFilter = ref('')
const allTypeFilter = ref('')
const groupFilter = ref('')
const keyword = ref('')
const currentPage = ref(1)
const pageSize = ref(100)
const selectedRows = ref<OnlineUser[]>([])

// ── Column visibility ──
const columnOptions = [
  { key: 'ip', label: 'IP' },
  { key: 'mac', label: 'MAC' },
  { key: 'hostname', label: '主机名' },
  { key: 'sessions', label: '连接数' },
  { key: 'bpsIn', label: '流入bps' },
  { key: 'bpsOut', label: '流出bps' },
  { key: 'bytesIn', label: '流入流量' },
  { key: 'bytesOut', label: '流出流量' },
  { key: 'onlineDuration', label: '在线时长' },
]
const defaultColumns = ['ip', 'mac', 'hostname', 'sessions', 'bpsIn', 'bpsOut', 'bytesIn', 'bytesOut', 'onlineDuration']
const visibleColumns = ref<string[]>([...defaultColumns])
const columnFilterChanged = computed(() => {
  if (visibleColumns.value.length !== defaultColumns.length) return true
  return visibleColumns.value.some((k, i) => k !== defaultColumns[i])
})

function onColumnFilterVisibleChange(_visible: boolean) {
  // no-op
}

let refreshTimer: number | null = null

// ── IP Profile Modal ──
const ipModalVisible = ref(false)
const selectedIp = ref('')

function openIpProfile(ip: string) {
  selectedIp.value = ip
  ipModalVisible.value = true
}

function openTrafficIpProfile(ip: string) {
  selectedIp.value = ip
  ipModalVisible.value = true
}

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

// ── Traffic Stats ──
const tsLoading = ref(false)
const tsRawData = ref<TrafficStat[]>([])
const tsIpFilter = ref('')
const tsTimeRange = ref<[string, string] | null>(null)
const tsIpVersion = ref<'ipv4' | 'ipv6'>('ipv4')
const tsCurrentPage = ref(1)
const tsPageSize = ref(100)

const uniqueIps = computed(() => {
  return rawUsers.value.map((u) => u.ip).filter(Boolean)
})

const filteredTrafficStats = computed(() => {
  let rows = tsRawData.value
  if (tsIpFilter.value) {
    rows = rows.filter((r) => r.ip.includes(tsIpFilter.value))
  }
  if (tsIpVersion.value === 'ipv4') {
    rows = rows.filter((r) => !r.ip.includes(':'))
  } else {
    rows = rows.filter((r) => r.ip.includes(':'))
  }
  return rows
})

const pagedTrafficStats = computed(() => {
  const start = (tsCurrentPage.value - 1) * tsPageSize.value
  return filteredTrafficStats.value.slice(start, start + tsPageSize.value)
})

async function loadTrafficStats() {
  tsLoading.value = true
  try {
    const data = await api.trafficOnlineUsers().catch(() => [] as any[])
    const now = Date.now()
    tsRawData.value = (Array.isArray(data) ? data : []).map((u: any) => {
      const firstTs = new Date(u.first_seen).getTime()
      const lastTs = new Date(u.last_seen).getTime()
      const onlineSec = Math.max(1, Math.floor((lastTs - firstTs) / 1000))
      
      // 使用后端返回的 bytes_in 和 bytes_out（如果有的话）
      // 如果没有，则使用总流量的一半作为估算值
      const bytesIn = u.bytes_in ?? Math.round((u.bytes || 0) / 2)
      const bytesOut = u.bytes_out ?? Math.round((u.bytes || 0) / 2)
      
      // 计算 bpsIn 和 bpsOut
      const bpsIn = Math.round((bytesIn * 8) / onlineSec)
      const bpsOut = Math.round((bytesOut * 8) / onlineSec)
      
      return {
        ip: u.ip,
        hostname: u.hostname || '',
        sessions: u.sessions || 0,
        bytes: u.bytes || 0,
        bytesIn,
        bytesOut,
        bpsIn,
        bpsOut,
        packets: u.packets || 0,
        first_seen: u.first_seen || '',
        last_seen: u.last_seen || '',
        onlineSeconds: onlineSec,
      }
    }).sort((a, b) => b.bytes - a.bytes)
    tsCurrentPage.value = 1
  } finally {
    tsLoading.value = false
  }
}

function resetTsFilters() {
  tsIpFilter.value = ''
  tsTimeRange.value = null
  tsIpVersion.value = 'ipv4'
  loadTrafficStats()
}

// ── Formatters ──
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
      const onlineSec = Math.max(1, Math.floor((lastTs - firstTs) / 1000))
      
      // 使用后端返回的 bytes_in 和 bytes_out（如果有的话）
      // 如果没有，则使用总流量的一半作为估算值
      const bytesIn = u.bytes_in ?? Math.round((u.bytes || 0) / 2)
      const bytesOut = u.bytes_out ?? Math.round((u.bytes || 0) / 2)
      
      // 计算 bpsIn 和 bpsOut
      const bpsIn = Math.round((bytesIn * 8) / onlineSec)
      const bpsOut = Math.round((bytesOut * 8) / onlineSec)
      
      return {
        ip: u.ip,
        mac: u.mac || '',
        hostname: u.hostname || '',
        bytes: u.bytes || 0,
        packets: u.packets || 0,
        sessions: u.sessions || 0,
        first_seen: u.first_seen || '',
        last_seen: u.last_seen || '',
        bytesIn,
        bytesOut,
        bpsIn,
        bpsOut,
        onlineSeconds: onlineSec,
      }
    }).sort((a, b) => b.bytes - a.bytes)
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

onMounted(() => {
  loadUsers()
  loadTrafficStats()
})

onBeforeUnmount(() => {
  if (refreshTimer != null) window.clearInterval(refreshTimer)
})
</script>

<style scoped>
.ou-table-wrap {
  padding: 0 14px 14px;
}

/* Toolbar inside nv-tabs-header */
.ou-toolbar {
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
  font-size: 13px;
  color: #606266;
  white-space: nowrap;
}
.ou-empty-text {
  color: #c0c4cc;
}

/* Column filter dropdown */
.ou-column-filter-menu {
  padding: 12px 16px;
  min-width: 200px;
}
.ou-column-filter-title {
  font-size: 13px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 10px;
  padding-bottom: 8px;
  border-bottom: 1px solid #ebeef5;
}
.ou-column-filter-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.ou-column-filter-group :deep(.el-checkbox) {
  margin-right: 0;
}

/* Pagination */
.ou-pagination {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  padding: 10px 0;
  gap: 12px;
  background: #fff;
}
</style>
