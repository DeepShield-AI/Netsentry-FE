<template>
  <el-dialog
    v-model="visible"
    :title="`域名分析 - ${domain}`"
    width="85%"
    :close-on-click-modal="false"
    destroy-on-close
    @close="onClose"
  >
    <div v-loading="loading" class="da-modal">
      <div class="da-tables">
        <!-- 源IP表格 -->
        <div class="da-table-panel">
          <div class="da-table-header">
            <span class="da-table-title">源IP</span>
            <span class="da-table-count">共 {{ srcIPs.length }} 条</span>
          </div>
          <el-table
            :data="pagedSrcIPs"
            size="small"
            stripe
            height="400"
            style="width:100%"
          >
            <template #empty>
              <el-empty description="暂无源IP数据" :image-size="60" />
            </template>
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ (srcPage - 1) * srcPageSize + $index + 1 }}</template>
            </el-table-column>
            <el-table-column prop="ip" label="源IP" min-width="140">
              <template #default="{ row }">
                <el-button link type="primary" size="small">{{ row.ip }}</el-button>
              </template>
            </el-table-column>
            <el-table-column label="总请求数" width="160" sortable>
              <template #default="{ row }">
                <div class="da-bar-cell">
                  <div class="da-bar-fill da-bar-green" :style="{ width: srcReqPct(row.requests) + '%' }"></div>
                  <span class="da-bar-text">{{ row.requests }}</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="失败次数" width="160" sortable>
              <template #default="{ row }">
                <div class="da-bar-cell">
                  <div class="da-bar-fill da-bar-green" :style="{ width: srcFailPct(row.failures) + '%' }"></div>
                  <span class="da-bar-text">{{ row.failures }}</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="平均时延" width="100" align="right">
              <template #default="{ row }">
                {{ row.avg_latency_ms > 0 ? row.avg_latency_ms.toFixed(2) + 'ms' : '-' }}
              </template>
            </el-table-column>
          </el-table>
          <div class="da-pagination" v-if="srcIPs.length > srcPageSize">
            <el-pagination
              v-model:current-page="srcPage"
              :page-size="srcPageSize"
              :total="srcIPs.length"
              layout="prev, pager, next, total"
              small
            />
          </div>
        </div>

        <!-- 目标IP表格 -->
        <div class="da-table-panel">
          <div class="da-table-header">
            <span class="da-table-title">目标IP</span>
            <span class="da-table-count">共 {{ dstIPs.length }} 条</span>
          </div>
          <el-table
            :data="pagedDstIPs"
            size="small"
            stripe
            height="400"
            style="width:100%"
          >
            <template #empty>
              <el-empty description="暂无目标IP数据" :image-size="60" />
            </template>
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ (dstPage - 1) * dstPageSize + $index + 1 }}</template>
            </el-table-column>
            <el-table-column prop="ip" label="目标IP" min-width="140">
              <template #default="{ row }">
                <el-button link type="primary" size="small">{{ row.ip }}</el-button>
              </template>
            </el-table-column>
            <el-table-column label="总请求数" width="160" sortable>
              <template #default="{ row }">
                <div class="da-bar-cell">
                  <div class="da-bar-fill da-bar-green" :style="{ width: dstReqPct(row.requests) + '%' }"></div>
                  <span class="da-bar-text">{{ row.requests }}</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="失败次数" width="160" sortable>
              <template #default="{ row }">
                <div class="da-bar-cell">
                  <div class="da-bar-fill da-bar-green" :style="{ width: dstFailPct(row.failures) + '%' }"></div>
                  <span class="da-bar-text">{{ row.failures }}</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="平均时延" width="100" align="right">
              <template #default="{ row }">
                {{ row.avg_latency_ms > 0 ? row.avg_latency_ms.toFixed(2) + 'ms' : '-' }}
              </template>
            </el-table-column>
          </el-table>
          <div class="da-pagination" v-if="dstIPs.length > dstPageSize">
            <el-pagination
              v-model:current-page="dstPage"
              :page-size="dstPageSize"
              :total="dstIPs.length"
              layout="prev, pager, next, total"
              small
            />
          </div>
        </div>
      </div>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { api } from '@/api/client'

