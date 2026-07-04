<template>
  <div class="page">
    <!-- ── KPI 卡片 ── -->
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="分类流数" :value="formatNumber(currentStat.flows)" sub="当前分类" :icon="DataLine" tone="#3b82f6" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="活跃应用" :value="formatNumber(currentStat.activeApps)" :sub="'Top: ' + (currentStat.topApp || '—')" :icon="Promotion" tone="#8b5cf6" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="总字节" :value="formatBytes(currentStat.bytes)" sub="当前分类" :icon="DataLine" tone="#22c55e" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="总包数" :value="formatNumber(currentStat.packets)" sub="当前分类" :icon="Connection" tone="#f59e0b" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="源 IP 数" :value="formatNumber(currentStat.srcIps)" sub="去重计数" :icon="Monitor" tone="#06b6d4" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="4">
        <StatCard label="最活跃" :value="currentStat.topApp || '—'" sub="应用名" :icon="ChromeFilled" tone="#64748b" />
      </el-col>
    </el-row>

    <!-- ── 图表 ── -->
    <el-row :gutter="12" class="cat-charts-row" v-if="currentStat.flows > 0">
      <el-col :xs="24" :md="12">
        <el-card shadow="never" class="cat-chart-card">
          <template #header><div class="section-header"><el-icon><PieChart /></el-icon><span>应用分布</span></div></template>
          <div class="cat-chart-canvas">
            <div v-if="chartData.length === 0" class="muted small" style="text-align:center;padding-top:80px">暂无数据</div>
            <div v-else style="width:100%;height:100%;display:flex;flex-wrap:wrap;align-items:center;justify-content:center;gap:6px">
              <div v-for="(d, i) in chartData" :key="d.name" style="font-size:12px">
                <el-tag size="small" :type="i === 0 ? 'success' : 'info'" disable-transitions>{{ d.name }}</el-tag>
                <span class="muted" style="margin-left:3px">{{ d.value }}流</span>
              </div>
            </div>
          </div>
        </el-card>
      </el-col>
      <el-col :xs="24" :md="12">
        <el-card shadow="never" class="cat-chart-card">
          <template #header><div class="section-header"><el-icon><Histogram /></el-icon><span>流量排行 (字节)</span></div></template>
          <div class="cat-chart-canvas">
            <div v-if="barData.length === 0" class="muted small" style="text-align:center;padding-top:80px">暂无数据</div>
            <div v-else style="width:100%;height:100%;overflow-y:auto;padding:8px 0">
              <div v-for="([name, bytes], i) in barData" :key="name" style="display:flex;align-items:center;gap:8px;margin-bottom:6px">
                <span style="width:100px;font-size:11px;text-align:right;flex-shrink:0" class="mono">{{ name }}</span>
                <div style="flex:1;height:18px;background:var(--el-fill-color-light);border-radius:3px;overflow:hidden">
                  <div :style="{ width: (bytes / (barData[0]?.[1] || 1) * 100) + '%', height: '100%', background: i === 0 ? '#3b82f6' : '#93c5fd', borderRadius: '3px', transition: 'width 0.3s' }"></div>
                </div>
                <span style="width:70px;font-size:11px;flex-shrink:0" class="mono">{{ formatBytes(bytes) }}</span>
              </div>
            </div>
          </div>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── 子 Tab：具体 App 筛选 ── -->
    <el-tabs v-model="activeSubTab" type="card" class="app-sub-tabs">
      <el-tab-pane name="__all__">
        <template #label><span class="tab-label">全部 <span class="muted small">({{ currentStat.flows }})</span></span></template>
      </el-tab-pane>
      <el-tab-pane v-for="appName in currentCat?.apps ?? []" :key="appName" :name="appName">
        <template #label>
          <span class="tab-label">{{ appName }} <span class="muted small">({{ appFlowCount(appName) }})</span></span>
        </template>
      </el-tab-pane>
    </el-tabs>

    <!-- ── 工具栏 ── -->
    <div class="tab-toolbar">
      <el-input v-model="appSearch" placeholder="搜索 IP / 主机名 / 应用…" clearable :prefix-icon="Search" size="small" style="width: 240px" />
      <el-button size="small" :icon="Refresh" @click="loadAllFlows">刷新</el-button>
    </div>

    <!-- ── 流表格 ── -->
    <el-table :data="tableRows" v-loading="loading" size="small" stripe :max-height="480"
              :default-sort="{ prop: 'timestamp', order: 'descending' }" empty-text="暂无数据 — 当网络中有对应应用流量时将自动显示">
      <el-table-column prop="timestamp" label="时间" width="170" sortable>
        <template #default="{ row }"><span class="mono xs">{{ formatTime(row.timestamp) }}</span></template>
      </el-table-column>
      <el-table-column label="应用" width="110">
        <template #default="{ row }"><el-tag size="small" type="success" disable-transitions>{{ getFlowAppName(row) || row.app_proto || '—' }}</el-tag></template>
      </el-table-column>
      <el-table-column label="传输" width="70" align="center">
        <template #default="{ row }"><span class="mono xs">{{ row.master_proto || row.five_tuple.protocol }}</span></template>
      </el-table-column>
      <el-table-column label="源地址" min-width="130">
        <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.five_tuple.src_ip) }}<span class="port">:{{ row.five_tuple.src_port }}</span></span></template>
      </el-table-column>
      <el-table-column label="目的地址" min-width="130">
        <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.five_tuple.dst_ip) }}<span class="port">:{{ row.five_tuple.dst_port }}</span></span></template>
      </el-table-column>
      <el-table-column label="主机名 / SNI" min-width="180">
        <template #default="{ row }"><span class="mono xs host-cell" :title="row.host">{{ ellipsis(row.host, 36) || '—' }}</span></template>
      </el-table-column>
      <el-table-column prop="bytes_count" label="字节" width="85" align="right" sortable>
        <template #default="{ row }">{{ formatBytes(row.bytes_count) }}</template>
      </el-table-column>
      <el-table-column prop="duration_ms" label="时长" width="80" align="right" sortable>
        <template #default="{ row }">{{ formatDurationMs(row.duration_ms) }}</template>
      </el-table-column>
      <el-table-column label="方向" width="60" align="center">
        <template #default="{ row }"><span :class="'dir dir-' + (row.direction || 'unknown')">{{ dirLabel(row.direction) }}</span></template>
      </el-table-column>
    </el-table>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  ChromeFilled, Connection, DataLine, Headset, Histogram,
  Lock, Monitor, PieChart, Promotion, Refresh, Search, VideoCamera,
} from '@element-plus/icons-vue'

