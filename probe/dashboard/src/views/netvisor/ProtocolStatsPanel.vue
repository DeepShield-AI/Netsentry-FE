<template>
  <div class="ps-container">
    <!-- 筛选栏 -->
    <div class="ps-toolbar">
      <div class="ps-toolbar-left">
        <label class="ps-filter-field">
          <span class="ps-filter-label">应用协议</span>
          <el-select v-model="appFilter" size="default" style="width:180px" clearable filterable>
            <el-option label="任意协议" value="" />
            <el-option v-for="a in uniqueApps" :key="a" :label="a" :value="a" />
          </el-select>
        </label>
        <label class="ps-filter-field">
          <span class="ps-filter-label">时间范围</span>
          <el-date-picker
            v-model="timeRange"
            type="datetimerange"
            range-separator="至"
            start-placeholder="开始时间"
            end-placeholder="结束时间"
            size="default"
            style="width:380px"
            value-format="YYYY-MM-DD HH:mm:ss"
          />
        </label>
        <el-button type="primary" size="default" @click="doSearch">
          <el-icon><Search /></el-icon> 搜索
        </el-button>
        <el-button size="default" @click="resetSearch">
          <el-icon><RefreshLeft /></el-icon> 重置
        </el-button>
      </div>
    </div>

    <!-- 表格 -->
    <div class="ou-table-wrap">
      <el-table
        :data="pagedData"
        size="small"
        stripe
        v-loading="loading"
        height="calc(100vh - 320px)"
        style="width:100%"
        :row-style="{ height: '44px' }"
        :cell-style="{ padding: '10px 0' }"
      >
        <el-table-column label="序号" width="60" align="center">
          <template #default="{ $index }">{{ (currentPage - 1) * pageSize + $index + 1 }}</template>
        </el-table-column>
        <el-table-column prop="name" label="应用协议" min-width="160">
          <template #default="{ row }">
            <span class="ps-proto-name">{{ row.name }}</span>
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
        <el-table-column prop="bytesIn" label="流入流量" width="120" align="right" sortable>
          <template #default="{ row }">{{ fmtBytes(row.bytesIn) }}</template>
        </el-table-column>
        <el-table-column prop="bytesOut" label="流出流量" width="120" align="right" sortable>
          <template #default="{ row }">{{ fmtBytes(row.bytesOut) }}</template>
        </el-table-column>
        <el-table-column label="总流量" min-width="220" sortable>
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
        <el-table-column label="操作" width="80" align="center">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="openTrend(row)">趋势</el-button>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="ou-pagination">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :page-sizes="[50, 100, 200, 500]"
          :total="filteredData.length"
          layout="prev, pager, next, jumper, total, sizes"
          small
        />
      </div>
    </div>
  </div>

  <!-- 趋势弹窗 -->
  <ProtocolTrendDialog v-model="trendDialogVisible" :protocol="trendProtocol" />
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { Search, RefreshLeft } from '@element-plus/icons-vue'
import { api } from '@/api/client'
import ProtocolTrendDialog from './ProtocolTrendView.vue'

interface ProtoEntry {
  name: string
  sessions: number
  bytes: number
  bytesIn: number
  bytesOut: number
  packets: number
  bpsIn: number
  bpsOut: number
  pct: number
  first_seen: string
  last_seen: string
}

const loading = ref(false)
const rawEntries = ref<ProtoEntry[]>([])
const appFilter = ref('')
const timeRange = ref<[string, string] | null>(null)
const currentPage = ref(1)
const pageSize = ref(100)

// Dialog state
const trendDialogVisible = ref(false)
const trendProtocol = ref<{ name: string; first_seen?: string; last_seen?: string } | null>(null)

const uniqueApps = computed(() => {
  return rawEntries.value.map((a) => a.name).filter(Boolean)
})

const filteredData = computed(() => {
  let rows = rawEntries.value
  if (appFilter.value) {
    rows = rows.filter((r) => r.name === appFilter.value)
  }
  return rows
})

const pagedData = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredData.value.slice(start, start + pageSize.value)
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

async function load() {
  loading.value = true
  try {
    const appsData = await api.trafficTopApps(200).catch(() => [] as any[])
    const arr = Array.isArray(appsData) ? appsData : []
    const totalBytes = arr.reduce((s: number, p: any) => s + (p.bytes || 0), 0) || 1

    rawEntries.value = arr.map((p: any) => {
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
        first_seen: p.first_seen || '',
        last_seen: p.last_seen || '',
      }
    }).sort((a, b) => b.bytes - a.bytes)

    currentPage.value = 1
  } finally {
    loading.value = false
  }
}

function doSearch() {
  currentPage.value = 1
}

function resetSearch() {
  appFilter.value = ''
  timeRange.value = null
  currentPage.value = 1
}

function openTrend(row: ProtoEntry) {
  trendProtocol.value = {
    name: row.name,
    first_seen: row.first_seen,
    last_seen: row.last_seen,
  }
  trendDialogVisible.value = true
}

onMounted(() => {
  load()
})
</script>

<style scoped>
.ps-container {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.ps-toolbar {
  flex-shrink: 0;
  padding: 12px 16px;
  border-bottom: 1px solid #ebeef5;
  background: #fafafa;
}
.ps-toolbar-left {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.ps-filter-field {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.ps-filter-label {
  font-size: 13px;
  color: #606266;
  white-space: nowrap;
}
.ps-proto-name {
  color: #303133;
  font-weight: 500;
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
