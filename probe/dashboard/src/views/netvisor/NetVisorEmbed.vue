<template>
  <div class="nv-embed">
    <iframe
      ref="frame"
      :src="iframeSrc"
      class="nv-frame"
      frameborder="0"
      allowfullscreen
      @load="onLoad"
    />
    <div v-if="loading" class="nv-loading">
      <el-icon class="is-loading" :size="32"><Loading /></el-icon>
      <span>加载 NetVisor…</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch, nextTick } from 'vue'
import { useRoute } from 'vue-router'
import { Loading } from '@element-plus/icons-vue'

const route = useRoute()
const frame = ref<HTMLIFrameElement | null>(null)
const loading = ref(true)

// Proxy serves the full NetVisor UI at /api/nv/
const iframeSrc = '/api/nv/'

// Derive the NetVisor page name from the Vue route path.
// e.g. /nv/traffic-overview → "traffic-overview"
function currentPage(): string {
  const path = route.path // e.g. "/nv/traffic-overview"
  return path.replace(/^\/nv\//, '')
}

// After iframe loads, navigate to the correct page via postMessage.
function onLoad() {
  loading.value = false
  // Small delay to let the NetVisor JS initialize.
  setTimeout(() => navigateToPage(), 100)
}

function navigateToPage() {
  const page = currentPage()
  if (!page || !frame.value?.contentWindow) return
  frame.value.contentWindow.postMessage(
    { type: 'nv:navigate', page },
    '*'
  )
}

// When the SiteGuard route changes (user clicks sidebar),
// tell the embedded NetVisor to switch pages.
watch(() => route.path, () => {
  if (!route.path.startsWith('/nv/')) return
  nextTick(() => navigateToPage())
})
</script>

<style scoped>
.nv-embed {
  position: relative;
  width: 100%;
  height: calc(100vh - 48px);
  overflow: hidden;
}
.nv-frame {
  width: 100%;
  height: 100%;
  border: none;
}
.nv-loading {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  background: var(--el-bg-color);
  color: var(--el-text-color-secondary);
  font-size: 14px;
}
</style>
