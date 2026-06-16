<template>
  <el-container class="layout-root">
    <!-- ── sidebar ───────────────────────────────────────────────────── -->
    <el-aside width="220px" class="sidebar">
      <div class="brand">
        <img src="/favicon.svg" alt="" class="brand-icon" />
        <div class="brand-text">
          <div class="brand-name">SiteGuard</div>
          <div class="brand-sub">探针</div>
        </div>
      </div>

      <el-menu
        :default-active="activeRoute"
        :default-openeds="openedMenus"
        router
        background-color="transparent"
        text-color="var(--sg-sidebar-fg)"
        active-text-color="#fff"
        class="nav-menu"
      >
        <!-- 1. 系统总览 -->
        <el-menu-item index="/">
          <el-icon><Odometer /></el-icon>
          <span>系统总览</span>
        </el-menu-item>

        <!-- 2. 协议解析 -->
        <el-sub-menu index="protocol">
          <template #title>
            <el-icon><Connection /></el-icon>
            <span>协议解析</span>
          </template>
          <el-menu-item index="/protocol/link">链路层</el-menu-item>
          <el-menu-item index="/protocol/network">网络层</el-menu-item>
          <el-menu-item index="/protocol/transport">传输层</el-menu-item>
          <el-menu-item index="/protocol/application">应用层</el-menu-item>
        </el-sub-menu>

        <!-- 3. 事务查看 -->
        <el-sub-menu index="tx">
          <template #title>
            <el-icon><Notebook /></el-icon>
            <span>事务查看</span>
          </template>
          <el-menu-item index="/tx/dns">域名解析</el-menu-item>
          <el-menu-item index="/tx/http">HTTP</el-menu-item>
          <el-menu-item index="/tx/https">HTTPS</el-menu-item>
          <el-menu-item index="/tx/ssh">SSH</el-menu-item>
          <el-menu-item index="/tx/mail">邮件</el-menu-item>
          <el-menu-item index="/tx/database">数据库</el-menu-item>
        </el-sub-menu>

        <!-- 4. VPN 检测 -->
        <el-menu-item index="/vpn">
          <el-icon><Lock /></el-icon>
          <span>VPN 检测</span>
        </el-menu-item>

        <!-- 5. 全流量分析 -->
        <el-menu-item index="/traffic">
          <el-icon><DataLine /></el-icon>
          <span>全流量分析</span>
        </el-menu-item>

        <!-- 5b. 取证检索 + 全流量存储（合并：检索 / 存储 双 Tab） -->
        <el-menu-item index="/traffic/forensics">
          <el-icon><Aim /></el-icon>
          <span>取证检索</span>
        </el-menu-item>

        <!-- 5c. 流特征（lzprobe 离线抽取） -->
        <el-menu-item index="/traffic/flow-features">
          <el-icon><Histogram /></el-icon>
          <span>流特征</span>
        </el-menu-item>

        <!-- 5. 应用识别 -->
        <el-sub-menu index="app">
          <template #title>
            <el-icon><Monitor /></el-icon>
            <span>应用识别</span>
          </template>
          <el-menu-item index="/app/file-transfer">文件传输</el-menu-item>
          <el-menu-item index="/app/video">视频应用</el-menu-item>
          <el-menu-item index="/app/chat">用户聊天</el-menu-item>
        </el-sub-menu>

        <!-- 6. 威胁告警 -->
        <el-menu-item index="/alerts">
          <el-icon><WarningFilled /></el-icon>
          <span>威胁告警</span>
        </el-menu-item>

        <!-- 7. 系统状态 -->
        <el-menu-item index="/status">
          <el-icon><DataBoard /></el-icon>
          <span>系统状态</span>
        </el-menu-item>

        <!-- 8. 运维管理 -->
        <el-sub-menu index="ops">
          <template #title>
            <el-icon><FirstAidKit /></el-icon>
            <span>运维管理</span>
          </template>
          <el-menu-item index="/ops/health">探针健康</el-menu-item>
          <el-menu-item index="/ops/database">数据库健康</el-menu-item>
          <el-menu-item index="/ops/storage">全流量存储</el-menu-item>
        </el-sub-menu>

        <!-- 9. 系统配置 -->
        <el-menu-item index="/config">
          <el-icon><Setting /></el-icon>
          <span>系统配置</span>
        </el-menu-item>

        <!-- 10. 技术文档 -->
        <el-menu-item @click="openDocs">
          <el-icon><Document /></el-icon>
          <span>技术文档</span>
        </el-menu-item>
      </el-menu>

      <div class="sidebar-foot">
        <ConnectionBadge />
      </div>
    </el-aside>

    <!-- ── main panel ────────────────────────────────────────────────── -->
    <el-container>
      <el-header height="48px" class="topbar">
        <div class="topbar-title">
          {{ pageTitle }}
        </div>
        <div class="topbar-right">
          <span v-if="lastUpdateLabel" class="muted topbar-stamp">
            {{ lastUpdateLabel }}
          </span>
          <el-button size="small" :icon="Refresh" @click="store.refresh()">
            刷新
          </el-button>
        </div>
      </el-header>

      <el-main class="main-content">
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </el-main>
    </el-container>
  </el-container>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { Refresh, Document } from '@element-plus/icons-vue'
