<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>报文搜索</span></div></template>
      <el-table :data="items" stripe size="small" max-height="600">
        <el-table-column prop="time" label="时间" min-width="140"  show-overflow-tooltip />
        <el-table-column prop="src" label="源地址" min-width="130"  show-overflow-tooltip />
        <el-table-column prop="dst" label="目的地址" min-width="130"  show-overflow-tooltip />
        <el-table-column prop="protocol" label="协议" min-width="80"  show-overflow-tooltip />
        <el-table-column prop="length" label="长度" min-width="70" sortable show-overflow-tooltip />
        <el-table-column prop="info" label="信息" min-width="200"  show-overflow-tooltip />
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'

const items = ref([
  { time: '10:05:23.456', src: '192.168.1.100', dst: '8.8.8.8', protocol: 'DNS', length: 72, info: 'Standard query A www.example.com' },
  { time: '10:05:23.512', src: '8.8.8.8', dst: '192.168.1.100', protocol: 'DNS', length: 88, info: 'Standard response A 93.184.216.34' },
])
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
