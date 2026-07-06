<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>DNS审计</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-table :data="items" stripe size="small" max-height="600">
        <el-table-column type="index" width="50" />
        <el-table-column prop="domain" label="域名" min-width="220" show-overflow-tooltip />
        <el-table-column prop="query_type" label="类型" width="70" />
        <el-table-column prop="response" label="应答" min-width="160" show-overflow-tooltip />
        <el-table-column prop="src_ip" label="源IP" min-width="120" />
        <el-table-column prop="dst_ip" label="DNS服务器" min-width="120" />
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

async function load() {
  loading.value = true
  try {
    const data = await fetch('/recent/dns?n=200').then(r => r.json())
    const arr: any[] = Array.isArray(data) ? data : []
    items.value = arr.map(r => ({
      domain: r.domain || r.query || '', query_type: r.query_type || r.type || 'A',
      response: r.response || r.answers?.join(', ') || '', src_ip: r.src_ip || '', dst_ip: r.dst_ip || '',
      time: r.timestamp ? new Date(r.timestamp).toLocaleString('zh-CN') : '',
    }))
  } catch { items.value = [] } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