import StatCard from '@/components/StatCard.vue'
import { useProbeStore } from '@/stores/probe'
import { api } from '@/api/client'
import type { Flow } from '@/api/types'
import { ellipsis, formatBytes, formatDurationMs, formatNumber, formatTime, prettyIP } from '@/utils/format'

const route = useRoute()
const store = useProbeStore()

function dirLabel(dir?: string): string {
  if (dir === 'inbound') return '↓ 入'
  if (dir === 'outbound') return '↑ 出'
  if (dir === 'internal') return '↔ 内'
  return '?'
}

// ── 数据 ──
const allFlows = ref<Flow[]>([])
const loading = ref(false)
const appSearch = ref('')
const activeSubTab = ref('__all__')

async function loadAllFlows() {
  loading.value = true
  try { allFlows.value = await api.recentFlows(500) } catch { /* ignore */ } finally { loading.value = false }
}

onMounted(() => { void loadAllFlows() })

// ── 分类定义（14 类）──
interface AppCategory { key: string; label: string; icon: any; apps: string[] }
const APP_CATEGORIES: AppCategory[] = [
  { key: 'web', label: '网页浏览', icon: ChromeFilled, apps: ['GOOGLE', 'BAIDU', 'BING', 'YAHOO', 'YANDEX', 'DUCKDUCKGO', 'WIKIPEDIA', 'ALIBABA', 'TAOBAO', 'JD', 'AMAZON', 'EBAY', 'SHOPEE', 'PINDUODUO', 'MEITUAN'] },
  { key: 'streaming', label: '流媒体', icon: VideoCamera, apps: ['YOUTUBE', 'NETFLIX', 'TIKTOK', 'BILIBILI', 'IQIYI', 'YOUKU', 'HULU', 'DISNEY_PLUS', 'TWITCH', 'VIMEO', 'DAILYMOTION', 'PRIME_VIDEO', 'SPOTIFY', 'APPLE_MUSIC', 'NETEASE_MUSIC', 'QQ_MUSIC', 'KUGOU', 'SOUNDCLOUD', 'DOUYU', 'HUYA', 'KICK'] },
  { key: 'social', label: '社交通讯', icon: Promotion, apps: ['FACEBOOK', 'TWITTER', 'INSTAGRAM', 'LINKEDIN', 'PINTEREST', 'REDDIT', 'WEIBO', 'SNAPCHAT', 'WECHAT', 'WHATSAPP', 'TELEGRAM', 'DISCORD', 'SLACK', 'TEAMS', 'SIGNAL', 'LINE', 'VIBER', 'QQ', 'DINGTALK'] },
  { key: 'voip', label: '语音视频', icon: Headset, apps: ['ZOOM', 'SKYPE', 'WEBEX', 'GOOGLE_MEET', 'FACETIME', 'SIP', 'RTP', 'STUN', 'TURN'] },
  { key: 'email', label: '电子邮件', icon: Promotion, apps: ['GMAIL', 'OUTLOOK', 'YAHOO_MAIL', 'PROTONMAIL', 'IMAP', 'SMTP', 'POP3', 'EXCHANGE', 'QQ_MAIL', '163_MAIL'] },
  { key: 'cloud', label: '云服务', icon: Monitor, apps: ['AWS', 'AZURE', 'GOOGLE_CLOUD', 'ALIBABA_CLOUD', 'TENCENT_CLOUD', 'CLOUDFLARE', 'AKAMAI', 'FASTLY', 'CLOUDFRONT', 'ALICDN', 'QINIU'] },
  { key: 'file_transfer', label: '文件传输', icon: DataLine, apps: ['DROPBOX', 'GOOGLE_DRIVE', 'ONEDRIVE', 'ICLOUD', 'BOX', 'WETRANSFER', 'BAIDU_NETDISK', 'BITTORRENT', 'EMULE', 'THUNDER', 'MEGA', 'SMB', 'NFS', 'WEBDAV'] },
  { key: 'remote', label: '远程访问', icon: Monitor, apps: ['RDP', 'VNC', 'TEAMVIEWER', 'ANYDESK', 'CITRIX', 'XRDP', 'NOMACHINE', 'PARSEC', 'RUSTDESK'] },
  { key: 'game', label: '游戏', icon: VideoCamera, apps: ['STEAM', 'XBOX', 'PLAYSTATION', 'NINTENDO', 'LOL', 'DOTA2', 'CSGO', 'FORTNITE', 'MINECRAFT', 'GENSHIN', 'PUBG', 'VALORANT', 'ROBLOX'] },
  { key: 'office', label: '办公协作', icon: Histogram, apps: ['OFFICE365', 'GOOGLE_WORKSPACE', 'NOTION', 'CONFLUENCE', 'JIRA', 'TRELLO', 'FEISHU', 'DINGTALK_DOC', 'WECOM'] },
  { key: 'devops', label: '开发运维', icon: Connection, apps: ['GITHUB', 'GITLAB', 'BITBUCKET', 'DOCKER_HUB', 'NPM', 'PYPI', 'MAVEN', 'JENKINS', 'GRAFANA', 'SENTRY', 'MYSQL', 'POSTGRESQL', 'MONGODB', 'REDIS', 'ELASTICSEARCH', 'CLICKHOUSE', 'KAFKA'] },
  { key: 'iot', label: '物联网/工控', icon: Connection, apps: ['MQTT', 'COAP', 'MODBUS', 'OPCUA', 'BACNET', 'DNP3_SCADA', 'ZIGBEE', 'ZWAVE', 'HOMEKIT', 'TUYA'] },
  { key: 'ads', label: '广告追踪', icon: Promotion, apps: ['GOOGLE_ADS', 'FACEBOOK_ADS', 'DOUBLECLICK', 'ADSENSE', 'CRITEO', 'APPSFLYER', 'ADJUST', 'UMENG', 'BAIDU_ANALYTICS', 'GOOGLE_ANALYTICS'] },
  { key: 'finance', label: '金融支付', icon: DataLine, apps: ['ALIPAY', 'WECHAT_PAY', 'PAYPAL', 'STRIPE', 'SQUARE', 'APPLE_PAY', 'GOOGLE_PAY', 'UNIONPAY', 'VISA', 'MASTERCARD', 'BANKING', 'STOCK_TRADING'] },
]

