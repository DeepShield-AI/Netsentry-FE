<template>
  <div class="tc-page">
    <div class="tc-card">
      <div class="tc-card-header">
        <span class="tc-card-title">Top连接</span>
        <span class="tc-card-extra">🔗 共 {{ filteredItems.length }} 条连接</span>
      </div>
      <div class="tc-card-body">
        <!-- 筛选栏 -->
        <div class="tc-filters">
          <label class="tc-filter-field">
            <span class="tc-filter-label">IP类型</span>
            <el-select v-model="ipTypeFilter" size="default" style="width:120px" clearable>
              <el-option label="全部" value="" />
              <el-option label="IPv4" value="ipv4" />
              <el-option label="IPv6" value="ipv6" />
            </el-select>
          </label>
          <label class="tc-filter-field">
            <span class="tc-filter-label">用户类型</span>
            <el-select v-model="userTypeFilter" size="default" style="width:120px" clearable>
              <el-option label="全部" value="" />
              <el-option label="内网" value="internal" />
              <el-option label="外网" value="external" />
            </el-select>
          </label>
          <label class="tc-filter-field">
            <span class="tc-filter-label">应用协议</span>
            <el-select v-model="protocolFilter" size="default" style="width:140px" clearable filterable>
              <el-option label="全部协议" value="" />
              <el-option v-for="p in uniqueProtocols" :key="p" :label="p" :value="p" />
            </el-select>
          </label>
          <el-input
            v-model="keyword"
            placeholder="搜索IP"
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

        <!-- 表格 -->
        <div class="tc-table-wrap">
          <el-table
            :data="pagedItems"
            size="small"
            stripe
            v-loading="loading"
            height="calc(100vh - 320px)"
            style="width:100%"
            :row-style="{ height: '44px' }"
            :cell-style="{ padding: '10px 0' }"
          >
            <template #empty>
              <div class="tc-empty">
                <el-empty description="暂无连接数据">
                  <template #description>
                    <p>暂无连接数据</p>
                    <p style="font-size: 12px; color: #909399; margin-top: 8px;">
                      请等待流量采集或检查网络连接
                    </p>
                  </template>
                </el-empty>
              </div>
            </template>
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ (currentPage - 1) * pageSize + $index + 1 }}</template>
            </el-table-column>
            <el-table-column label="源IP" min-width="140">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="openIPProfile(row.src_ip)">{{ row.src_ip }}</el-button>
              </template>
            </el-table-column>
            <el-table-column label="目的IP" min-width="140">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="openIPProfile(row.dst_ip)">{{ row.dst_ip }}</el-button>
              </template>
            </el-table-column>
            <el-table-column prop="dst_port" label="目的端口" width="100" align="right" />
            <el-table-column label="协议" width="100">
              <template #default="{ row }">
                <span :class="['tc-tag', protoClass(row.protocol)]">{{ row.protocol || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="100">
              <template #default="{ row }">
                <span :class="['tc-tag', statusClass(row.status)]">{{ row.status || 'ACTIVE' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="连接数" width="140" sortable>
              <template #default="{ row }">
                <div class="tc-conn-bar">
                  <div class="tc-conn-fill" :style="{ width: connPct(row.connections) + '%' }"></div>
                  <span class="tc-conn-num">{{ fmtNum(row.connections || 0) }}</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="持续时间" width="120">
              <template #default="{ row }">{{ row.duration || '-' }}</template>
            </el-table-column>
            <el-table-column label="上行流量" width="120" align="right" sortable>
              <template #default="{ row }">{{ fmtBytes(row.bytes_out || 0) }}</template>
            </el-table-column>
            <el-table-column label="下行流量" width="120" align="right" sortable>
              <template #default="{ row }">{{ fmtBytes(row.bytes_in || 0) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="100" align="center" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="openIPPortrait(row.src_ip)">画像</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>

        <!-- 分页 -->
        <div class="tc-pagination">
          <el-pagination
            v-model:current-page="currentPage"
            v-model:page-size="pageSize"
            :page-sizes="[50, 100, 200, 500]"
            :total="filteredItems.length"
            layout="prev, pager, next, jumper, total, sizes"
            small
          />
        </div>
      </div>
    </div>

    <!-- IP档案弹窗 -->
    <IPProfileModal v-model="profileModalVisible" :ip="selectedIP" />

    <!-- IP画像弹窗 -->
    <IPPortraitModal v-model="portraitModalVisible" :ip="portraitIP" />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { api } from '@/api/client'
import IPProfileModal from './IPProfileModal.vue'
import IPPortraitModal from './IPPortraitModal.vue'

interface ConnectionItem {
  src_ip: string
  dst_ip: string
  dst_port: string
  protocol: string
  status: string
  connections: number
  bytes_out: number
  bytes_in: number
  bytes: number
  packets: number
  duration: string
  first_seen: string
  last_seen: string
}

const items = ref<ConnectionItem[]>([])
const currentPage = ref(1)
const pageSize = ref(100)
const loading = ref(false)

// 筛选
const ipTypeFilter = ref('')
const userTypeFilter = ref('')
const protocolFilter = ref('')
const keyword = ref('')

// 弹窗
const profileModalVisible = ref(false)
const selectedIP = ref('')
const portraitModalVisible = ref(false)
const portraitIP = ref('')

const uniqueProtocols = computed(() => {
  const protos = new Set<string>()
  items.value.forEach(item => {
    if (item.protocol) protos.add(item.protocol)
  })
  return Array.from(protos).sort()
})

const filteredItems = computed(() => {
  let rows = items.value
  const kw = keyword.value.trim().toLowerCase()
  
  // IP类型筛选
  if (ipTypeFilter.value) {
    rows = rows.filter(row => {
      const isIPv6 = row.src_ip.includes(':') || row.dst_ip.includes(':')
      return ipTypeFilter.value === 'ipv6' ? isIPv6 : !isIPv6
    })
  }
  
  // 用户类型筛选（基于IP范围判断内外网）
  if (userTypeFilter.value) {
    rows = rows.filter(row => {
      const isInternal = isPrivateIP(row.src_ip) || isPrivateIP(row.dst_ip)
      return userTypeFilter.value === 'internal' ? isInternal : !isInternal
    })
  }
  
  // 协议筛选
  if (protocolFilter.value) {
    rows = rows.filter(row => row.protocol === protocolFilter.value)
  }
  
  // 关键字搜索
  if (kw) {
    rows = rows.filter(row => 
      row.src_ip.toLowerCase().includes(kw) ||
      row.dst_ip.toLowerCase().includes(kw)
    )
  }
  
  return rows
})

const pagedItems = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredItems.value.slice(start, start + pageSize.value)
})

function isPrivateIP(ip: string): boolean {
  const parts = ip.split('.')
  if (parts.length !== 4) return false
  const first = parseInt(parts[0])
  const second = parseInt(parts[1])
  return (
    first === 10 ||
    (first === 172 && second >= 16 && second <= 31) ||
    (first === 192 && second === 168) ||
    first === 127
  )
}

function connPct(c: number): number {
  if (items.value.length === 0) return 0
  const maxConn = Math.max(1, ...items.value.map(d => d.connections))
  return Math.min(100, Math.round((c || 0) / maxConn * 100))
}

function fmtBytes(b: number): string {
  if (!b) return '0 B'
  if (b >= 1e9) return (b / 1e9).toFixed(1) + ' GB'
  if (b >= 1e6) return (b / 1e6).toFixed(1) + ' MB'
  if (b >= 1e3) return (b / 1e3).toFixed(1) + ' KB'
  return b.toFixed(0) + ' B'
}

function fmtNum(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(Math.round(n))
}

function protoClass(p: string): string {
  if (!p) return 'tc-tag-default'
  const u = p.toUpperCase()
  if (u === 'TCP') return 'tc-tag-blue'
  if (u === 'UDP') return 'tc-tag-green'
  return 'tc-tag-orange'
}

function statusClass(s: string): string {
  if (!s) return 'tc-tag-green'
  const u = s.toUpperCase()
  if (u === 'ESTABLISHED' || u === 'ACTIVE') return 'tc-tag-green'
  if (u === 'TIME_WAIT') return 'tc-tag-blue'
  if (u === 'SYN_SENT') return 'tc-tag-orange'
  if (u === 'CLOSE_WAIT' || u === 'FIN_WAIT') return 'tc-tag-red'
  return 'tc-tag-default'
}

function openIPProfile(ip: string) {
  selectedIP.value = ip
  profileModalVisible.value = true
}

function openIPPortrait(ip: string) {
  portraitIP.value = ip
  portraitModalVisible.value = true
}

function doSearch() {
  currentPage.value = 1
}

async function load() {
  loading.value = true
  try {
    const data = await api.trafficTopConnections(200)
    const arr: any[] = Array.isArray(data) ? data : []
    items.value = arr.map(e => {
      // key format: "ip:port→ip:port" (Unicode arrow →)
      const key = e.key || ''
      
      // 尝试多种分隔符
      let parts = key.split('→')
      if (parts.length < 2) {
        parts = key.split('->')
      }
      if (parts.length < 2) {
        return null
      }
      
      const src = (parts[0] || '').trim()
      const dst = (parts[1] || '').trim()
      
      // Parse ip:port — handle IPv6 [addr]:port
      const srcMatch = src.match(/^(.+):(\d+)$/)
      const dstMatch = dst.match(/^(.+):(\d+)$/)
      const srcIp = srcMatch ? srcMatch[1] : src
      const srcPort = srcMatch ? srcMatch[2] : ''
      const dstIp = dstMatch ? dstMatch[1] : dst
      const dstPort = dstMatch ? dstMatch[2] : ''
      
      // Infer protocol from port
      const port = Number(dstPort)
      let proto = 'TCP'
      if (port === 53) proto = 'DNS/UDP'
      else if (port === 443 || port === 8443) proto = 'TLS'
      else if (port === 80 || port === 8080) proto = 'HTTP'

      // Duration from first_seen/last_seen
      let duration = '-'
      if (e.first_seen && e.last_seen) {
        const dur = (new Date(e.last_seen).getTime() - new Date(e.first_seen).getTime()) / 1000
        if (dur > 0) {
          const h = Math.floor(dur / 3600)
          const m = Math.floor((dur % 3600) / 60)
          duration = h > 0 ? `${h}小时${m}分` : `${m}分钟`
        }
      }
      
      return {
        src_ip: srcIp,
        dst_ip: dstIp,
        dst_port: dstPort,
        protocol: proto,
        status: 'ACTIVE',
        connections: e.sessions || 0,
        bytes_out: e.bytes_out || 0,
        bytes_in: e.bytes_in || 0,
        bytes: e.bytes || 0,
        packets: e.packets || 0,
        duration,
        first_seen: e.first_seen || '',
        last_seen: e.last_seen || '',
      }
    }).filter((item): item is ConnectionItem => item !== null)
  } catch {
    items.value = []
  } finally {
    loading.value = false
  }
}

let timer: any = null
onMounted(() => {
  load()
  timer = setInterval(load, 5000)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})
</script>

<style scoped>
.tc-page { padding: 0 4px; }
.tc-card {
  background: #fff;
  border-radius: 6px;
  border: 1px solid #e8e8e8;
  box-shadow: 0 1px 4px rgba(0,0,0,0.06);
  overflow: hidden;
  display: flex;
  flex-direction: column;
  height: 100%;
}
.tc-card-header {
  display: flex; align-items: center; justify-content: space-between;
  padding: 14px 20px; border-bottom: 1px solid #f0f0f0;
  flex-shrink: 0;
}
.tc-card-title { font-size: 16px; font-weight: 600; color: #303133; }
.tc-card-extra { font-size: 13px; color: #606266; }
.tc-card-body { 
  padding: 0; 
  flex: 1;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

/* 筛选栏 */
.tc-filters {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  padding: 16px 20px;
  border-bottom: 1px solid #ebeef5;
  align-items: center;
  flex-shrink: 0;
}
.tc-filter-field {
  display: flex;
  align-items: center;
  gap: 6px;
}
.tc-filter-label {
  font-size: 13px;
  color: #606266;
  white-space: nowrap;
}

/* 表格 */
.tc-table-wrap {
  flex: 1;
  overflow: hidden;
}

/* 标签 */
.tc-tag {
  display: inline-block; padding: 2px 8px; border-radius: 4px;
  font-size: 12px; font-weight: 500; line-height: 1.5;
}
.tc-tag-blue { background: #e6f7ff; color: #1890ff; border: 1px solid #91d5ff; }
.tc-tag-green { background: #f6ffed; color: #52c41a; border: 1px solid #b7eb8f; }
.tc-tag-orange { background: #fff7e6; color: #fa8c16; border: 1px solid #ffd591; }
.tc-tag-red { background: #fff1f0; color: #f5222d; border: 1px solid #ffa39e; }
.tc-tag-default { background: #fafafa; color: #606266; border: 1px solid #d9d9d9; }

/* 连接数条 */
.tc-conn-bar {
  display: flex; align-items: center; gap: 8px;
}
.tc-conn-fill {
  height: 8px; border-radius: 4px; background: #2a88e6;
  min-width: 4px; max-width: 80px; transition: width 0.3s;
}
.tc-conn-num { font-size: 12px; color: #303133; white-space: nowrap; }

/* 分页 */
.tc-pagination {
  display: flex;
  justify-content: flex-end;
  padding: 12px 20px;
  border-top: 1px solid #f0f0f0;
  flex-shrink: 0;
}
</style>
