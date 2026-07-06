<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>会话流量</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-table :data="items" stripe size="small" max-height="600">
        <el-table-column type="index" width="50" />
        <el-table-column prop="src" label="源地址" min-width="140" show-overflow-tooltip />
        <el-table-column prop="dst" label="目的地址" min-width="140" show-overflow-tooltip />
        <el-table-column prop="protocol" label="协议" width="80" />
        <el-table-column prop="bytes" label="流量" sortable min-width="100">
          <template #default="{ row }">{{ fmtBytes(row.bytes || 0) }}</template>
        </el-table-column>
        <el-table-column prop="packets" label="包数" sortable min-width="80">
          <template #default="{ row }">{{ fmtNum(row.packets || 0) }}</template>
        </el-table-column>
        <el-table-column prop="time" label="时间" min-width="150" />
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { fmtBytes, fmtNum } from './api'

const loading = ref(false)
const items = ref<any[]>([])

async function load() {
  loading.value = true
  try {
    const data = await fetch('/recent/flows?n=200').then(r => r.json())
    const arr: any[] = Array.isArray(data) ? data : []
    items.value = arr.map(f => ({
      src: f.src_ip ? `${f.src_ip}:${f.src_port || ''}` : '', dst: f.dst_ip ? `${f.dst_ip}:${f.dst_port || ''}` : '',
      protocol: f.protocol || f.app_protocol || '', bytes: f.bytes || 0, packets: f.packets || 0,
      time: f.timestamp ? new Date(f.timestamp).toLocaleString('zh-CN') : '',
    }))
  } catch { items.value = [] } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
