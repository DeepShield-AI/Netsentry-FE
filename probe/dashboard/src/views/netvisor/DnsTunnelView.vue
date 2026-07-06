<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>DNS隧道检测</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-row :gutter="16" class="kpi-row">
        <el-col :span="8"><div class="kpi-card"><div class="kpi-label">DNS查询总数</div><div class="kpi-value">{{ totalQueries }}</div></div></el-col>
        <el-col :span="8"><div class="kpi-card"><div class="kpi-label">可疑长域名</div><div class="kpi-value" style="color:#ee6666">{{ suspiciousCount }}</div></div></el-col>
        <el-col :span="8"><div class="kpi-card"><div class="kpi-label">唯一域名数</div><div class="kpi-value">{{ uniqueDomains }}</div></div></el-col>
      </el-row>
      <el-table :data="items" stripe size="small" max-height="400">
        <el-table-column type="index" width="50" />
        <el-table-column prop="domain" label="域名" min-width="280" show-overflow-tooltip />
        <el-table-column prop="length" label="长度" sortable width="70" />
        <el-table-column prop="entropy" label="熵值" sortable width="80" />
        <el-table-column prop="risk" label="风险" width="80">
          <template #default="{ row }"><el-tag :type="row.risk === 'high' ? 'danger' : row.risk === 'medium' ? 'warning' : 'success'" size="small">{{ row.risk === 'high' ? '高' : row.risk === 'medium' ? '中' : '低' }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="src_ip" label="源IP" min-width="120" />
        <el-table-column prop="time" label="时间" min-width="150" />
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { Refresh } from '@element-plus/icons-vue'

const loading = ref(false)
const items = ref<any[]>([])
const totalQueries = ref(0)
const suspiciousCount = ref(0)
const uniqueDomains = ref(0)

function entropy(s: string) {
  const freq: Record<string, number> = {}
  for (const c of s) freq[c] = (freq[c] || 0) + 1
  let h = 0
  for (const v of Object.values(freq)) { const p = v / s.length; h -= p * Math.log2(p) }
  return +h.toFixed(2)
}

async function load() {
  loading.value = true
  try {
    const data = await fetch('/recent/dns?n=500').then(r => r.json())
    const arr: any[] = Array.isArray(data) ? data : []
    totalQueries.value = arr.length
    const domainSet = new Set(arr.map(r => r.domain || r.query || ''))
    uniqueDomains.value = domainSet.size
    // Flag domains with long labels (potential tunneling)
    const analyzed = arr.map(r => {
      const d = r.domain || r.query || ''
      const e = entropy(d)
      const risk = d.length > 60 || e > 4.0 ? 'high' : d.length > 40 || e > 3.5 ? 'medium' : 'low'
      return { domain: d, length: d.length, entropy: e, risk, src_ip: r.src_ip || '',
        time: r.timestamp ? new Date(r.timestamp).toLocaleString('zh-CN') : '' }
    }).sort((a, b) => b.length - a.length)
    suspiciousCount.value = analyzed.filter(a => a.risk !== 'low').length
    items.value = analyzed
  } catch { items.value = [] } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.kpi-row { margin-bottom: 16px; }
.kpi-card { background: var(--el-fill-color-light); border-radius: 8px; padding: 16px; text-align: center; }
.kpi-label { font-size: 12px; color: var(--el-text-color-secondary); }
.kpi-value { font-size: 20px; font-weight: 600; margin-top: 4px; }
</style>
