<template>
  <el-card shadow="never" class="stat-card">
    <div class="stat-head">
      <span class="stat-label">{{ label }}</span>
      <el-icon v-if="icon" class="stat-icon" :style="{ color: tone }">
        <component :is="icon" />
      </el-icon>
    </div>
    <div class="stat-value mono" :style="tone ? { color: tone } : {}">{{ value }}</div>
    <div v-if="sub" class="stat-sub muted">{{ sub }}</div>
  </el-card>
</template>

<script setup lang="ts">
defineProps<{
  label: string
  value: string
  sub?: string
  icon?: unknown
  tone?: string
}>()
</script>

<style scoped>
.stat-card {
  border-radius: var(--sg-card-radius);
  border: 1px solid var(--el-border-color-light);
}
.stat-card :deep(.el-card__body) {
  padding: 14px 16px;
}
.stat-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.stat-label {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  text-transform: uppercase;
  letter-spacing: 0.4px;
}
.stat-icon {
  font-size: 16px;
  opacity: 0.85;
}
.stat-value {
  font-size: 22px;
  font-weight: 600;
  margin-top: 6px;
  color: var(--el-text-color-primary);
}
.stat-sub {
  margin-top: 4px;
  font-size: 12px;
}
</style>
