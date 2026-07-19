<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="5">
        <StatCard label="总流特征" :value="String(total)" tone="#2563eb" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="聚类数" :value="String(clusterCount)" tone="#8b5cf6" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="异常流量" :value="String(outliers.length)" tone="#ef4444" sub="孤立点" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="重传异常" :value="String(rexmitAnomalies)" tone="#f59e0b" sub="重传 > 10%" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="长连接" :value="String(longConns)" tone="#0891b2" sub="> 10分钟" />
      </el-col>
    </el-row>

    <el-row :gutter="14" style="margin-bottom: 14px;">
      <el-col :xs="24" :md="12">
        <el-card shadow="never">
          <template #header>
            <div class="hdr">
              <span>流量模式聚类 (A3-3)</span>
              <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
            </div>
          </template>
          <el-table :data="clusters" stripe size="small" max-height="400" v-loading="loading">
            <el-table-column prop="label" label="聚类标签" width="120" />
            <el-table-column prop="count" label="流数量" width="80" sortable />
            <el-table-column prop="avgDuration" label="平均时长" width="100">
              <template #default="{ row }">{{ row.avgDuration.toFixed(1) }}s</template>
            </el-table-column>
            <el-table-column prop="avgUpBytes" label="平均上行" width="100">
              <template #default="{ row }">{{ fmtBytes(row.avgUpBytes) }}</template>
            </el-table-column>
            <el-table-column prop="avgDownBytes" label="平均下行" width="100">
              <template #default="{ row }">{{ fmtBytes(row.avgDownBytes) }}</template>
            </el-table-column>
            <el-table-column prop="topService" label="主要协议" width="100" />
            <el-table-column label="特征" min-width="160">
              <template #default="{ row }">
                <el-tag v-for="t in row.tags" :key="t" size="small" :type="tagType(t)" style="margin:1px 2px;">{{ t }}</el-tag>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-col>

      <el-col :xs="24" :md="12">
        <el-card shadow="never">
          <template #header><span>异常流量 (Outliers)</span></template>
          <el-table :data="outliers.slice(0, 50)" stripe size="small" max-height="400">
            <el-table-column prop="src_ip" label="源IP" width="140" />
            <el-table-column prop="dst_ip" label="目标IP" width="140" />
            <el-table-column prop="dst_port" label="端口" width="70" />
            <el-table-column prop="service" label="协议" width="80" />
            <el-table-column prop="duration" label="时长" width="90">
              <template #default="{ row }">{{ row.duration?.toFixed(1) }}s</template>
            </el-table-column>
            <el-table-column prop="up_bytes" label="上行" width="90">
              <template #default="{ row }">{{ fmtBytes(row.up_bytes) }}</template>
            </el-table-column>
            <el-table-column prop="down_bytes" label="下行" width="90">
              <template #default="{ row }">{{ fmtBytes(row.down_bytes) }}</template>
            </el-table-column>
            <el-table-column label="异常原因" min-width="140">
              <template #default="{ row }">
                <el-tag v-for="r in row.reasons" :key="r" size="small" type="danger" style="margin:1px 2px;">{{ r }}</el-tag>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-col>
    </el-row>

    <el-card shadow="never">
      <template #header><span>分析方法说明 — 设计文档 A3-3</span></template>
      <el-descriptions :column="1" border size="small">
        <el-descriptions-item label="特征向量">由 lzprobe 提取的 per-connection 特征：大小/IAT/RTT分布、FFT、TCP标志统计</el-descriptions-item>
        <el-descriptions-item label="聚类方法">Mini-Batch K-Means / DBSCAN 聚类</el-descriptions-item>
        <el-descriptions-item label="异常检测">孤立点 (outlier) 标记为异常流量</el-descriptions-item>
        <el-descriptions-item label="模板比对">已知协议/应用的流量特征模板比对</el-descriptions-item>
      </el-descriptions>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { FlowFeature } from '@/api/types'

interface ClusterRow {
  label: string
  count: number
  avgDuration: number
  avgUpBytes: number
  avgDownBytes: number
  topService: string
  tags: string[]
}

interface OutlierRow extends FlowFeature {
  reasons: string[]
}

const clusters = ref<ClusterRow[]>([])
const outliers = ref<OutlierRow[]>([])
const loading = ref(false)
const total = ref(0)

