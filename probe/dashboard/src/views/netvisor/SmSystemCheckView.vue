<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>系统检测</span></div></template>
      <el-empty description="系统检测管理 — 开发中">
        <template #image><el-icon :size="64" color="#c0c4cc"><Setting /></el-icon></template>
      </el-empty>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { Setting } from '@element-plus/icons-vue'
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
</style>