const catMap = Object.fromEntries(APP_CATEGORIES.map(c => [c.key, c]))

// ── 当前分类（来自路由参数）──
const currentCat = computed<AppCategory | null>(() => {
  const key = route.params.catKey as string
  return catMap[key] ?? null
})

watch(() => route.params.catKey, () => {
  activeSubTab.value = '__all__'
  appSearch.value = ''
  if (allFlows.value.length === 0) void loadAllFlows()
})

// ── 应用名提取 ──
function getFlowAppName(f: Flow): string | null {
  const BASE = ['DNS', 'HTTP', 'TLS', 'SSH', 'DTLS', 'HTTP2', 'HTTP_PROXY', 'IP_ICMP', 'IP_ICMPV6', 'IP_GRE', 'IPSEC', 'IGMP', 'SSDP', 'NTP', 'SNMP', 'LDAP']
  if (f.app_proto && !BASE.includes(f.app_proto)) return f.app_proto
  if (f.master_proto && !BASE.includes(f.master_proto)) return f.master_proto
  return null
}

// ── app → category 映射 ──
const appToCatKey = computed(() => {
  const map = new Map<string, string>()
  for (const cat of APP_CATEGORIES) {
    for (const app of cat.apps) map.set(app, cat.key)
  }
  return map
})

