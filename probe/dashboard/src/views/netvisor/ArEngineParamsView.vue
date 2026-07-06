<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>引擎参数</span></div></template>
      <el-empty description="引擎参数配置 — 开发中">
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
