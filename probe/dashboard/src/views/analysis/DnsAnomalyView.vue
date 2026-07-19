<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="6">
        <StatCard label="检出总数" :value="String(results.length)" tone="#ef4444" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="DGA聚类" :value="String(byType('dga_cluster'))" tone="#f59e0b" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="NXDOMAIN风暴" :value="String(byType('nxdomain_storm'))" tone="#8b5cf6" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="DNS隧道" :value="String(byType('dns_tunnel'))" tone="#dc2626" />
      </el-col>
    </el-row>

    <el-card shadow="never">
      <template #header>
        <div class="hdr">
          <span>DNS异常检测结果</span>
          <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
        </div>
      </template>
      <el-table :data="filtered" stripe size="small" max-height="600" v-loading="loading">
        <el-table-column prop="client_ip" label="客户端IP" width="150" />
        <el-table-column prop="anomaly_type" label="异常类型" width="160">
          <template #default="{ row }">
            <el-tag :type="typeTag(row.anomaly_type)" size="small">{{ typeLabel(row.anomaly_type) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="score" label="置信度" width="100" sortable>
          <template #default="{ row }">
            <span :style="{ color: scoreColor(row.score), fontWeight: 600 }">{{ (row.score * 100).toFixed(0) }}%</span>
          </template>
        </el-table-column>
        <el-table-column prop="domain_count" label="域名数" width="90" />
        <el-table-column prop="total_queries" label="查询总数" width="100" />
        <el-table-column prop="nx_ratio" label="NX比例" width="90">
          <template #default="{ row }">{{ row.nx_ratio != null ? (row.nx_ratio * 100).toFixed(1) + '%' : '—' }}</template>
        </el-table-column>
        <el-table-column prop="avg_query_len" label="平均查询长度" width="120">
          <template #default="{ row }">{{ row.avg_query_len != null ? row.avg_query_len.toFixed(1) : '—' }}</template>
        </el-table-column>
        <el-table-column label="示例域名" min-width="250">
          <template #default="{ row }">
            <div v-if="row.domains && row.domains.length">
              <el-tag v-for="d in row.domains.slice(0, 3)" :key="d" size="small" type="info" style="margin: 1px 3px;">{{ d }}</el-tag>
              <span v-if="row.domains.length > 3" class="muted small"> +{{ row.domains.length - 3 }}</span>
            </div>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { DNSAnomalyResult } from '@/api/types'

const results = ref<DNSAnomalyResult[]>([])
const loading = ref(false)

const filtered = computed(() => results.value)

function byType(t: string) { return results.value.filter(r => r.anomaly_type === t).length }

function typeLabel(t: string) {
  const map: Record<string, string> = { dga_cluster: 'DGA聚类', nxdomain_storm: 'NXDOMAIN风暴', dns_tunnel: 'DNS隧道' }
  return map[t] ?? t
}
function typeTag(t: string): '' | 'success' | 'warning' | 'danger' | 'info' {
  const map: Record<string, '' | 'success' | 'warning' | 'danger' | 'info'> = { dga_cluster: 'warning', nxdomain_storm: '', dns_tunnel: 'danger' }
  return map[t] ?? 'info'
}
function scoreColor(s: number) {
  if (s >= 0.8) return '#ef4444'
  if (s >= 0.5) return '#f59e0b'
  return '#22c55e'
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.analysisDnsAnomalies()
    results.value = r.results ?? []
  } catch { results.value = [] }
  loading.value = false
}

onMounted(refresh)
</script>

<style scoped>
.page { padding: 0; }
.kpi-row { margin-bottom: 14px; }
.hdr { display: flex; align-items: center; justify-content: space-between; }
.muted { color: #94a3b8; }
.small { font-size: 12px; }
</style>