function flowCatKey(f: Flow): string | null {
  const appName = getFlowAppName(f)
  if (appName) {
    const key = appToCatKey.value.get(appName)
    if (key) return key
  }
  const c = (f.category || '').toUpperCase()
  switch (c) {
    case 'WEB': return 'web'
    case 'MEDIA': case 'VIDEO': case 'MUSIC': case 'STREAMING': return 'streaming'
    case 'SOCIAL_NETWORK': case 'CHAT': return 'social'
    case 'VOIP': return 'voip'
    case 'EMAIL': return 'email'
    case 'CLOUD': return 'cloud'
    case 'FILE_SHARING': case 'DOWNLOAD': case 'DATA_TRANSFER': return 'file_transfer'
    case 'REMOTE_ACCESS': return 'remote'
    case 'GAME': return 'game'
    case 'IOT_SCADA': return 'iot'
    case 'ADVERTISMENT': return 'ads'
    case 'FINANCE': case 'PAYMENT': case 'BANKING': return 'finance'
    default: return null
  }
}

// ── 分类过滤 ──
const currentFlows = computed(() => {
  if (!currentCat.value) return []
  return allFlows.value.filter(f => flowCatKey(f) === currentCat.value!.key)
})

function appFlowCount(appName: string): number {
  return allFlows.value.filter(f => getFlowAppName(f) === appName).length
}

