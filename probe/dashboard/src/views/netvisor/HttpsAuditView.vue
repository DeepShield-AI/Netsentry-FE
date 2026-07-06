<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>HTTPS/TLS审计</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-table :data="items" stripe size="small" max-height="600">
        <el-table-column type="index" width="50" />
        <el-table-column prop="sni" label="SNI" min-width="200" show-overflow-tooltip />
        <el-table-column prop="version" label="TLS版本" width="90" />
        <el-table-column prop="cipher" label="密码套件" min-width="180" show-overflow-tooltip />
        <el-table-column prop="ja3" label="JA3" min-width="140" show-overflow-tooltip />
        <el-table-column prop="src_ip" label="源IP" min-width="120" />
        <el-table-column prop="dst_ip" label="目的IP" min-width="120" />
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
    const data = await fetch('/recent/tls?n=200').then(r => r.json())
    const arr: any[] = Array.isArray(data) ? data : []
    items.value = arr.map(r => ({
      sni: r.sni || r.server_name || '', version: r.version || r.tls_version || '',
      cipher: r.cipher || r.cipher_suite || '', ja3: r.ja3 || r.ja3_hash || '',
      src_ip: r.src_ip || '', dst_ip: r.dst_ip || '',
      time: r.timestamp ? new Date(r.timestamp).toLocaleString('zh-CN') : '',
    }))
  } catch { items.value = [] } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
