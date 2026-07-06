<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>威胁情报</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-row :gutter="16" class="kpi-row">
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">情报源</div><div class="kpi-value">{{ sources.length }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">IOC 总数</div><div class="kpi-value">{{ fmtNum(totalIoc) }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">今日命中</div><div class="kpi-value">{{ hitsToday }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">命中用户</div><div class="kpi-value">{{ hitUsers }}</div></div></el-col>
      </el-row>
      <el-table :data="sources" stripe size="small" max-height="400">
        <el-table-column prop="label" label="情报源" min-width="120" />
        <el-table-column prop="name" label="标识" min-width="180" />
        <el-table-column prop="ioc_count" label="IOC数量" sortable min-width="100">
          <template #default="{ row }">{{ fmtNum(row.ioc_count || 0) }}</template>
        </el-table-column>
        <el-table-column prop="enabled" label="状态" min-width="80">
          <template #default="{ row }"><el-tag :type="row.enabled ? 'success' : 'info'" size="small">{{ row.enabled ? '启用' : '禁用' }}</el-tag></template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { fmtNum } from './api'

const loading = ref(false)
const sources = ref<any[]>([])
const totalIoc = ref(0)
const hitsToday = ref(0)
const hitUsers = ref(0)

async function load() {
  loading.value = true
  try {
    const data = await fetch('/intel/hits').then(r => r.json())
    const hits: any[] = data?.hits || []
    // Group by source to build sources table
    const srcMap: Record<string, { label: string; name: string; ioc_count: number; enabled: boolean }> = {}
    hits.forEach(h => {
      const src = h.source || 'unknown'
      if (!srcMap[src]) srcMap[src] = { label: src, name: src, ioc_count: 0, enabled: data?.enabled || false }
      srcMap[src].ioc_count++
    })
    sources.value = Object.values(srcMap).sort((a, b) => b.ioc_count - a.ioc_count)
    totalIoc.value = hits.length
    hitsToday.value = hits.length
    const userSet = new Set(hits.map(h => h.ip || h.src_ip || '').filter(Boolean))
    hitUsers.value = userSet.size
  } catch { /* silent */ } finally { loading.value = false }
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
