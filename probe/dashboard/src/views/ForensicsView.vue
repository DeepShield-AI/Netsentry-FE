<template>
  <div class="forensics">
    <el-tabs v-model="tab" class="forensics-tabs" @tab-change="onTabChange">
      <el-tab-pane name="hunt">
        <template #label>
          <span class="tab-label"><el-icon><Aim /></el-icon> 取证检索</span>
        </template>
        <HuntView />
      </el-tab-pane>
      <el-tab-pane name="storage">
        <template #label>
          <span class="tab-label"><el-icon><FolderOpened /></el-icon> 存储与段文件</span>
        </template>
        <TrafficStorageView />
      </el-tab-pane>
      <el-tab-pane name="features">
        <template #label>
          <span class="tab-label"><el-icon><Histogram /></el-icon> 流特征</span>
        </template>
        <FlowFeaturesView />
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Aim, FolderOpened, Histogram } from '@element-plus/icons-vue'
import HuntView from '@/views/HuntView.vue'
import TrafficStorageView from '@/views/TrafficStorageView.vue'
import FlowFeaturesView from '@/views/FlowFeaturesView.vue'

// Search-first (Arkime Sessions-style): the forensic Hunt tab is the default
// workhorse; storage status/segments is the secondary admin tab. The active
// tab is mirrored to the `?tab=` query so links/redirects can deep-link it.
const route = useRoute()
const router = useRouter()

type TabName = 'hunt' | 'storage' | 'features'
const validTab = (v: unknown): v is TabName => v === 'hunt' || v === 'storage' || v === 'features'
const tab = ref<TabName>(validTab(route.query.tab) ? route.query.tab : 'hunt')

function onTabChange(name: string | number) {
  if (String(name) !== String(route.query.tab)) {
    void router.replace({ query: { ...route.query, tab: String(name) } })
  }
}

watch(
  () => route.query.tab,
  (v) => {
    if (validTab(v) && v !== tab.value) tab.value = v
  },
)
</script>

<style scoped>
.forensics-tabs :deep(.el-tabs__header) { margin-bottom: 12px; }
.tab-label { display: inline-flex; align-items: center; gap: 6px; }
</style>
