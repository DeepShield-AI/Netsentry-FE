<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>Top 连接</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-table :data="items" stripe size="small" max-height="600">
        <el-table-column type="index" width="50" />
        <el-table-column prop="src_ip" label="源IP" min-width="120" />
        <el-table-column prop="dst_ip" label="目的IP" min-width="120" />
        <el-table-column prop="dst_port" label="端口" min-width="70" />
        <el-table-column prop="protocol" label="协议" min-width="80" />
        <el-table-column prop="bytes" label="流量" sortable min-width="100">
          <template #default="{ row }">{{ fmtBytes(row.bytes || 0) }}</template>
        </el-table-column>
        <el-table-column prop="packets" label="包数" sortable min-width="80">
          <template #default="{ row }">{{ fmtNum(row.packets || 0) }}</template>
        </el-table-column>
        <el-table-column prop="duration" label="持续(s)" sortable min-width="80" />
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { nvGet, fmtBytes, fmtNum } from './api'

const loading = ref(false)
const items = ref<any[]>([])

async function load() {
  loading.value = true
  try {
    const data = await nvGet('/api/top-connections')
    items.value = data?.items || []
  } catch { items.value = [] } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
