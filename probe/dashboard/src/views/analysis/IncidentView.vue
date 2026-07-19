<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="6">
        <StatCard label="安全事件" :value="String(results.length)" tone="#ef4444" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="严重" :value="String(bySeverity('critical'))" tone="#dc2626" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="高危" :value="String(bySeverity('high'))" tone="#ef4444" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="中等" :value="String(bySeverity('medium'))" tone="#f59e0b" />
      </el-col>
    </el-row>

    <el-card shadow="never">
      <template #header>
        <div class="hdr">
          <span>安全事件（攻击链关联）</span>
          <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
        </div>
      </template>
      <el-table :data="results" stripe size="small" max-height="600" v-loading="loading" :default-sort="{ prop: 'score', order: 'descending' }">
        <el-table-column prop="incident_id" label="事件ID" width="100" />
        <el-table-column prop="severity" label="严重度" width="90" sortable>
          <template #default="{ row }">
            <el-tag :type="sevType(row.severity)" size="small">{{ sevLabel(row.severity) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="score" label="评分" width="80" sortable>
          <template #default="{ row }">
            <span :style="{ color: scoreColor(row.score), fontWeight: 600 }">{{ (row.score * 100).toFixed(0) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="Kill-Chain阶段" min-width="200">
          <template #default="{ row }">
            <el-tag v-for="s in (row.kill_chain_stages || [])" :key="s" size="small" type="warning" style="margin: 1px 2px;">{{ s }}</el-tag>
            <span v-if="!row.kill_chain_stages?.length" class="muted">—</span>
          </template>
        </el-table-column>
        <el-table-column label="源IP" width="150">
          <template #default="{ row }">
            <span v-if="row.involved_src_ips?.length">{{ row.involved_src_ips.slice(0, 2).join(', ') }}<span v-if="row.involved_src_ips.length > 2" class="muted"> +{{ row.involved_src_ips.length - 2 }}</span></span>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
        <el-table-column label="目标IP" width="150">
          <template #default="{ row }">
            <span v-if="row.involved_dst_ips?.length">{{ row.involved_dst_ips.slice(0, 2).join(', ') }}<span v-if="row.involved_dst_ips.length > 2" class="muted"> +{{ row.involved_dst_ips.length - 2 }}</span></span>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
        <el-table-column label="涉及域名" width="180">
          <template #default="{ row }">
            <span v-if="row.involved_domains?.length">{{ row.involved_domains.slice(0, 2).join(', ') }}<span v-if="row.involved_domains.length > 2" class="muted"> +{{ row.involved_domains.length - 2 }}</span></span>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
        <el-table-column prop="summary" label="摘要" min-width="250" show-overflow-tooltip />
        <el-table-column prop="created_at" label="创建时间" width="170">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { IncidentChain } from '@/api/types'

const results = ref<IncidentChain[]>([])
const loading = ref(false)

function bySeverity(s: string) { return results.value.filter(r => r.severity === s).length }

function sevType(s: string): '' | 'success' | 'warning' | 'danger' | 'info' {
  const m: Record<string, '' | 'success' | 'warning' | 'danger' | 'info'> = { critical: 'danger', high: 'danger', medium: 'warning', low: 'info' }
  return m[s] ?? 'info'
}
function sevLabel(s: string) {
  const m: Record<string, string> = { critical: '严重', high: '高危', medium: '中等', low: '低危' }
  return m[s] ?? s
}
function scoreColor(s: number) {
  if (s >= 0.8) return '#ef4444'
  if (s >= 0.5) return '#f59e0b'
  return '#22c55e'
}
function fmtTime(ts: string) {
  if (!ts) return '—'
  return new Date(ts).toLocaleString('zh-CN', { hour12: false })
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.analysisIncidents()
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
</style>
