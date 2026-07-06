<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>报文搜索</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-table :data="items" stripe size="small" max-height="600">
        <el-table-column type="index" width="50" />
        <el-table-column prop="time" label="时间" min-width="140" show-overflow-tooltip />
        <el-table-column prop="src" label="源地址" min-width="130" show-overflow-tooltip />
        <el-table-column prop="dst" label="目的地址" min-width="130" show-overflow-tooltip />
        <el-table-column prop="protocol" label="协议" min-width="80" show-overflow-tooltip />
        <el-table-column prop="length" label="长度" min-width="70" sortable show-overflow-tooltip />
        <el-table-column prop="info" label="信息" min-width="200" show-overflow-tooltip />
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
    const data = await fetch('/recent/flows?n=200').then(r => r.json())
    const arr: any[] = Array.isArray(data) ? data : []
    items.value = arr.map(f => ({
      time: f.timestamp ? new Date(f.timestamp).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', fractionalSecondDigits: 3 }) : '',
      src: f.src_ip || '', dst: f.dst_ip || '', protocol: f.protocol || f.app_protocol || '',
      length: f.bytes || 0, info: f.info || f.app_protocol || '',
    }))
  } catch { items.value = [] } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
