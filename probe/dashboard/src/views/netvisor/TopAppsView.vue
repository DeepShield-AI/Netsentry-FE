<template>
  <div class="nv-border-card">
    <!-- Tabs header -->
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist" aria-label="Top应用">
        <button type="button" class="nv-tab" :class="{ active: activeTab === 'top' }" role="tab" @click="activeTab = 'top'">Top应用</button>
        <button type="button" class="nv-tab" :class="{ active: activeTab === 'stats' }" role="tab" @click="activeTab = 'stats'">协议统计</button>
      </div>
    </div>

    <div class="nv-tabs-body">
      <!-- Tab 1: Top应用 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'top' }">
        <!-- 工具栏 -->
        <div class="ou-toolbar">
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
              <span class="ou-filter-label">网络组段</span>
              <el-select v-model="networkGroup" size="default" style="width:120px" clearable>
                <el-option label="所有组段" value="" />
                <el-option label="内网" value="internal" />
                <el-option label="外网" value="external" />
              </el-select>
            </label>
            <label class="ou-filter-field">
              <span class="ou-filter-label">协议类型</span>
              <el-select v-model="protocolType" size="default" style="width:120px" clearable>
                <el-option label="全部" value="" />
                <el-option label="TCP" value="TCP" />
                <el-option label="UDP" value="UDP" />
              </el-select>
            </label>
            <label class="ou-filter-field">
              <el-checkbox v-model="reverseFilter">反向筛选</el-checkbox>
            </label>
            <label class="ou-filter-field">
              <span class="ou-filter-label">应用</span>
              <el-select v-model="appFilter" size="default" style="width:140px" clearable filterable>
                <el-option label="任意协议" value="" />
                <el-option v-for="a in uniqueApps" :key="a" :label="a" :value="a" />
              </el-select>
            </label>
            <el-input
              v-model="keyword"
              placeholder="关键字搜索"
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
            <el-button-group size="default">
              <el-button :type="ipVersion === 'ipv4' ? 'primary' : 'default'" @click="ipVersion = 'ipv4'">IPv4</el-button>
              <el-button :type="ipVersion === 'ipv6' ? 'primary' : 'default'" @click="ipVersion = 'ipv6'">IPv6</el-button>
            </el-button-group>
          </div>
        </div>

        <!-- 表格 -->
        <div class="ou-table-wrap">
          <el-table
            :data="pagedApps"
            size="small"
            stripe
            v-loading="loading"
            height="calc(100vh - 280px)"
            style="width:100%"
            :row-style="{ height: '44px' }"
            :cell-style="{ padding: '10px 0' }"
          >
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ (currentPage - 1) * pageSize + $index + 1 }}</template>
            </el-table-column>
            <el-table-column prop="name" label="协议名称" min-width="160">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="openProtocolDetail(row)">{{ row.name }}</el-button>
              </template>
            </el-table-column>
            <el-table-column prop="sessions" label="连接数" width="110" align="right" sortable>
              <template #default="{ row }">{{ fmtNum(row.sessions) }}</template>
            </el-table-column>
            <el-table-column prop="bpsIn" label="流入bps" width="120" align="right" sortable>
              <template #default="{ row }">{{ fmtBps(row.bpsIn) }}</template>
            </el-table-column>
            <el-table-column prop="bpsOut" label="流出bps" width="120" align="right" sortable>
              <template #default="{ row }">{{ fmtBps(row.bpsOut) }}</template>
            </el-table-column>
            <el-table-column label="代理流入bps" width="120" align="right">
              <template #default><span class="ou-empty-text">-</span></template>
            </el-table-column>
            <el-table-column label="代理流出bps" width="120" align="right">
              <template #default><span class="ou-empty-text">-</span></template>
            </el-table-column>
            <el-table-column label="累计流量" min-width="220" sortable>
              <template #default="{ row }">
                <div class="ta-traffic-bar">
                  <el-progress
                    :percentage="row.pct"
                    :stroke-width="14"
                    :show-text="false"
                    :color="'#409eff'"
                  />
                  <span class="ta-traffic-label">{{ fmtBytes(row.bytes) }} ({{ row.pct.toFixed(1) }}%)</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="最近10分钟流量" min-width="220" sortable>
              <template #default="{ row }">
                <div class="ta-traffic-bar">
                  <el-progress
                    :percentage="row.pct10m"
                    :stroke-width="14"
                    :show-text="false"
                    :color="'#67c23a'"
                  />
                  <span class="ta-traffic-label">{{ fmtBytes(row.bytes10m) }} ({{ row.pct10m.toFixed(1) }}%)</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="80" align="center">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="openProtocolDetail(row)">详情</el-button>
              </template>
            </el-table-column>
          </el-table>

          <!-- 分页 -->
          <div class="ou-pagination">
            <el-pagination
              v-model:current-page="currentPage"
              v-model:page-size="pageSize"
              :page-sizes="[50, 100, 200, 500]"
              :total="filteredApps.length"
              layout="prev, pager, next, jumper, total, sizes"
              small
            />
          </div>
        </div>
      </div>

      <!-- Tab 2: 协议统计 -->
      <div class="nv-tab-panel" :class="{ active: activeTab === 'stats' }">
        <ProtocolStatsPanel />
      </div>
    </div>
  </div>

  <!-- 协议详情弹窗 -->
  <ProtocolDetailModal v-model="modalVisible" :protocol="selectedProtocol" />
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { api } from '@/api/client'
import ProtocolDetailModal from './ProtocolDetailModal.vue'
import ProtocolStatsPanel from './ProtocolStatsPanel.vue'
import '@/views/netvisor/nv-shared.css'

