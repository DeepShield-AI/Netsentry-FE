<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>系统告警</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-table :data="alerts" stripe size="small" max-height="600">
        <el-table-column prop="severity" label="级别" width="80">
          <template #default="{ row }"><el-tag :type="sevType(row.severity)" size="small">{{ row.severity }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="rule_name" label="规则" min-width="140" />
        <el-table-column prop="message" label="详情" min-width="240" show-overflow-tooltip />
        <el-table-column prop="source_ip" label="源IP" min-width="120" />
        <el-table-column prop="created_at" label="时间" min-width="150">
          <template #default="{ row }">{{ row.created_at ? new Date(row.created_at).toLocaleString('zh-CN') : '-' }}</template>
        </el-table-column>
        <el-table-column prop="acknowledged" label="状态" width="80">
          <template #default="{ row }"><el-tag :type="row.acknowledged ? 'info' : 'warning'" size="small">{{ row.acknowledged ? '已确认' : '待处理' }}</el-tag></template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { nvGet } from './api'

const loading = ref(false)
const alerts = ref<any[]>([])

function sevType(s: string) {
  if (s === 'critical' || s === 'high') return 'danger'
  if (s === 'medium' || s === 'warning') return 'warning'
  return 'info'
}

async function load() {
  loading.value = true
  try {
    const data = await nvGet('/api/system-alerts')
    alerts.value = data?.items || []
  } catch { alerts.value = [] } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
