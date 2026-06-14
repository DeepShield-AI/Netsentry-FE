<template>
  <div class="conn-badge" :class="cls">
    <span class="dot"></span>
    <span class="label">{{ label }}</span>
    <el-tooltip v-if="store.lastError" :content="store.lastError" placement="right">
      <el-icon class="info"><WarningFilled /></el-icon>
    </el-tooltip>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useProbeStore } from '@/stores/probe'

const store = useProbeStore()

const label = computed(() => {
  switch (store.connState) {
    case 'connected':
      return 'Connected'
    case 'connecting':
      return 'Connecting…'
    case 'error':
      return 'Disconnected'
    default:
      return 'Idle'
  }
})

const cls = computed(() => `state-${store.connState}`)
</script>

<style scoped>
.conn-badge {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: var(--sg-sidebar-fg-muted);
}
.dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #6b7280;
  flex-shrink: 0;
}
.state-connected .dot {
  background: #22c55e;
  box-shadow: 0 0 6px #22c55e;
}
.state-connecting .dot {
  background: #fbbf24;
  animation: pulse 1.2s infinite;
}
.state-error .dot {
  background: #ef4444;
}
.state-connected .label {
  color: #d1d5db;
}
.state-error .label {
  color: #fca5a5;
}
.info {
  font-size: 14px;
  color: #fbbf24;
  cursor: help;
}
@keyframes pulse {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.5;
  }
}
</style>
