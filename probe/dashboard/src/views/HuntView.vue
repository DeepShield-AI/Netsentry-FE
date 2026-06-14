<template>
  <div class="hunt">
    <!-- ── 过滤器 ─────────────────────────────────────────────── -->
    <el-card shadow="never" class="filter-card">
      <template #header>
        <div class="section-header">
          <el-icon><Aim /></el-icon>
          <span>取证检索 · 全流量</span>
          <span class="muted small">按元数据字段检索 ClickHouse 会话（session_flows），命中后直接提取对应全流量 PCAP</span>
        </div>
      </template>

      <el-form :inline="true" class="filters" @submit.prevent="runHunt">
        <el-form-item label="时间范围">
          <el-date-picker
            v-model="range"
            type="datetimerange"
            value-format="YYYY-MM-DDTHH:mm:ss[Z]"
            range-separator="→"
            start-placeholder="起"
            end-placeholder="止"
            :shortcuts="shortcuts"
            style="width: 360px"
          />
        </el-form-item>
        <el-form-item label="IP">
          <el-input v-model="f.ip" placeholder="源或目的(精确)" clearable style="width: 160px" />
        </el-form-item>
        <el-form-item label="端口">
          <el-input v-model="f.port" placeholder="源或目的" clearable style="width: 100px" />
        </el-form-item>
        <el-form-item label="L4 协议">
          <el-select v-model="f.proto" clearable placeholder="任意" style="width: 110px">
            <el-option label="TCP" value="TCP" />
            <el-option label="UDP" value="UDP" />
            <el-option label="ICMP" value="ICMP" />
            <el-option label="ICMPv6" value="ICMPv6" />
          </el-select>
        </el-form-item>
        <el-form-item label="应用协议">
          <el-input v-model="f.app_proto" placeholder="如 TLS / YOUTUBE" clearable style="width: 150px" />
        </el-form-item>
        <el-form-item label="分类">
          <el-input v-model="f.category" placeholder="如 VPN / Malware" clearable style="width: 140px" />
        </el-form-item>
        <el-form-item label="进程">
          <el-input v-model="f.process" placeholder="进程名(子串)" clearable style="width: 150px" />
        </el-form-item>
        <el-form-item label="风险">
          <el-select v-model="f.risk" clearable placeholder="不限" filterable style="width: 220px">
            <el-option label="仅含任意风险" :value="-2" />
            <el-option
              v-for="r in riskOptions"
              :key="r.bit"
              :label="`#${r.bit} ${r.name}`"
              :value="r.bit"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="关键字">
          <el-input v-model="f.q" placeholder="IP/协议子串" clearable style="width: 150px" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" :icon="Search" :loading="loading" @click="runHunt">检索</el-button>
          <el-button :icon="RefreshLeft" @click="resetFilters">重置</el-button>
        </el-form-item>
      </el-form>
    </el-card>

    <el-alert
      v-if="chDisabled"
      type="warning"
      :closable="false"
      show-icon
      title="ClickHouse 未启用"
      description="取证检索依赖 ClickHouse 历史库。请在 agent.yaml 配置 store.clickhouse 并重启探针。"
      class="hint"
    />

    <!-- ── 批量操作条 ─────────────────────────────────────────── -->
    <el-card v-if="!chDisabled" shadow="never" class="result-card">
      <template #header>
        <div class="section-header">
          <el-icon><Files /></el-icon>
          <span>检索结果</span>
          <span class="muted small">共 {{ total }} 条 · 已选 {{ selected.length }}</span>
          <div class="spacer" />
          <span class="muted small">大小上限</span>
          <el-input-number v-model="limitMb" :min="1" :max="4096" :step="50" size="small" controls-position="right" style="width: 120px" />
          <span class="muted small">MB</span>
          <el-button
            type="primary"
            size="small"
            :icon="Download"
            :disabled="selected.length === 0"
            @click="downloadSelected"
          >合并下载选中会话 PCAP</el-button>
        </div>
      </template>

      <el-table
        :data="rows"
        v-loading="loading"
        size="small"
        height="calc(100vh - 360px)"
        @selection-change="onSelectionChange"
        :row-key="rowKey"
      >
        <el-table-column type="selection" width="44" :reserve-selection="true" />
        <el-table-column label="时间" width="170">
          <template #default="{ row }"><span class="mono xs">{{ formatTime(row.timestamp) }}</span></template>
        </el-table-column>
        <el-table-column label="源" min-width="150">
          <template #default="{ row }">
            <span class="mono xs">{{ prettyIP(row.five_tuple.src_ip) }}:{{ row.five_tuple.src_port }}</span>
          </template>
        </el-table-column>
        <el-table-column label="目的" min-width="150">
          <template #default="{ row }">
            <span class="mono xs">{{ prettyIP(row.five_tuple.dst_ip) }}:{{ row.five_tuple.dst_port }}</span>
          </template>
        </el-table-column>
        <el-table-column label="L4" width="72">
          <template #default="{ row }"><el-tag size="small" disable-transitions>{{ row.five_tuple.protocol }}</el-tag></template>
        </el-table-column>
        <el-table-column label="应用" width="110">
          <template #default="{ row }">
            <span class="xs">{{ row.app_proto || row.master_proto || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="分类" width="100">
          <template #default="{ row }"><span class="xs muted">{{ row.category || '—' }}</span></template>
        </el-table-column>
        <el-table-column label="包/字节" width="120">
          <template #default="{ row }">
            <span class="xs">{{ formatNumber(row.packet_count) }} · {{ formatBytes(row.bytes_count) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="风险" min-width="140">
          <template #default="{ row }">
            <template v-if="row.ndpi_risk">
              <el-tag
                v-for="r in decodeRisks(row.ndpi_risk)"
                :key="r.bit"
                size="small"
                :type="tagToneForSeverity(r.severity)"
                class="risk-tag"
                disable-transitions
                :title="r.name"
              >{{ r.short }}</el-tag>
            </template>
            <span v-else class="muted small">—</span>
          </template>
        </el-table-column>
        <el-table-column label="进程" width="110">
          <template #default="{ row }"><span class="xs muted">{{ row.process_name || '—' }}</span></template>
        </el-table-column>
        <el-table-column label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <el-button size="small" text :icon="Download" @click="downloadOne(row)">PCAP</el-button>
            <el-button size="small" text @click="openDetail(row)">详情</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="pager">
        <el-pagination
          background
          layout="total, sizes, prev, pager, next"
          :total="total"
          :page-sizes="[50, 100, 200, 500]"
          :page-size="pageSize"
          :current-page="page"
          @size-change="onPageSizeChange"
          @current-change="onPageChange"
        />
      </div>
    </el-card>

    <FlowDetail v-model="detailOpen" :flow="selectedFlow" />
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Aim, Download, Files, RefreshLeft, Search } from '@element-plus/icons-vue'
import { api } from '@/api/client'
import type { Flow, HuntQuery, PcapSessionSpec } from '@/api/types'
import { formatBytes, formatNumber, formatTime, prettyIP } from '@/utils/format'
import { RISK_CATALOGUE, decodeRisks, tagToneForSeverity } from '@/utils/ndpiRisk'
import FlowDetail from '@/components/FlowDetail.vue'

const riskOptions = RISK_CATALOGUE

const range = ref<[string, string] | null>(null)
const f = ref({
  ip: '',
  port: '',
  proto: '',
  app_proto: '',
  category: '',
  process: '',
  risk: undefined as number | undefined, // -2 = any risk; >=0 = specific bit
  q: '',
})

const rows = ref<Flow[]>([])
const total = ref(0)
const loading = ref(false)
const chDisabled = ref(false)
const page = ref(1)
const pageSize = ref(100)
const limitMb = ref(200)

const selected = ref<Flow[]>([])
const detailOpen = ref(false)
const selectedFlow = ref<Flow | null>(null)

const shortcuts = [
  { text: '最近 1 小时', value: () => rangeFromMin(60) },
  { text: '最近 24 小时', value: () => rangeFromMin(60 * 24) },
  { text: '最近 7 天', value: () => rangeFromMin(60 * 24 * 7) },
]
function rangeFromMin(mins: number): [Date, Date] {
  const end = new Date()
  return [new Date(end.getTime() - mins * 60 * 1000), end]
}

function rowKey(row: Flow): string {
  const ft = row.five_tuple
  return `${row.timestamp}|${ft.src_ip}:${ft.src_port}|${ft.dst_ip}:${ft.dst_port}|${ft.protocol}`
}

function buildQuery(): HuntQuery {
  const q: HuntQuery = {
    since: range.value?.[0],
    until: range.value?.[1],
    limit: pageSize.value,
    offset: (page.value - 1) * pageSize.value,
  }
  if (f.value.ip.trim()) q.ip = f.value.ip.trim()
  const port = parseInt(f.value.port, 10)
  if (!Number.isNaN(port) && port > 0) q.port = port
  if (f.value.proto) q.proto = f.value.proto
  if (f.value.app_proto.trim()) q.app_proto = f.value.app_proto.trim()
  if (f.value.category.trim()) q.category = f.value.category.trim()
  if (f.value.process.trim()) q.process = f.value.process.trim()
  if (f.value.q.trim()) q.q = f.value.q.trim()
  if (f.value.risk === -2) q.risk_only = true
  else if (typeof f.value.risk === 'number' && f.value.risk >= 0) q.risk_bit = f.value.risk
  return q
}

async function runHunt() {
  loading.value = true
  try {
    const env = await api.historyHunt(buildQuery())
    if (env.disabled) {
      chDisabled.value = true
      rows.value = []
      total.value = 0
      return
    }
    chDisabled.value = false
    rows.value = env.items
    total.value = env.total
  } catch (err: any) {
    ElMessage.error('检索失败: ' + (err?.message || err))
  } finally {
    loading.value = false
  }
}

function resetFilters() {
  f.value = { ip: '', port: '', proto: '', app_proto: '', category: '', process: '', risk: undefined, q: '' }
  page.value = 1
  void runHunt()
}

function onPageChange(p: number) {
  page.value = p
  void runHunt()
}
function onPageSizeChange(s: number) {
  pageSize.value = s
  page.value = 1
  void runHunt()
}
function onSelectionChange(sel: Flow[]) {
  selected.value = sel
}

function openDetail(row: Flow) {
  selectedFlow.value = row
  detailOpen.value = true
}

// Trigger a browser download via a transient <a> so the .pcap streams to disk.
function triggerDownload(url: string) {
  const a = document.createElement('a')
  a.href = url
  a.rel = 'noopener'
  document.body.appendChild(a)
  a.click()
  a.remove()
}

function rowToSpec(row: Flow): PcapSessionSpec {
  const ft = row.five_tuple
  return {
    src_ip: ft.src_ip,
    dst_ip: ft.dst_ip,
    src_port: ft.src_port,
    dst_port: ft.dst_port,
    proto: ft.protocol,
  }
}

// Window for a single flow: its lifetime padded ±30s.
function downloadOne(row: Flow) {
  const start = new Date(row.timestamp).getTime()
  const end = start + (row.duration_ms || 0)
  const pad = 30 * 1000
  triggerDownload(api.pcapSessionUrl({
    ...rowToSpec(row),
    since: new Date(start - pad),
    until: new Date(end + pad),
    limit_mb: limitMb.value,
  }))
}

function downloadSelected() {
  if (selected.value.length === 0) return
  const specs = selected.value.map(rowToSpec)
  triggerDownload(api.pcapSessionsUrl(specs, {
    since: range.value?.[0],
    until: range.value?.[1],
    limit_mb: limitMb.value,
  }))
  ElMessage.success(`已开始合并下载 ${specs.length} 个会话的 PCAP`)
}

onMounted(() => {
  const [s, e] = rangeFromMin(60 * 24)
  range.value = [s.toISOString(), e.toISOString()]
  void runHunt()
})
</script>

<style scoped>
.section-header { display: flex; align-items: center; gap: 8px; }
.section-header .spacer { flex: 1; }
.muted { color: var(--el-text-color-secondary); }
.small { font-size: 12px; }
.xs { font-size: 12px; }
.mono { font-family: var(--el-font-family-mono, ui-monospace, monospace); }
.filter-card { margin-bottom: 12px; }
.filters :deep(.el-form-item) { margin-bottom: 8px; }
.hint { margin-bottom: 12px; }
.risk-tag { margin: 1px 2px 1px 0; }
.pager { display: flex; justify-content: flex-end; margin-top: 10px; }
</style>
