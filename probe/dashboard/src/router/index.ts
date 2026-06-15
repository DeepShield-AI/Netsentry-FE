import { createRouter, createWebHashHistory } from 'vue-router'

// Routes are lazy-loaded so the initial bundle stays small.
const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    // ── 1. 系统总览 ──────────────────────────────────────────────────
    {
      path: '/',
      name: 'overview',
      component: () => import('@/views/OverviewView.vue'),
      meta: { title: '系统总览' },
    },

    // ── 2. 协议解析 ──────────────────────────────────────────────────
    {
      path: '/protocol/link',
      name: 'protocol-link',
      component: () => import('@/views/protocol/LinkLayerView.vue'),
      meta: { title: '协议解析 — 链路层' },
    },
    {
      path: '/protocol/network',
      name: 'protocol-network',
      component: () => import('@/views/protocol/NetworkLayerView.vue'),
      meta: { title: '协议解析 — 网络层' },
    },
    {
      path: '/protocol/transport',
      name: 'protocol-transport',
      component: () => import('@/views/protocol/TransportLayerView.vue'),
      meta: { title: '协议解析 — 传输层' },
    },
    {
      path: '/protocol/application',
      name: 'protocol-application',
      component: () => import('@/views/protocol/ApplicationLayerView.vue'),
      meta: { title: '协议解析 — 应用层' },
    },

    // ── 3. 事务查看 ──────────────────────────────────────────────────
    {
      path: '/tx/dns',
      name: 'tx-dns',
      component: () => import('@/views/tx/DnsView.vue'),
      meta: { title: '事务 — 域名解析' },
    },
    {
      path: '/tx/http',
      name: 'tx-http',
      component: () => import('@/views/tx/HttpView.vue'),
      meta: { title: '事务 — HTTP' },
    },
    {
      path: '/tx/https',
      name: 'tx-https',
      component: () => import('@/views/tx/HttpsView.vue'),
      meta: { title: '事务 — HTTPS' },
    },
    {
      path: '/tx/ssh',
      name: 'tx-ssh',
      component: () => import('@/views/tx/SshView.vue'),
      meta: { title: '事务 — SSH' },
    },
    {
      path: '/tx/mail',
      name: 'tx-mail',
      component: () => import('@/views/tx/MailView.vue'),
      meta: { title: '事务 — 邮件' },
    },
    {
      path: '/tx/database',
      name: 'tx-database',
      component: () => import('@/views/tx/DatabaseView.vue'),
      meta: { title: '事务 — 数据库' },
    },

    // ── 4. VPN 检测 ──────────────────────────────────────────────────
    {
      path: '/vpn',
      name: 'vpn',
      component: () => import('@/views/VpnView.vue'),
      meta: { title: 'VPN 检测' },
    },

    // ── 5. 全流量分析 ────────────────────────────────────────────────
    {
      path: '/traffic',
      name: 'traffic',
      component: () => import('@/views/SessionsView.vue'),
      meta: { title: '全流量分析' },
    },
    {
      path: '/traffic/forensics',
      name: 'traffic-forensics',
      component: () => import('@/views/ForensicsView.vue'),
      meta: { title: '取证检索 · 全流量' },
    },
    {
      path: '/traffic/flow-features',
      name: 'traffic-flow-features',
      component: () => import('@/views/FlowFeaturesView.vue'),
      meta: { title: '流特征 · lzprobe' },
    },
    {
      path: '/traffic/zeek',
      name: 'traffic-zeek',
      component: () => import('@/views/zeek/ZeekOverview.vue'),
      meta: { title: 'Zeek 协议分析' },
    },
    {
      path: '/traffic/zeek/conn',
      name: 'zeek-conn',
      component: () => import('@/views/zeek/ZeekConnView.vue'),
      meta: { title: 'Zeek — 连接日志' },
    },
    {
      path: '/traffic/zeek/dns',
      name: 'zeek-dns',
      component: () => import('@/views/zeek/ZeekDnsView.vue'),
      meta: { title: 'Zeek — DNS' },
    },
    {
      path: '/traffic/zeek/http',
      name: 'zeek-http',
      component: () => import('@/views/zeek/ZeekHttpView.vue'),
      meta: { title: 'Zeek — HTTP' },
    },
    {
      path: '/traffic/zeek/ssl',
      name: 'zeek-ssl',
      component: () => import('@/views/zeek/ZeekSslView.vue'),
      meta: { title: 'Zeek — TLS/SSL' },
    },
    {
      path: '/traffic/zeek/files',
      name: 'zeek-files',
      component: () => import('@/views/zeek/ZeekFilesView.vue'),
      meta: { title: 'Zeek — 文件传输' },
    },
    // Legacy paths merged into the tabbed forensics page.
    { path: '/traffic/hunt', redirect: '/traffic/forensics' },
    { path: '/traffic/storage', redirect: { path: '/traffic/forensics', query: { tab: 'storage' } } },

    // ── 5. 应用识别 ──────────────────────────────────────────────────
    {
      path: '/app/file-transfer',
      name: 'app-file-transfer',
      component: () => import('@/views/app/FileTransferView.vue'),
      meta: { title: '应用识别 — 文件传输' },
    },
    {
      path: '/app/video',
      name: 'app-video',
      component: () => import('@/views/app/VideoView.vue'),
      meta: { title: '应用识别 — 视频应用' },
    },
    {
      path: '/app/chat',
      name: 'app-chat',
      component: () => import('@/views/app/ChatView.vue'),
      meta: { title: '应用识别 — 用户聊天' },
    },

    // ── 6. 威胁告警 ──────────────────────────────────────────────────
    {
      path: '/alerts',
      name: 'alerts',
      component: () => import('@/views/AlertsView.vue'),
      meta: { title: '威胁告警' },
    },

    // ── 7. 系统状态 ──────────────────────────────────────────────────
    {
      path: '/status',
      name: 'status',
      component: () => import('@/views/StatusView.vue'),
      meta: { title: '系统状态' },
    },

    // ── 8. 运维管理 ──────────────────────────────────────────────────
    {
      path: '/ops/health',
      name: 'ops-health',
      component: () => import('@/views/OpsHealthView.vue'),
      meta: { title: '运维管理 — 探针健康' },
    },
    {
      path: '/ops/database',
      name: 'ops-database',
      component: () => import('@/views/OpsDbHealthView.vue'),
      meta: { title: '运维管理 — 数据库健康' },
    },
    {
      path: '/ops/storage',
      name: 'ops-storage',
      component: () => import('@/views/OpsStorageHealthView.vue'),
      meta: { title: '运维管理 — 全流量存储' },
    },

    // ── 9. 系统配置 ──────────────────────────────────────────────────
    {
      path: '/config',
      name: 'config',
      component: () => import('@/views/ConfigView.vue'),
      meta: { title: '系统配置' },
    },

    // ── legacy redirects ─────────────────────────────────────────────
    { path: '/sessions', redirect: '/traffic' },
    { path: '/transactions', redirect: '/tx/dns' },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

export default router