const props = defineProps<{
  modelValue: boolean
  domain: string
}>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

interface IPEntry {
  ip: string
  requests: number
  failures: number
  avg_latency_ms: number
}

const loading = ref(false)
const srcIPs = ref<IPEntry[]>([])
const dstIPs = ref<IPEntry[]>([])
const srcPage = ref(1)
const dstPage = ref(1)
const srcPageSize = 20
const dstPageSize = 20

const pagedSrcIPs = computed(() => {
  const start = (srcPage.value - 1) * srcPageSize
  return srcIPs.value.slice(start, start + srcPageSize)
})

const pagedDstIPs = computed(() => {
  const start = (dstPage.value - 1) * dstPageSize
  return dstIPs.value.slice(start, start + dstPageSize)
})

const maxSrcReq = computed(() => Math.max(1, ...srcIPs.value.map(d => d.requests)))
const maxSrcFail = computed(() => Math.max(1, ...srcIPs.value.map(d => d.failures)))
const maxDstReq = computed(() => Math.max(1, ...dstIPs.value.map(d => d.requests)))
const maxDstFail = computed(() => Math.max(1, ...dstIPs.value.map(d => d.failures)))

function srcReqPct(n: number): number {
  return Math.min(100, Math.round((n || 0) / maxSrcReq.value * 100))
}
function srcFailPct(n: number): number {
  return Math.min(100, Math.round((n || 0) / maxSrcFail.value * 100))
}
function dstReqPct(n: number): number {
  return Math.min(100, Math.round((n || 0) / maxDstReq.value * 100))
}
function dstFailPct(n: number): number {
  return Math.min(100, Math.round((n || 0) / maxDstFail.value * 100))
}

async function load() {
  if (!props.domain) return
  loading.value = true
  srcPage.value = 1
  dstPage.value = 1
  try {
    const data = await api.domainAnalysis(props.domain)
    if (data.found && data.analysis) {
      srcIPs.value = (data.analysis.src_ips || []).map(e => ({
        ip: e.ip || '',
        requests: e.requests || 0,
        failures: e.failures || 0,
        avg_latency_ms: e.avg_latency_ms || 0,
      }))
      dstIPs.value = (data.analysis.dst_ips || []).map(e => ({
        ip: e.ip || '',
        requests: e.requests || 0,
        failures: e.failures || 0,
        avg_latency_ms: e.avg_latency_ms || 0,
      }))
    } else {
      srcIPs.value = []
      dstIPs.value = []
    }
  } catch {
    srcIPs.value = []
    dstIPs.value = []
  } finally {
    loading.value = false
  }
}

function onClose() {
  srcIPs.value = []
  dstIPs.value = []
}

watch(() => props.domain, (newDomain) => {
  if (newDomain && props.modelValue) {
    load()
  }
})

watch(() => props.modelValue, (val) => {
  if (val && props.domain) {
    load()
  }
})
</script>

<style scoped>
.da-modal {
  min-height: 300px;
}

.da-tables {
  display: flex;
  gap: 20px;
}

.da-table-panel {
  flex: 1;
  min-width: 0;
}

.da-table-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
  padding-bottom: 6px;
  border-bottom: 1px solid #ebeef5;
}

.da-table-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.da-table-count {
  font-size: 12px;
  color: #909399;
}

.da-pagination {
  margin-top: 10px;
  display: flex;
  justify-content: center;
}

.da-bar-cell {
  position: relative;
  height: 20px;
  display: flex;
  align-items: center;
}

.da-bar-fill {
  position: absolute;
  left: 0;
  top: 3px;
  height: 14px;
  border-radius: 2px;
  opacity: 0.35;
}

.da-bar-green {
  background: #67c23a;
}

.da-bar-text {
  position: relative;
  z-index: 1;
  font-size: 12px;
  color: #606266;
  padding-left: 4px;
}
</style>
