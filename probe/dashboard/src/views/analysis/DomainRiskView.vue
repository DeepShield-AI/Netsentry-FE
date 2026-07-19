<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="6">
        <StatCard label="评估域名" :value="String(results.length)" tone="#8b5cf6" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="高风险" :value="String(highRisk)" tone="#ef4444" sub="risk_score ≥ 0.7" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="中等风险" :value="String(medRisk)" tone="#f59e0b" sub="0.4 ≤ risk_score < 0.7" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="IOC匹配" :value="String(iocMatched)" tone="#dc2626" />
      </el-col>
    </el-row>

    <el-card shadow="never">
      <template #header>
        <div class="hdr">
          <span>域名风险评估</span>
          <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
        </div>
      </template>
      <el-table :data="results" stripe size="small" max-height="600" v-loading="loading" :default-sort="{ prop: 'risk_score', order: 'descending' }">
        <el-table-column prop="domain" label="域名" min-width="200" show-overflow-tooltip />
        <el-table-column prop="risk_score" label="风险评分" width="120" sortable>
          <template #default="{ row }">
            <el-progress
              :percentage="Math.round(row.risk_score * 100)"
              :color="riskColor(row.risk_score)"
              :stroke-width="14"
              :text-inside="true"
              style="width: 100px"
            />
          </template>
        </el-table-column>
        <el-table-column prop="dga_score" label="DGA评分" width="100" sortable>
          <template #default="{ row }">
            <span :style="{ color: row.dga_score >= 0.5 ? '#ef4444' : '#94a3b8' }">{{ (row.dga_score * 100).toFixed(0) }}%</span>
          </template>
        </el-table-column>
        <el-table-column prop="ioc_matched" label="IOC匹配" width="90" sortable>
          <template #default="{ row }">
            <el-tag v-if="row.ioc_matched" type="danger" size="small">是</el-tag>
            <span v-else class="muted">否</span>
          </template>
        </el-table-column>
        <el-table-column prop="client_count" label="客户端数" width="100" sortable />
        <el-table-column prop="query_count" label="查询次数" width="100" sortable />
        <el-table-column prop="timestamp" label="评估时间" width="170">
          <template #default="{ row }">{{ fmtTime(row.timestamp) }}</template>
        </el-table-column>
        <el-table-column label="评分因素" min-width="200">
          <template #default="{ row }">
            <el-popover v-if="row.factors" trigger="hover" width="300">
              <template #reference>
                <el-button link type="primary" size="small">查看详情</el-button>
              </template>
              <pre class="factors-pre">{{ formatFactors(row.factors) }}</pre>
            </el-popover>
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
import type { DomainRiskScore } from '@/api/types'

const results = ref<DomainRiskScore[]>([])
const loading = ref(false)

const highRisk = computed(() => results.value.filter(r => r.risk_score >= 0.7).length)
const medRisk = computed(() => results.value.filter(r => r.risk_score >= 0.4 && r.risk_score < 0.7).length)
const iocMatched = computed(() => results.value.filter(r => r.ioc_matched > 0).length)

function riskColor(s: number) {
  if (s >= 0.7) return '#ef4444'
  if (s >= 0.4) return '#f59e0b'
  return '#22c55e'
}

function fmtTime(ts: string) {
  if (!ts) return '—'
  const d = new Date(ts)
  return d.toLocaleString('zh-CN', { hour12: false })
}

function formatFactors(f: string) {
  try { return JSON.stringify(JSON.parse(f), null, 2) } catch { return f }
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.analysisDomainRisk()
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
.factors-pre { font-size: 11px; max-height: 300px; overflow: auto; margin: 0; white-space: pre-wrap; }
</style>