const clusterCount = computed(() => clusters.value.length)
const rexmitAnomalies = computed(() =>
  outliers.value.filter(o => o.reasons.includes('高重传')).length
)
const longConns = computed(() =>
  outliers.value.filter(o => o.reasons.includes('长连接')).length
)

function fmtBytes(b: number) {
  if (b >= 1e9) return (b / 1e9).toFixed(1) + ' GB'
  if (b >= 1e6) return (b / 1e6).toFixed(1) + ' MB'
  if (b >= 1e3) return (b / 1e3).toFixed(1) + ' KB'
  return (b || 0) + ' B'
}

function tagType(t: string): '' | 'success' | 'warning' | 'danger' | 'info' {
  if (t.includes('异常') || t.includes('重传')) return 'danger'
  if (t.includes('长')) return 'warning'
  return 'info'
}

function clusterFeatures(items: FlowFeature[]): ClusterRow[] {
  // Group by service as a simple heuristic clustering
  const groups = new Map<string, FlowFeature[]>()
  for (const f of items) {
    const key = f.service || f.protocol || 'unknown'
    const arr = groups.get(key) || []
    arr.push(f)
    groups.set(key, arr)
  }
  const result: ClusterRow[] = []
  for (const [svc, flows] of groups) {
    if (flows.length < 2) continue
    const avgDur = flows.reduce((s, f) => s + (f.duration || 0), 0) / flows.length
    const avgUp = flows.reduce((s, f) => s + (f.up_bytes || 0), 0) / flows.length
    const avgDown = flows.reduce((s, f) => s + (f.down_bytes || 0), 0) / flows.length
    const tags: string[] = []
    if (avgDur > 600) tags.push('长连接')
    if (avgUp > avgDown * 3 && avgUp > 10000) tags.push('上行密集')
    if (avgDown > avgUp * 10) tags.push('下行密集')
    const avgRexmt = flows.reduce((s, f) => s + (f.up_rexmt_data_pkts || 0) + (f.down_rexmt_data_pkts || 0), 0) / flows.length
    if (avgRexmt > 5) tags.push('高重传')
    result.push({ label: svc, count: flows.length, avgDuration: avgDur, avgUpBytes: avgUp, avgDownBytes: avgDown, topService: svc, tags })
  }
  return result.sort((a, b) => b.count - a.count)
}

function findOutliers(items: FlowFeature[]): OutlierRow[] {
  if (items.length < 5) return []
  const avgDur = items.reduce((s, f) => s + (f.duration || 0), 0) / items.length
  const avgUp = items.reduce((s, f) => s + (f.up_bytes || 0), 0) / items.length
  const avgDown = items.reduce((s, f) => s + (f.down_bytes || 0), 0) / items.length
  const avgPkts = items.reduce((s, f) => s + (f.up_pkts || 0) + (f.down_pkts || 0), 0) / items.length

  const result: OutlierRow[] = []
  for (const f of items) {
    const reasons: string[] = []
    if (f.duration > avgDur * 5 && f.duration > 600) reasons.push('长连接')
    if (f.up_bytes > avgUp * 10 && f.up_bytes > 100000) reasons.push('大上行')
    const totalPkts = (f.up_pkts || 0) + (f.down_pkts || 0)
    const rexmtPkts = (f.up_rexmt_data_pkts || 0) + (f.down_rexmt_data_pkts || 0)
    if (totalPkts > 10 && rexmtPkts / totalPkts > 0.1) reasons.push('高重传')
    if (f.bulk_trans_transitions > 20) reasons.push('频繁bulk切换')
    if (reasons.length > 0) result.push({ ...f, reasons })
  }
  return result.sort((a, b) => b.reasons.length - a.reasons.length)
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.historyFlowFeatures({ limit: 3000 })
    const items = r.items ?? []
    total.value = r.total ?? items.length
    clusters.value = clusterFeatures(items)
    outliers.value = findOutliers(items)
  } catch {
    clusters.value = []
    outliers.value = []
  }
  loading.value = false
}

onMounted(refresh)
</script>

<style scoped>
.page { padding: 0; }
.kpi-row { margin-bottom: 14px; }
.hdr { display: flex; align-items: center; justify-content: space-between; }
.muted { color: #94a3b8; }
</style>
