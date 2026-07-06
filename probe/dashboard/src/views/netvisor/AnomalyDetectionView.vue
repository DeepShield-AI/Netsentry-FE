<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>异常检测 (MAZU)</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-row :gutter="16" class="kpi-row">
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">引擎状态</div><div class="kpi-value">{{ status.enabled ? '运行中' : '未启用' }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">分析窗口</div><div class="kpi-value">{{ status.window || '-' }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">异常数</div><div class="kpi-value">{{ anomalies.length }}</div></div></el-col>
        <el-col :span="6"><div class="kpi-card"><div class="kpi-label">最后检测</div><div class="kpi-value">{{ status.lastCheck || '-' }}</div></div></el-col>
      </el-row>
      <el-table :data="anomalies" stripe size="small" max-height="400">
        <el-table-column type="index" width="50" />
        <el-table-column prop="level" label="级别" width="80">
          <template #default="{ row }"><el-tag :type="row.level === 'high' ? 'danger' : row.level === 'medium' ? 'warning' : 'info'" size="small">{{ row.level }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="type" label="类型" min-width="140" />
        <el-table-column prop="message" label="详情" min-width="260" show-overflow-tooltip />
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
const status = ref<any>({ enabled: false, window: '', lastCheck: '' })
const anomalies = ref<any[]>([])

async function load() {
  loading.value = true
  try {
    const [mazu, alerts] = await Promise.all([
      fetch('/mazu/status').then(r => r.json()).catch(() => ({ enabled: false })),
      fetch('/recent/alerts?n=100').then(r => r.json()).catch(() => []),
    ])
    status.value = {
      enabled: mazu?.enabled || false,
      window: mazu?.last_summary?.window_sec ? mazu.last_summary.window_sec + 's' : '-',
      lastCheck: mazu?.last_summary?.timestamp ? new Date(mazu.last_summary.timestamp).toLocaleTimeString('zh-CN') : '-',
    }
    const arr: any[] = Array.isArray(alerts) ? alerts : []
    anomalies.value = arr.map(a => ({
      level: a.level || a.severity || 'info',
      type: a.rule_name || a.type || 'anomaly',
      message: a.message || a.detail || '',
      src_ip: a.src_ip || '',
      time: a.timestamp ? new Date(a.timestamp).toLocaleString('zh-CN') : '',
    }))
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
