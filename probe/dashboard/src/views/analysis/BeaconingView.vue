<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="6">
        <StatCard label="检出总数" :value="String(results.length)" tone="#f59e0b" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="高置信度" :value="String(highConf)" tone="#ef4444" sub="score ≥ 0.8" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="涉及源IP" :value="String(uniqueSrcIps)" tone="#8b5cf6" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="涉及目标" :value="String(uniqueDstIps)" tone="#2563eb" />
      </el-col>
    </el-row>

    <el-card shadow="never">
      <template #header>
        <div class="hdr">
          <span>心跳（Beaconing）检测结果</span>
          <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
        </div>
      </template>
      <el-table :data="results" stripe size="small" max-height="600" v-loading="loading" default-sort="{ prop: 'score', order: 'descending' }">
        <el-table-column prop="src_ip" label="源IP" width="150" />
        <el-table-column prop="dst_ip" label="目标IP" width="150" />
        <el-table-column prop="dst_port" label="目标端口" width="90" />
        <el-table-column prop="score" label="置信度" width="100" sortable>
          <template #default="{ row }">
            <span :style="{ color: scoreColor(row.score), fontWeight: 600 }">{{ (row.score * 100).toFixed(0) }}%</span>
          </template>
        </el-table-column>
        <el-table-column prop="conn_count" label="连接数" width="90" sortable />
        <el-table-column prop="avg_gap_sec" label="平均间隔(秒)" width="120" sortable>
          <template #default="{ row }">{{ row.avg_gap_sec.toFixed(1) }}</template>
        </el-table-column>
        <el-table-column prop="stddev_sec" label="标准差(秒)" width="110">
          <template #default="{ row }">{{ row.stddev_sec.toFixed(2) }}</template>
        </el-table-column>
        <el-table-column prop="jitter" label="抖动率" width="100" sortable>
          <template #default="{ row }">
            <span :style="{ color: row.jitter < 0.1 ? '#ef4444' : row.jitter < 0.3 ? '#f59e0b' : '#22c55e' }">
              {{ (row.jitter * 100).toFixed(1) }}%
            </span>
          </template>
        </el-table-column>
        <el-table-column label="风险评估" min-width="200">
          <template #default="{ row }">
            <el-progress
              :percentage="Math.round(row.score * 100)"
              :color="progressColor(row.score)"
              :stroke-width="14"
              :text-inside="true"
              style="width: 160px"
            />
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
import type { BeaconingResult } from '@/api/types'

const results = ref<BeaconingResult[]>([])
const loading = ref(false)

const highConf = computed(() => results.value.filter(r => r.score >= 0.8).length)
const uniqueSrcIps = computed(() => new Set(results.value.map(r => r.src_ip)).size)
const uniqueDstIps = computed(() => new Set(results.value.map(r => r.dst_ip)).size)

function scoreColor(s: number) {
  if (s >= 0.8) return '#ef4444'
  if (s >= 0.5) return '#f59e0b'
  return '#22c55e'
}

function progressColor(s: number) {
  if (s >= 0.8) return '#ef4444'
  if (s >= 0.5) return '#f59e0b'
  return '#22c55e'
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.analysisBeaconing()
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
</style>