import { useProbeStore } from '@/stores/probe'
import ConnectionBadge from '@/components/ConnectionBadge.vue'

const route = useRoute()
const store = useProbeStore()

const activeRoute = computed(() => route.path)
const pageTitle = computed(() => (route.meta?.title as string) ?? '')

// Auto-expand the sub-menu that contains the current route.
const openedMenus = computed(() => {
  const p = route.path
  const opened: string[] = []
  if (p.startsWith('/protocol')) opened.push('protocol')
  if (p.startsWith('/tx')) opened.push('tx')
  if (p.startsWith('/app')) opened.push('app')
  if (p.startsWith('/ops')) opened.push('ops')
  return opened
})

// Live "updated 3s ago" label, recomputed once per second.
const nowTick = ref(Date.now())
let tick: number | null = null
onMounted(() => {
  store.startPolling(2000)
  tick = window.setInterval(() => (nowTick.value = Date.now()), 1000)
})
onBeforeUnmount(() => {
  store.stopPolling()
  if (tick != null) window.clearInterval(tick)
})

const lastUpdateLabel = computed(() => {
  if (!store.lastUpdateMs) return ''
  const ageMs = nowTick.value - store.lastUpdateMs
  const s = Math.max(0, Math.round(ageMs / 1000))
  if (s < 1) return '刚刚更新'
  if (s < 60) return `${s} 秒前`
  return `${Math.floor(s / 60)} 分钟前`
})

const openDocs = () => {
  window.open('/site/index.html', '_blank')
}
</script>

<style scoped>
.layout-root {
  height: 100%;
}

.sidebar {
  background: var(--sg-sidebar-bg);
  color: var(--sg-sidebar-fg);
  display: flex;
  flex-direction: column;
}

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 14px 16px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
}
.brand-icon {
  width: 28px;
  height: 28px;
}
.brand-name {
  font-size: 15px;
  font-weight: 700;
  letter-spacing: 0.4px;
  color: #fff;
}
.brand-sub {
  font-size: 11px;
  color: var(--sg-sidebar-fg-muted);
  text-transform: uppercase;
  letter-spacing: 1px;
}

.nav-menu {
  flex: 1;
  border-right: none;
}
.nav-menu :deep(.el-menu-item.is-active) {
  background-color: var(--sg-sidebar-active) !important;
}
.nav-menu :deep(.el-sub-menu__title) {
  color: var(--sg-sidebar-fg) !important;
}
.nav-menu :deep(.el-sub-menu__title:hover) {
  background-color: rgba(255, 255, 255, 0.06) !important;
}
.nav-menu :deep(.el-sub-menu .el-menu) {
  background-color: rgba(0, 0, 0, 0.15) !important;
}
.nav-menu :deep(.el-sub-menu .el-menu .el-menu-item) {
  padding-left: 52px !important;
  font-size: 13px;
  min-width: 0;
}
.nav-menu :deep(.el-sub-menu__icon-arrow) {
  color: var(--sg-sidebar-fg) !important;
}

.sidebar-foot {
  border-top: 1px solid rgba(255, 255, 255, 0.08);
  padding: 12px 16px;
}

.topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  background: #fff;
  border-bottom: 1px solid var(--el-border-color-light);
  padding: 0 20px;
}
.topbar-title {
  font-size: 16px;
  font-weight: 600;
}
.topbar-right {
  display: flex;
  align-items: center;
  gap: 10px;
}
.topbar-stamp {
  font-size: 12px;
}

.main-content {
  background: var(--sg-content-bg);
}

.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.15s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