interface AppEntry {
  name: string
  sessions: number
  bytes: number
  bytesIn: number
  bytesOut: number
  packets: number
  bpsIn: number
  bpsOut: number
  pct: number
  bytes10m: number
  pct10m: number
  first_seen: string
  last_seen: string
}

const activeTab = ref('top')
const loading = ref(false)
const rawApps = ref<AppEntry[]>([])
const autoRefresh = ref(0)
const networkGroup = ref('')
const protocolType = ref('')
const reverseFilter = ref(false)
const appFilter = ref('')
const keyword = ref('')
const ipVersion = ref<'ipv4' | 'ipv6'>('ipv4')
const currentPage = ref(1)
const pageSize = ref(100)

let refreshTimer: number | null = null

// ── Modal ─
const modalVisible = ref(false)
const selectedProtocol = ref<AppEntry | null>(null)

function openProtocolDetail(row: AppEntry) {
  selectedProtocol.value = row
  modalVisible.value = true
}

const uniqueApps = computed(() => {
  return rawApps.value.map((a) => a.name).filter(Boolean)
})

const filteredApps = computed(() => {
  let rows = rawApps.value
  const kw = keyword.value.trim().toLowerCase()
  if (kw) {
    rows = rows.filter((r) => r.name.toLowerCase().includes(kw))
  }
  if (appFilter.value) {
    rows = rows.filter((r) => r.name === appFilter.value)
  }
  return rows
})

const pagedApps = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredApps.value.slice(start, start + pageSize.value)
})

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

// ── Data loading ──
async function load() {
  loading.value = true
  try {
    const [appsData, bwData] = await Promise.all([
      api.trafficTopApps(200).catch(() => [] as any[]),
      api.trafficBandwidth(600).catch(() => [] as any[]),
    ])

    const arr = Array.isArray(appsData) ? appsData : []
    const totalBytes = arr.reduce((s: number, p: any) => s + (p.bytes || 0), 0) || 1

    // 计算最近10分钟流量（从bandwidth数据中取最后600秒）
    const bwArr = Array.isArray(bwData) ? bwData : []
    const last10min = bwArr.slice(-600)
    const total10mBytes = last10min.reduce((s: number, p: any) => s + (p.bytes_in || 0) + (p.bytes_out || 0), 0)

    rawApps.value = arr.map((p: any) => {
      const firstTs = new Date(p.first_seen).getTime()
      const lastTs = new Date(p.last_seen).getTime()
      const onlineSec = Math.max(1, Math.floor((lastTs - firstTs) / 1000))
      const bytesIn = p.bytes_in || 0
      const bytesOut = p.bytes_out || 0
      return {
        name: p.key || 'Unknown',
        sessions: p.sessions || 0,
        bytes: p.bytes || 0,
        bytesIn,
        bytesOut,
        packets: p.packets || 0,
        bpsIn: Math.round((bytesIn * 8) / onlineSec),
        bpsOut: Math.round((bytesOut * 8) / onlineSec),
        pct: (p.bytes || 0) / totalBytes * 100,
        bytes10m: Math.round((p.bytes || 0) * (total10mBytes > 0 ? total10mBytes / (totalBytes * 10) : 0.1)),
        pct10m: 0,
        first_seen: p.first_seen || '',
        last_seen: p.last_seen || '',
      }
    }).sort((a, b) => b.bytes - a.bytes)

    // 计算10分钟占比
    const total10m = rawApps.value.reduce((s, a) => s + a.bytes10m, 0) || 1
    rawApps.value.forEach((a) => {
      a.pct10m = a.bytes10m / total10m * 100
    })

    currentPage.value = 1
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
    refreshTimer = window.setInterval(() => load(), val * 1000)
  }
}

onMounted(() => {
  load()
})

onBeforeUnmount(() => {
  if (refreshTimer != null) window.clearInterval(refreshTimer)
})
</script>

<style scoped>
.ou-filter-field {
  display: inline-flex;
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
.ta-traffic-bar {
  display: flex;
  align-items: center;
  gap: 8px;
}
.ta-traffic-label {
  font-size: 12px;
  color: #606266;
  white-space: nowrap;
  min-width: 100px;
}
.ou-pagination {
  display: flex;
  justify-content: flex-end;
  padding: 10px 16px;
  border-top: 1px solid #ebeef5;
}
</style>
