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
    {
      path: '/protocol/session/dns',
      name: 'session-dns',
      component: () => import('@/views/protocol/ApplicationLayerView.vue'),
      meta: { title: '协议会话 — DNS', tab: 'dns' },
    },
    {
      path: '/protocol/session/http',
      name: 'session-http',
      component: () => import('@/views/protocol/ApplicationLayerView.vue'),
      meta: { title: '协议会话 — HTTP', tab: 'http' },
    },
    {
      path: '/protocol/session/tls',
      name: 'session-tls',
      component: () => import('@/views/protocol/ApplicationLayerView.vue'),
      meta: { title: '协议会话 — HTTPS/TLS', tab: 'tls' },
    },
    {
      path: '/protocol/session/ssh',
      name: 'session-ssh',
      component: () => import('@/views/protocol/ApplicationLayerView.vue'),
      meta: { title: '协议会话 — SSH', tab: 'ssh' },
    },
    {
      path: '/protocol/session/mail',
      name: 'session-mail',
      component: () => import('@/views/protocol/ApplicationLayerView.vue'),
      meta: { title: '协议会话 — 邮件协议', tab: 'smtp' },
    },
    {
      path: '/protocol/session/database',
      name: 'session-database',
      component: () => import('@/views/protocol/ApplicationLayerView.vue'),
      meta: { title: '协议会话 — 数据库', tab: 'mysql' },
    },

    // ── 3. 事务查看（应用级事务）─────────────────────────────────────
    {
      path: '/tx/video',
      name: 'tx-video',
      component: () => import('@/views/tx/VideoTxView.vue'),
      meta: { title: '事务 — 视频' },
    },
    {
      path: '/tx/social',
      name: 'tx-social',
      component: () => import('@/views/tx/SocialTxView.vue'),
      meta: { title: '事务 — 社交通讯' },
    },
    {
      path: '/tx/email',
      name: 'tx-email',
      component: () => import('@/views/tx/EmailTxView.vue'),
      meta: { title: '事务 — 邮件收发' },
    },
    {
      path: '/tx/file',
      name: 'tx-file',
      component: () => import('@/views/tx/FileDownloadTxView.vue'),
      meta: { title: '事务 — 文件下载' },
    },
    {
      path: '/tx/shopping',
      name: 'tx-shopping',
      component: () => import('@/views/tx/ShoppingTxView.vue'),
      meta: { title: '事务 — 网购电商' },
    },
    {
      path: '/tx/game',
      name: 'tx-game',
      component: () => import('@/views/tx/GameTxView.vue'),
      meta: { title: '事务 — 游戏' },
    },
    {
      path: '/tx/cloud',
      name: 'tx-cloud',
      component: () => import('@/views/tx/CloudStorageTxView.vue'),
      meta: { title: '事务 — 云存储' },
    },
    {
      path: '/tx/finance',
      name: 'tx-finance',
      component: () => import('@/views/tx/FinanceTxView.vue'),
      meta: { title: '事务 — 金融支付' },
    },
    // Legacy: old /tx/* paths → new /protocol/session/* paths
    { path: '/tx/dns', redirect: '/protocol/session/dns' },
    { path: '/tx/http', redirect: '/protocol/session/http' },
    { path: '/tx/https', redirect: '/protocol/session/tls' },
    { path: '/tx/ssh', redirect: '/protocol/session/ssh' },
    { path: '/tx/mail', redirect: '/protocol/session/mail' },
    { path: '/tx/database', redirect: '/protocol/session/database' },

    // ── 4. VPN 检测 ──────────────────────────────────────────────────
    {
      path: '/vpn',
      name: 'vpn',
      component: () => import('@/views/VpnView.vue'),
      meta: { title: 'VPN 检测' },
    },

    // ── 5. 会话分析 ──────────────────────────────────────────────────
    {
      path: '/traffic',
      name: 'traffic',
      component: () => import('@/views/SessionsView.vue'),
      meta: { title: '会话分析' },
    },
    {
      path: '/traffic/forensics',
      name: 'traffic-forensics',
      component: () => import('@/views/ForensicsView.vue'),
      meta: { title: '全流量分析' },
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

    // ── 5. 应用观测 ──────────────────────────────────────────────────
    {
      path: '/app/cat/:catKey',
      name: 'app-cat',
      component: () => import('@/views/app/AppObserveView.vue'),
      meta: { title: '应用观测' },
    },
    { path: '/app/observe', redirect: '/app/cat/web' },
    { path: '/app/file-transfer', redirect: '/app/cat/file_transfer' },
    { path: '/app/video', redirect: '/app/cat/streaming' },
    { path: '/app/chat', redirect: '/app/cat/social' },

    // ── 6. 威胁告警 ──────────────────────────────────────────────────
    {
      path: '/alerts',
      name: 'alerts',
      component: () => import('@/views/AlertsView.vue'),
      meta: { title: '威胁告警' },
    },

    // ── 6b. 因果链分析 ──────────────────────────────────────────────
    {
      path: '/causal',
      name: 'causal-chain',
      component: () => import('@/views/CausalChainView.vue'),
      meta: { title: '因果链分析' },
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
      path: '/ops/uplink',
      name: 'ops-uplink',
      component: () => import('@/views/UplinkView.vue'),
      meta: { title: '运维管理 — Server 对接' },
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
    {
      path: '/ops/token-usage',
      name: 'ops-token-usage',
      component: () => import('@/views/OpsTokenUsageView.vue'),
      meta: { title: '运维管理 — Token 用量' },
    },

    // ── 9. AI 分析 ──────────────────────────────────────────────────
    {
      path: '/chat',
      name: 'chat',
      component: () => import('@/views/ChatView.vue'),
      meta: { title: 'AI 分析助手' },
    },

    // ── 10. 系统配置 ─────────────────────────────────────────────────
    {
      path: '/config',
      name: 'config',
      component: () => import('@/views/ConfigView.vue'),
      meta: { title: '系统配置' },
    },

    // ── legacy redirects ─────────────────────────────────────────────
    { path: '/sessions', redirect: '/traffic' },
    { path: '/transactions', redirect: '/tx/video' },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

export default router
