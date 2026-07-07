<template>
  <div class="page">
    <el-tabs v-model="activeTab" type="border-card" class="layer-tabs">
      <el-tab-pane label="链路层" name="link">
        <LinkLayerView v-if="activeTab === 'link'" />
      </el-tab-pane>
      <el-tab-pane label="网络层" name="network">
        <NetworkLayerView v-if="activeTab === 'network'" />
      </el-tab-pane>
      <el-tab-pane label="传输层" name="transport">
        <TransportLayerView v-if="activeTab === 'transport'" />
      </el-tab-pane>
      <el-tab-pane label="应用层" name="application">
        <ApplicationLayerView v-if="activeTab === 'application'" />
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import LinkLayerView from './LinkLayerView.vue'
import NetworkLayerView from './NetworkLayerView.vue'
import TransportLayerView from './TransportLayerView.vue'
import ApplicationLayerView from './ApplicationLayerView.vue'

const route = useRoute()
const router = useRouter()

// Map old route paths to tab names for backward compat.
const pathToTab: Record<string, string> = {
  '/protocol/link': 'link',
  '/protocol/network': 'network',
  '/protocol/transport': 'transport',
  '/protocol/application': 'application',
}

const defaultTab = () => pathToTab[route.path] || (route.query.tab as string) || 'link'
const activeTab = ref(defaultTab())

watch(activeTab, (tab) => {
  // Update URL query without navigation to keep state bookmarkable.
  router.replace({ path: '/nv/pq-layer-stats', query: { tab } })
})

// If navigated directly to /protocol/X, pick the right tab.
watch(() => route.path, (p) => {
  if (pathToTab[p]) {
    activeTab.value = pathToTab[p]
  }
})
</script>

<style scoped>
.layer-tabs {
  border: none;
  background: transparent;
}
.layer-tabs :deep(.el-tabs__content) {
  padding: 0;
}
.layer-tabs :deep(.el-tab-pane .page) {
  padding: 0;
}
</style>