// ── 表格行 ──
const tableRows = computed(() => {
  let list = currentFlows.value
  if (activeSubTab.value && activeSubTab.value !== '__all__') {
    list = list.filter(f => getFlowAppName(f) === activeSubTab.value)
  }
  const q = appSearch.value.toLowerCase().trim()
  if (q) list = list.filter(f =>
    [f.five_tuple.src_ip, f.five_tuple.dst_ip, f.host, f.app_proto, f.master_proto, f.process_name]
      .filter(Boolean).join(' ').toLowerCase().includes(q)
  )
  return list
})

// ── 统计 ──
interface CatStatResult { flows: number; bytes: number; packets: number; activeApps: number; srcIps: number; topApp: string }
const currentStat = computed<CatStatResult>(() => {
  const flows = currentFlows.value
  let bytes = 0, packets = 0
  const srcIps = new Set<string>()
  const appCounts = new Map<string, number>()
  for (const f of flows) {
    bytes += f.bytes_count ?? 0
    packets += f.packet_count ?? 0
    srcIps.add(f.five_tuple.src_ip)
    const a = getFlowAppName(f) || '(unknown)'
    appCounts.set(a, (appCounts.get(a) ?? 0) + 1)
  }
  let topApp = '', topCount = 0
  for (const [a, c] of appCounts) { if (c > topCount) { topApp = a; topCount = c } }
  return { flows: flows.length, bytes, packets, activeApps: appCounts.size, srcIps: srcIps.size, topApp }
})

// ── 图表 ──
const chartData = computed(() => {
  const counts = new Map<string, number>()
  for (const f of currentFlows.value) {
    const a = getFlowAppName(f) || f.app_proto || '(unknown)'
    counts.set(a, (counts.get(a) ?? 0) + 1)
  }
  return [...counts.entries()].sort((a, b) => b[1] - a[1]).slice(0, 10).map(([name, value]) => ({ name, value }))
})

const barData = computed<[string, number][]>(() => {
  const sums = new Map<string, number>()
  for (const f of currentFlows.value) {
    const a = getFlowAppName(f) || f.app_proto || '(unknown)'
    sums.set(a, (sums.get(a) ?? 0) + (f.bytes_count ?? 0))
  }
  return [...sums.entries()].sort((a, b) => b[1] - a[1]).slice(0, 8)
})
</script>

<style scoped>
.kpi-row { margin-bottom: 14px; }
.section-header { display: flex; align-items: center; gap: 8px; font-weight: 600; flex-wrap: wrap; }
.tab-label { display: inline-flex; align-items: center; gap: 6px; }
.tab-toolbar { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; flex-wrap: wrap; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.xs { font-size: 11px; }
.muted { color: var(--el-text-color-secondary); }
.port { color: var(--el-text-color-secondary); }
.host-cell { word-break: break-all; }
.dir { font-size: 12px; font-weight: 600; }
.dir-inbound { color: #3b82f6; }
.dir-outbound { color: #22c55e; }
.dir-internal { color: #a855f7; }
.dir-unknown { color: var(--el-text-color-placeholder); }
.cat-charts-row { margin-bottom: 14px; }
.cat-chart-card :deep(.el-card__body) { padding: 10px; }
.cat-chart-canvas { width: 100%; height: 200px; }
.app-sub-tabs { margin-bottom: 10px; }
.app-sub-tabs :deep(.el-tabs__header) { margin-bottom: 8px; }
.app-sub-tabs :deep(.el-tabs__item) { height: 30px; line-height: 30px; font-size: 12px; padding: 0 12px; }
.app-sub-tabs :deep(.el-tabs__nav-wrap) { overflow: visible !important; }
.app-sub-tabs :deep(.el-tabs__nav-scroll) { overflow: visible !important; }
.app-sub-tabs :deep(.el-tabs__nav) { flex-wrap: wrap !important; display: flex !important; white-space: normal !important; }
.app-sub-tabs :deep(.el-tabs__nav-next), .app-sub-tabs :deep(.el-tabs__nav-prev) { display: none !important; }
.app-sub-tabs :deep(.el-tabs__content) { display: none; }
</style>
