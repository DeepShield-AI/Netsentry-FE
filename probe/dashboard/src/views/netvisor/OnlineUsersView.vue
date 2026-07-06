<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>在线用户</span>
        <el-button size="small" :icon="Refresh" circle @click="load" :loading="loading" /></div></template>
      <el-table :data="users" stripe size="small" max-height="600">
        <el-table-column prop="ip" label="IP地址" min-width="130" />
        <el-table-column prop="mac" label="MAC地址" min-width="140" />
        <el-table-column prop="user_id" label="用户标识" min-width="100" />
        <el-table-column prop="connections" label="连接数" sortable min-width="80" />
        <el-table-column prop="upload" label="上行流量" sortable min-width="100">
          <template #default="{ row }">{{ fmtBytes(row.upload || 0) }}</template>
        </el-table-column>
        <el-table-column prop="download" label="下行流量" sortable min-width="100">
          <template #default="{ row }">{{ fmtBytes(row.download || 0) }}</template>
        </el-table-column>
        <el-table-column prop="last_seen" label="最后活动" min-width="140">
          <template #default="{ row }">{{ row.last_seen ? new Date(row.last_seen * 1000).toLocaleString('zh-CN') : '-' }}</template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { fmtBytes } from './api'

const loading = ref(false)
const users = ref<any[]>([])

async function load() {
  loading.value = true
  try {
    const data = await fetch('/traffic/online-users').then(r => r.json())
    const arr: any[] = Array.isArray(data) ? data : []
    users.value = arr.map(u => ({
      ip: u.ip, mac: u.mac || '', user_id: u.hostname || '-',
      connections: u.sessions || 0, upload: u.bytes || 0, download: 0,
      last_seen: u.last_seen ? new Date(u.last_seen).getTime() / 1000 : 0,
    }))
  } catch { users.value = [] } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
