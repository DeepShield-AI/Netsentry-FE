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

// Derive the NetVisor page name from the Vue route path.
function currentPage(): string {
  return route.path.replace(/^\/nv\//, '')
}

// Iframe src includes hash for the initial page.
// Use a static ref so it doesn't re-trigger on every route change.
const iframeSrc = ref('/api/nv/#' + currentPage())

function onLoad() {
  loading.value = false
  // Retry postMessage several times to handle JS init timing.
  let n = 0
  const retry = () => {
    sendNav()
    if (++n < 8) setTimeout(retry, 500)
  }
  setTimeout(retry, 200)
}

function sendNav() {
  const page = currentPage()
  if (!page || !frame.value?.contentWindow) return
  frame.value.contentWindow.postMessage({ type: 'nv:navigate', page }, '*')
}

// When the route changes, send postMessage to switch pages in the iframe.
watch(() => route.path, () => {
  if (!route.path.startsWith('/nv/')) return
  nextTick(() => sendNav())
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
