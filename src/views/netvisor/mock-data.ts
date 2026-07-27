import type { AgentStats } from '@/api/types'

// ═══════════════════════════════════════════════════════════════════
// 📦 NetSentry 前端 Mock 数据
// ═══════════════════════════════════════════════════════════════════
//
// 📍 文件位置: src/views/netvisor/mock-data.ts
// 🎯 用途: 为前端开发提供模拟数据，无需依赖后端 API
// 🔧 使用方式: 在组件中 import 对应的 mock 函数即可
//
// ┌─────────────────────────────────────────────────────────────┐
// │  数据分类索引                                               │
// ├─────────────────────────────────────────────────────────────┤
// │  🔷 基础工具函数 (第 12-48 行)                               │
// │    • seededRandom() - 基于种子的随机数生成器                 │
// │    • timeSeed() - 时间窗口种子函数                           │
// │    • timeSeries() - 时间序列生成器                           │
// ├─────────────────────────────────────────────────────────────┤
// │  📊 流量监控类 (第 54-276 行)                                │
// │    1. mockTrafficBandwidth() - 带宽样本数据                  │
// │    2. mockTrafficBandwidthByCategory() - 按类别带宽统计      │
// │    3. mockRecentFlows() - 近期流量记录                       │
// │    4. mockOnlineUsers() - 在线用户列表                       │
// │    5. mockTopApps() - Top 应用排行                          │
// │    6. mockTopConnections() - Top 连接排行                    │
// │    7. mockTopDomains() - Top 域名排行                        │
// ├─────────────────────────────────────────────────────────────┤
// │  🖥️ 系统监控类 (第 282-326 行)                              │
// │    8. mockStats() - 探针统计数据                            │
// │    9. mockSystemInfo() - 系统信息                           │
// ├─────────────────────────────────────────────────────────────┤
// │  💾 存储管理类 (第 332-436 行) ✨ 新增                      │
// │   10. mockStorageOverview() - 存储概况（含存储池、硬盘、速率）│
// └─────────────────────────────────────────────────────────────┘
//
// ═══════════════════════════════════════════════════════════════════

// ╔══════════════════════════════════════════════════════════════╗
// ║🔷 第一部分：基础工具函数                                      ║
// ╚══════════════════════════════════════════════════════════════╝

/**
 * 基于时间的种子随机数生成器
 * 功能: 确保同一时刻调用返回相同结果，实现数据源共享一致性
 * @param seed - 随机数种子
 * @returns 返回一个随机数生成函数（范围 0-1）
 */
function seededRandom(seed: number): () => number {
  let s = seed | 0
  return () => {
    s = (s + 0x6D2B79F5) | 0
    let t = Math.imul(s ^ (s >>> 15), 1 | s)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/**
 * 基于时间窗口的种子生成器
 * 功能: 每 5 秒变化一次，用于模拟实时数据更新
 * @param offset - 种子偏移量，默认为 0
 * @returns 当前时间窗口的种子值
 */
function timeSeed(offset = 0): number {
  return Math.floor(Date.now() / 5000) + offset
}

/**
 * 时间序列生成器
 * 功能: 生成从现在往前推算的时间戳数组
 * @param count - 生成的时间点数量
 * @param intervalSec - 每个时间点的间隔（秒），默认 5 秒
 * @returns ISO 格式的时间戳数组
 */
function timeSeries(count: number, intervalSec = 5): string[] {
  const now = Date.now()
  const result: string[] = []
  for (let i = count - 1; i >= 0; i--) {
    result.push(new Date(now - i * intervalSec * 1000).toISOString())
  }
  return result
}

// ╔══════════════════════════════════════════════════════════════╗
// ║📊 第二部分：流量监控类 Mock 数据                             ║
// ╚══════════════════════════════════════════════════════════════╝

/**
 * 1️⃣ 带宽样本数据 (trafficBandwidth)
 * 
 * 📡 API 接口: GET /traffic/bandwidth?seconds=300
 * 📈 数据规模: 每 5 秒一个点，共 60 个时间点（5分钟）
 * 🎯 使用场景: 流量概览页面的带宽趋势图
 * 
 * @returns 包含入/出方向字节量和包量的时间序列数组
 */
export function mockTrafficBandwidth(): Array<{
  ts: string
  bytes_in: number
  bytes_out: number
  pkts_in: number
  pkts_out: number
}> {
  const tsList = timeSeries(60, 5)
  return tsList.map((ts, i) => {
    const seed = timeSeed(i * 7)
    const rng = seededRandom(seed)
    const baseIn = 400_000 + Math.sin((i + timeSeed()) * 0.3) * 120_000 + rng() * 60_000
    const baseOut = 800_000 + Math.cos((i + timeSeed()) * 0.25) * 200_000 + rng() * 80_000
    return {
      ts,
      bytes_in: Math.round(baseIn),
      bytes_out: Math.round(baseOut),
      pkts_in: Math.round(baseIn / 800 + rng() * 100),
      pkts_out: Math.round(baseOut / 800 + rng() * 100),
    }
  })
}

/**
 * 2️⃣ 探针统计数据 (AgentStats)
 * 
 * 📡 API 接口: GET /stats
 * 🎯 使用场景: 系统状态面板、性能指标展示
 * 
 * @returns 包含包量、字节数、流数、协议解析统计等探针运行指标
 */
export function mockStats(): AgentStats & {
  tcp_packets: number
  udp_packets: number
  icmp_packets: number
  syn_count: number
  synack_count: number
  loss_rate: number
  avg_latency: number
  retrans_rate: number
} {
  const rng = seededRandom(timeSeed(100))
  const jitter = (base: number, pct: number) => Math.round(base * (1 + (rng() - 0.5) * pct))
  return {
    packets: jitter(12_580_000, 0.1),
    bytes: jitter(9_500_000_000, 0.08),
    flows: jitter(184_500, 0.05),
    heartbeats: jitter(3_600, 0.02),
    dns_parsed: jitter(88_200, 0.04),
    http_parsed: jitter(52_400, 0.05),
    icmp_parsed: jitter(12_800, 0.03),
    tls_parsed: jitter(38_600, 0.04),
    parse_errors: jitter(42, 0.3),
    dns_tx_paired: jitter(86_000, 0.03),
    dns_tx_timeout: jitter(2_200, 0.1),
    http_tx_paired: jitter(51_000, 0.04),
    http_tx_timeout: jitter(1_400, 0.1),
    ndpi_classified: jitter(178_000, 0.03),
    ndpi_final: jitter(176_500, 0.03),
    ndpi_risk_flagged: jitter(1_240, 0.08),
    alerts_emitted: jitter(320, 0.15),
    alerts_suppressed: jitter(18, 0.2),
    last_hb_worker_id: 3,
    last_hb_rx_packets: jitter(15_600, 0.05),
    capture_rx_packets: jitter(12_580_000, 0.06),
    capture_rx_bytes: jitter(9_500_000_000, 0.06),
    capture_ipc_pushed: jitter(12_580_000, 0.06),
    capture_ipc_drops: 0,
    capture_flow_count: jitter(1_850, 0.08),
    ipc_drop_rate: 0,
    tcp_packets: jitter(8_500_000, 0.06),
    udp_packets: jitter(3_200_000, 0.06),
    icmp_packets: jitter(880_000, 0.06),
    syn_count: jitter(42_000, 0.08),
    synack_count: jitter(38_500, 0.08),
    loss_rate: +(0.0015 * (1 + (rng() - 0.5) * 0.4)).toFixed(4),
    avg_latency: +(12.35 * (1 + (rng() - 0.5) * 0.3)).toFixed(2),
    retrans_rate: +(0.028 * (1 + (rng() - 0.5) * 0.5)).toFixed(4),
  }
}

/**
 * 3️⃣ 近期流量记录 (recentFlows)
 * 
 * 📡 API 接口: GET /recent/flows?n=500
 * 📈 数据规模: 500 条近期流量记录
 * 🎯 使用场景: 近期流页面、流量详情表格
 * 
 * @returns 包含五元组、应用协议、流量统计等信息的流记录数组
 */
export function mockRecentFlows(): Array<{
  timestamp: string
  five_tuple: any
  flow_hash: number
  packet_count: number
  bytes_count: number
  duration_ms: number
  session_type: string
  master_proto: string
  app_proto: string
  category: string
  ndpi_risk: number
  ndpi_final: boolean
  host: string
  process_name: string
  direction: string
  src_mac: string
  dst_mac: string
}> {
  const apps = [
    { app_proto: 'TLS', master_proto: 'TLS', category: 'WEB', host: 'www.google.com' },
    { app_proto: 'HTTP', master_proto: 'HTTP', category: 'WEB', host: 'www.baidu.com' },
    { app_proto: 'DNS', master_proto: 'DNS', category: 'NETWORK', host: 'dns.google' },
    { app_proto: 'GOOGLE', master_proto: 'TLS', category: 'WEB', host: 'www.google.com' },
    { app_proto: 'FACEBOOK', master_proto: 'TLS', category: 'SOCIAL', host: 'www.facebook.com' },
    { app_proto: 'YOUTUBE', master_proto: 'TLS', category: 'MEDIA', host: 'www.youtube.com' },
    { app_proto: 'WECHAT', master_proto: 'TLS', category: 'SOCIAL', host: 'wx.qq.com' },
    { app_proto: 'GITHUB', master_proto: 'TLS', category: 'WEB', host: 'github.com' },
    { app_proto: 'SSH', master_proto: 'SSH', category: 'NETWORK', host: '' },
    { app_proto: 'FTP', master_proto: 'FTP', category: 'NETWORK', host: '' },
    { app_proto: 'SMTP', master_proto: 'SMTP', category: 'EMAIL', host: 'smtp.gmail.com' },
    { app_proto: 'IMAP', master_proto: 'IMAP', category: 'EMAIL', host: 'imap.gmail.com' },
    { app_proto: 'DOUYIN', master_proto: 'TLS', category: 'MEDIA', host: 'www.douyin.com' },
    { app_proto: 'MICROSOFT', master_proto: 'TLS', category: 'WEB', host: 'www.microsoft.com' },
    { app_proto: 'AMAZON', master_proto: 'TLS', category: 'WEB', host: 'www.amazon.com' },
    { app_proto: 'NETFLIX', master_proto: 'TLS', category: 'MEDIA', host: 'www.netflix.com' },
    { app_proto: 'QQ', master_proto: 'TLS', category: 'SOCIAL', host: 'qq.com' },
    { app_proto: 'BAIDU', master_proto: 'HTTP', category: 'WEB', host: 'www.baidu.com' },
    { app_proto: 'TAOBAO', master_proto: 'TLS', category: 'WEB', host: 'www.taobao.com' },
    { app_proto: 'JD', master_proto: 'TLS', category: 'WEB', host: 'www.jd.com' },
  ]

  return Array.from({ length: 500 }, (_, i) => {
    const app = apps[i % apps.length]
    const srcIp = `192.168.${Math.floor(i / 256) + 1}.${(i % 254) + 1}`
    const dstIp = `10.${Math.floor(i / 256)}.${i % 256}.${Math.floor(Math.random() * 254) + 1}`
    return {
      timestamp: new Date(Date.now() - Math.random() * 300_000).toISOString(),
      five_tuple: { src_ip: srcIp, dst_ip: dstIp, src_port: 40000 + (i % 20000), dst_port: [80, 443, 53, 22, 8080, 8443, 25, 993, 3306, 6379][i % 10], proto: 'TCP' },
      flow_hash: 1000000 + i,
      packet_count: Math.floor(Math.random() * 500 + 10),
      bytes_count: Math.floor(Math.random() * 500_000 + 1_000),
      duration_ms: Math.floor(Math.random() * 60_000 + 100),
      session_type: app.master_proto,
      master_proto: app.master_proto,
      app_proto: app.app_proto,
      category: app.category,
      ndpi_risk: i % 20 === 0 ? 1 : 0,
      ndpi_final: true,
      host: app.host,
      process_name: '',
      direction: 'outbound',
      src_mac: `00:1A:${(i % 256).toString(16).padStart(2, '0').toUpperCase()}:${Math.floor(i / 256).toString(16).padStart(2, '0').toUpperCase()}:4D:5E`,
      dst_mac: '00:1B:2C:3D:4E:5F',
    }
  })
}

/**
 * 4️⃣ 按类别带宽带宽统计 (trafficBandwidthByCategory)
 * 
 * 📡 API 接口: GET /traffic/bandwidth-by-category?seconds=300
 * 📈 数据规模: 60 个时间点 × 6 个应用类别
 * 🎯 使用场景: 流量分析页面的分类带宽图表
 * 
 * @returns 包含 Web/流媒体/社交/邮件/网络服务/其他 类别的多维时序数据
 */
export function mockTrafficBandwidthByCategory(): {
  categories: Array<{ key: string; label: string; color: string }>
  series: Record<string, Array<{ ts: string; value: number }>>
  pkt_series: Record<string, Array<{ ts: string; value: number }>>
  conn_series: Record<string, Array<{ ts: string; value: number }>>
} {
  const categories = [
    { key: 'web', label: 'Web', color: '#5470c6' },
    { key: 'media', label: '流媒体', color: '#91cc75' },
    { key: 'social', label: '社交', color: '#fac858' },
    { key: 'email', label: '邮件', color: '#ee6666' },
    { key: 'network', label: '网络服务', color: '#73c0de' },
    { key: 'other', label: '其他', color: '#fc8452' },
  ]

  const tsList = timeSeries(60, 5)
  const series: Record<string, Array<{ ts: string; value: number }>> = {}
  const pkt_series: Record<string, Array<{ ts: string; value: number }>> = {}
  const conn_series: Record<string, Array<{ ts: string; value: number }>> = {}

  const baseValues: Record<string, { bps: number; pps: number; conn: number }> = {
    web: { bps: 2_800_000, pps: 3_500, conn: 420 },
    media: { bps: 1_800_000, pps: 2_200, conn: 280 },
    social: { bps: 1_200_000, pps: 1_600, conn: 200 },
    email: { bps: 400_000, pps: 500, conn: 60 },
    network: { bps: 800_000, pps: 1_000, conn: 120 },
    other: { bps: 600_000, pps: 800, conn: 90 },
  }

  for (const cat of categories) {
    const base = baseValues[cat.key]
    const catSeed = timeSeed(cat.key.length * 13)
    series[cat.key] = tsList.map((ts, i) => {
      const rng = seededRandom(catSeed + i)
      return {
        ts,
        value: Math.round(base.bps + Math.sin((i + timeSeed()) * 0.3 + cat.key.length) * base.bps * 0.3 + rng() * base.bps * 0.15),
      }
    })
    pkt_series[cat.key] = tsList.map((ts, i) => {
      const rng = seededRandom(catSeed + i + 1000)
      return {
        ts,
        value: Math.round(base.pps + Math.cos((i + timeSeed()) * 0.25 + cat.key.length) * base.pps * 0.25 + rng() * base.pps * 0.1),
      }
    })
    conn_series[cat.key] = tsList.map((ts, i) => {
      const rng = seededRandom(catSeed + i + 2000)
      return {
        ts,
        value: Math.round(base.conn + Math.sin((i + timeSeed()) * 0.2) * base.conn * 0.2 + rng() * base.conn * 0.1),
      }
    })
  }

  return { categories, series, pkt_series, conn_series }
}

/**
 * 5️⃣ 在线用户列表 (trafficOnlineUsers)
 * 
 * 📡 API 接口: GET /traffic/online-users
 * 📈 数据规模: 84 个在线用户
 * 🎯 使用场景: 用户管理页面、在线用户监控面板
 * 
 * @returns 包含 IP/MAC/流量/会话/认证方式等信息的用户数组
 */
export function mockTrafficOnlineUsers(): Array<{
  ip: string
  mac: string
  bytes: number
  packets: number
  sessions: number
  first_seen: string
  last_seen: string
  auth_method: string
  hostname: string
}> {
  const now = Date.now()
  const authMethods = ['802.1x', 'Portal', 'MAC', 'Mirror']
  const hostnames = ['james', 'lisa', 'tom', 'admin', 'guest', 'devops', 'sarah', 'mike', 'anna', 'root']
  return Array.from({ length: 84 }, (_, i) => {
    const firstSeen = new Date(now - Math.random() * 3600_000)
    const idle = Math.random() < 0.2
    const lastSeen = new Date(now - (idle ? Math.random() * 300_000 + 60_000 : Math.random() * 60_000))
    return {
      ip: `192.168.${Math.floor(i / 256) + 1}.${(i % 254) + 2}`,
      mac: `00:1A:2B:${(i % 256).toString(16).padStart(2, '0').toUpperCase()}:${((i * 3) % 256).toString(16).padStart(2, '0').toUpperCase()}:${((i * 7) % 256).toString(16).padStart(2, '0').toUpperCase()}`,
      bytes: Math.floor(Math.random() * 500_000_000 + 10_000_000),
      packets: Math.floor(Math.random() * 500_000 + 1_000),
      sessions: Math.floor(Math.random() * 50 + 1),
      first_seen: firstSeen.toISOString(),
      last_seen: lastSeen.toISOString(),
      auth_method: authMethods[i % authMethods.length],
      hostname: hostnames[i % hostnames.length],
    }
  })
}

/**
 * 6️⃣ Top 应用排行榜 (top-apps)
 * 
 * 📡 API 接口: GET /traffic/top-apps?n=50
 * 📈 数据规模: Top 50 应用
 * 🎯 使用场景: 流量分析页面的应用排行表格/图表
 * 
 * @returns 按 session 数排序的应用流量统计数组
 */
export function mockTopApps(): Array<{
  key: string
  sessions: number
  bytes: number
  bytes_in: number
  bytes_out: number
  packets: number
}> {
  const apps = [
    { key: 'HTTP', sessions: 452, bytes: 850_000_000, bytes_in: 600_000_000, bytes_out: 250_000_000, packets: 680_000 },
    { key: 'HTTPS', sessions: 386, bytes: 1_200_000_000, bytes_in: 880_000_000, bytes_out: 320_000_000, packets: 920_000 },
    { key: 'TLS', sessions: 320, bytes: 980_000_000, bytes_in: 720_000_000, bytes_out: 260_000_000, packets: 780_000 },
    { key: 'DNS', sessions: 125, bytes: 45_000_000, bytes_in: 20_000_000, bytes_out: 25_000_000, packets: 180_000 },
    { key: 'GOOGLE', sessions: 95, bytes: 520_000_000, bytes_in: 380_000_000, bytes_out: 140_000_000, packets: 420_000 },
    { key: 'YOUTUBE', sessions: 88, bytes: 680_000_000, bytes_in: 580_000_000, bytes_out: 100_000_000, packets: 550_000 },
    { key: 'WECHAT', sessions: 76, bytes: 320_000_000, bytes_in: 200_000_000, bytes_out: 120_000_000, packets: 260_000 },
    { key: 'GITHUB', sessions: 65, bytes: 180_000_000, bytes_in: 120_000_000, bytes_out: 60_000_000, packets: 150_000 },
    { key: 'SSH', sessions: 52, bytes: 28_000_000, bytes_in: 12_000_000, bytes_out: 16_000_000, packets: 45_000 },
    { key: 'DOUYIN', sessions: 48, bytes: 420_000_000, bytes_in: 380_000_000, bytes_out: 40_000_000, packets: 340_000 },
    { key: 'FACEBOOK', sessions: 42, bytes: 180_000_000, bytes_in: 130_000_000, bytes_out: 50_000_000, packets: 150_000 },
    { key: 'FTP', sessions: 38, bytes: 95_000_000, bytes_in: 25_000_000, bytes_out: 70_000_000, packets: 80_000 },
    { key: 'BAIDU', sessions: 35, bytes: 120_000_000, bytes_in: 90_000_000, bytes_out: 30_000_000, packets: 100_000 },
    { key: 'TAOBAO', sessions: 32, bytes: 85_000_000, bytes_in: 60_000_000, bytes_out: 25_000_000, packets: 72_000 },
    { key: 'QQ', sessions: 30, bytes: 160_000_000, bytes_in: 100_000_000, bytes_out: 60_000_000, packets: 130_000 },
    { key: 'AMAZON', sessions: 28, bytes: 75_000_000, bytes_in: 55_000_000, bytes_out: 20_000_000, packets: 62_000 },
    { key: 'NETFLIX', sessions: 25, bytes: 350_000_000, bytes_in: 320_000_000, bytes_out: 30_000_000, packets: 280_000 },
    { key: 'MICROSOFT', sessions: 22, bytes: 65_000_000, bytes_in: 45_000_000, bytes_out: 20_000_000, packets: 55_000 },
    { key: 'SMTP', sessions: 20, bytes: 18_000_000, bytes_in: 6_000_000, bytes_out: 12_000_000, packets: 28_000 },
    { key: 'JD', sessions: 18, bytes: 42_000_000, bytes_in: 30_000_000, bytes_out: 12_000_000, packets: 36_000 },
    { key: 'BILIBILI', sessions: 16, bytes: 280_000_000, bytes_in: 250_000_000, bytes_out: 30_000_000, packets: 220_000 },
    { key: 'IMAP', sessions: 15, bytes: 12_000_000, bytes_in: 8_000_000, bytes_out: 4_000_000, packets: 18_000 },
    { key: 'SPOTIFY', sessions: 14, bytes: 180_000_000, bytes_in: 160_000_000, bytes_out: 20_000_000, packets: 145_000 },
    { key: 'REDIS', sessions: 12, bytes: 8_000_000, bytes_in: 3_000_000, bytes_out: 5_000_000, packets: 12_000 },
    { key: 'MYSQL', sessions: 10, bytes: 15_000_000, bytes_in: 5_000_000, bytes_out: 10_000_000, packets: 20_000 },
    { key: 'DROPBOX', sessions: 8, bytes: 55_000_000, bytes_in: 40_000_000, bytes_out: 15_000_000, packets: 45_000 },
    { key: 'SLACK', sessions: 7, bytes: 22_000_000, bytes_in: 14_000_000, bytes_out: 8_000_000, packets: 18_000 },
    { key: 'ZOOM', sessions: 6, bytes: 120_000_000, bytes_in: 80_000_000, bytes_out: 40_000_000, packets: 95_000 },
    { key: 'TELNET', sessions: 5, bytes: 3_000_000, bytes_in: 1_000_000, bytes_out: 2_000_000, packets: 5_000 },
    { key: 'NTP', sessions: 4, bytes: 1_200_000, bytes_in: 600_000, bytes_out: 600_000, packets: 2_500 },
    { key: 'SNMP', sessions: 3, bytes: 800_000, bytes_in: 400_000, bytes_out: 400_000, packets: 1_800 },
    { key: 'DHCP', sessions: 2, bytes: 500_000, bytes_in: 200_000, bytes_out: 300_000, packets: 1_200 },
    { key: 'RDP', sessions: 2, bytes: 6_000_000, bytes_in: 2_000_000, bytes_out: 4_000_000, packets: 8_000 },
    { key: 'KUBERNETES', sessions: 2, bytes: 18_000_000, bytes_in: 10_000_000, bytes_out: 8_000_000, packets: 14_000 },
    { key: 'ICMP', sessions: 12, bytes: 2_400_000, bytes_in: 1_200_000, bytes_out: 1_200_000, packets: 3_600 },
    { key: 'QUIC', sessions: 8, bytes: 320_000_000, bytes_in: 280_000_000, bytes_out: 40_000_000, packets: 260_000 },
    { key: 'SMB', sessions: 5, bytes: 28_000_000, bytes_in: 10_000_000, bytes_out: 18_000_000, packets: 22_000 },
    { key: 'LDAP', sessions: 3, bytes: 5_000_000, bytes_in: 2_000_000, bytes_out: 3_000_000, packets: 6_000 },
    { key: 'POSTGRES', sessions: 2, bytes: 8_000_000, bytes_in: 3_000_000, bytes_out: 5_000_000, packets: 10_000 },
    { key: 'MQTT', sessions: 2, bytes: 1_500_000, bytes_in: 800_000, bytes_out: 700_000, packets: 2_200 },
    { key: 'GRPC', sessions: 4, bytes: 12_000_000, bytes_in: 6_000_000, bytes_out: 6_000_000, packets: 9_000 },
    { key: 'WEIBO', sessions: 15, bytes: 65_000_000, bytes_in: 48_000_000, bytes_out: 17_000_000, packets: 52_000 },
    { key: 'ZHIHU', sessions: 12, bytes: 38_000_000, bytes_in: 28_000_000, bytes_out: 10_000_000, packets: 30_000 },
    { key: 'KUAISHOU', sessions: 10, bytes: 180_000_000, bytes_in: 160_000_000, bytes_out: 20_000_000, packets: 145_000 },
    { key: 'CSDN', sessions: 8, bytes: 22_000_000, bytes_in: 16_000_000, bytes_out: 6_000_000, packets: 18_000 },
    { key: 'IQIYI', sessions: 7, bytes: 250_000_000, bytes_in: 230_000_000, bytes_out: 20_000_000, packets: 200_000 },
    { key: 'TENCENT_VIDEO', sessions: 6, bytes: 220_000_000, bytes_in: 200_000_000, bytes_out: 20_000_000, packets: 175_000 },
    { key: 'HONOR_OF_KINGS', sessions: 5, bytes: 45_000_000, bytes_in: 20_000_000, bytes_out: 25_000_000, packets: 36_000 },
    { key: 'DINGTALK', sessions: 8, bytes: 28_000_000, bytes_in: 16_000_000, bytes_out: 12_000_000, packets: 22_000 },
    { key: 'WEWORK', sessions: 6, bytes: 22_000_000, bytes_in: 12_000_000, bytes_out: 10_000_000, packets: 18_000 },
  ]
  return apps
}

/**
 * 7️⃣ Top 连接排行榜 (top-connections)
 * 
 * 📡 API 接口: GET /traffic/top-connections?n=50
 * 📈 数据规模: Top 50 连接
 * 🎯 使用场景: 流量分析页面的连接详情表格
 * 
 * @returns 按流量排序的连接统计数组（包含五元组和时间信息）
 */
export function mockTopConnections(): Array<{
  key: string
  sessions: number
  bytes: number
  bytes_out: number
  bytes_in: number
  packets: number
  first_seen: string
  last_seen: string
}> {
  const now = Date.now()
  const conns = [
    { key: '192.168.1.100:52341→142.250.80.110:443', sessions: 850, bytes: 520_000_000, bytes_out: 180_000_000, bytes_in: 340_000_000, packets: 420_000 },
    { key: '192.168.1.101:49876→180.101.49.11:443', sessions: 720, bytes: 380_000_000, bytes_out: 120_000_000, bytes_in: 260_000_000, packets: 310_000 },
    { key: '192.168.1.100:52342→8.8.8.8:53', sessions: 680, bytes: 18_000_000, bytes_out: 8_000_000, bytes_in: 10_000_000, packets: 36_000 },
    { key: '192.168.1.102:55123→14.215.177.38:80', sessions: 560, bytes: 280_000_000, bytes_out: 90_000_000, bytes_in: 190_000_000, packets: 230_000 },
    { key: '192.168.1.103:60123→110.242.68.3:443', sessions: 480, bytes: 350_000_000, bytes_out: 110_000_000, bytes_in: 240_000_000, packets: 280_000 },
    { key: '192.168.1.100:52345→20.205.243.166:443', sessions: 420, bytes: 180_000_000, bytes_out: 60_000_000, bytes_in: 120_000_000, packets: 145_000 },
    { key: '192.168.1.104:62345→106.11.68.13:53', sessions: 380, bytes: 12_000_000, bytes_out: 5_000_000, bytes_in: 7_000_000, packets: 24_000 },
    { key: '192.168.1.101:49880→220.181.38.148:8080', sessions: 350, bytes: 220_000_000, bytes_out: 70_000_000, bytes_in: 150_000_000, packets: 180_000 },
    { key: '192.168.1.105:45210→31.13.24.35:443', sessions: 320, bytes: 160_000_000, bytes_out: 55_000_000, bytes_in: 105_000_000, packets: 130_000 },
    { key: '192.168.1.100:52350→74.125.200.94:443', sessions: 290, bytes: 240_000_000, bytes_out: 80_000_000, bytes_in: 160_000_000, packets: 195_000 },
  ]
  return conns.map((c, i) => ({
    ...c,
    first_seen: new Date(now - (i + 1) * 3600_000).toISOString(),
    last_seen: new Date(now - i * 600_000).toISOString(),
  }))
}

/**
 * 8️⃣ Top 域名排行榜 (top-domains)
 * 
 * 📡 API 接口: GET /traffic/top-domains?n=50
 * 📈 数据规模: Top 50 域名
 * 🎯 使用场景: 流量分析页面的域名访问排行
 * 
 * @returns 按访问量排序的域名统计数组
 */
export function mockTopDomains(): Array<{
  key: string
  sessions: number
  bytes: number
  packets: number
}> {
  const domains = [
    { key: 'www.baidu.com', sessions: 5200, bytes: 320_000_000, packets: 450_000 },
    { key: 'www.taobao.com', sessions: 4800, bytes: 280_000_000, packets: 395_000 },
    { key: 'www.qq.com', sessions: 4300, bytes: 250_000_000, packets: 352_000 },
    { key: 'www.alibaba.com', sessions: 3900, bytes: 220_000_000, packets: 310_000 },
    { key: 'www.tencent.com', sessions: 3600, bytes: 195_000_000, packets: 278_000 },
    { key: 'www.huawei.com', sessions: 3300, bytes: 175_000_000, packets: 250_000 },
    { key: 'www.jd.com', sessions: 3000, bytes: 158_000_000, packets: 225_000 },
    { key: 'www.163.com', sessions: 2700, bytes: 142_000_000, packets: 202_000 },
    { key: 'www.sina.com.cn', sessions: 2450, bytes: 128_000_000, packets: 182_000 },
    { key: 'www.sohu.com', sessions: 2200, bytes: 115_000_000, packets: 163_000 },
    { key: 'www.ifeng.com', sessions: 1980, bytes: 103_000_000, packets: 147_000 },
    { key: 'www.360.cn', sessions: 1780, bytes: 92_000_000, packets: 132_000 },
    { key: 'www.csdn.net', sessions: 1600, bytes: 82_000_000, packets: 118_000 },
    { key: 'www.zhihu.com', sessions: 1440, bytes: 73_000_000, packets: 105_000 },
    { key: 'www.douban.com', sessions: 1300, bytes: 65_000_000, packets: 93_000 },
    { key: 'www.bilibili.com', sessions: 1170, bytes: 58_000_000, packets: 83_000 },
    { key: 'www.douyin.com', sessions: 1050, bytes: 52_000_000, packets: 74_000 },
    { key: 'www.kuaishou.com', sessions: 940, bytes: 46_000_000, packets: 66_000 },
    { key: 'www.xiaohongshu.com', sessions: 840, bytes: 41_000_000, packets: 59_000 },
    { key: 'www.meituan.com', sessions: 750, bytes: 36_000_000, packets: 52_000 },
    { key: 'www.dianping.com', sessions: 670, bytes: 32_000_000, packets: 46_000 },
    { key: 'www.ctrip.com', sessions: 600, bytes: 28_000_000, packets: 41_000 },
    { key: 'www.toutiao.com', sessions: 540, bytes: 25_000_000, packets: 37_000 },
    { key: 'www.iqiyi.com', sessions: 480, bytes: 22_000_000, packets: 33_000 },
    { key: 'www.youku.com', sessions: 430, bytes: 19_000_000, packets: 29_000 },
    { key: 'www.google.com', sessions: 2200, bytes: 180_000_000, packets: 255_000 },
    { key: 'www.youtube.com', sessions: 1900, bytes: 155_000_000, packets: 218_000 },
    { key: 'www.facebook.com', sessions: 1300, bytes: 60_000_000, packets: 82_000 },
    { key: 'www.twitter.com', sessions: 1200, bytes: 50_000_000, packets: 68_000 },
    { key: 'www.linkedin.com', sessions: 1100, bytes: 40_000_000, packets: 55_000 },
    { key: 'www.instagram.com', sessions: 1000, bytes: 45_000_000, packets: 62_000 },
    { key: 'www.reddit.com', sessions: 900, bytes: 35_000_000, packets: 48_000 },
    { key: 'www.twitch.tv', sessions: 800, bytes: 180_000_000, packets: 250_000 },
    { key: 'www.spotify.com', sessions: 700, bytes: 150_000_000, packets: 200_000 },
    { key: 'www.dropbox.com', sessions: 600, bytes: 50_000_000, packets: 68_000 },
  ]
  return domains
}

// ╔══════════════════════════════════════════════════════════════╗
// ║🖥️ 第三部分：系统监控类 Mock 数据                             ║
// ╚══════════════════════════════════════════════════════════════╝

/**
 * 9️⃣ 系统信息 (systemInfo)
 * 
 * 📡 API 接口: GET /system-info
 * 🎯 使用场景: 系统设置页面、系统状态面板
 * 
 * @returns 包含操作系统、硬件配置、资源使用率等系统信息
 */
export function mockSystemInfo(): {
  system_time: string
  uptime_seconds: number
  version: string
  go_version: string
  os: string
  arch: string
  num_cpu: number
  hostname: string
  cpu_usage: number
  mem_total: number
  mem_used: number
  mem_usage: number
  disk_total: number
  disk_used: number
  disk_usage: number
  interfaces: Array<{ name: string; status: string; ip: string; mac: string; rx_bytes: number; tx_bytes: number }>
  load_avg_1: number
  load_avg_5: number
  load_avg_15: number
} {
  return {
    system_time: new Date().toISOString(),
    uptime_seconds: 1_320_000,
    version: 'NetSentry v2.5.1',
    go_version: 'go1.22.3',
    os: 'linux',
    arch: 'amd64',
    num_cpu: 8,
    hostname: 'netsentry-probe-01',
    cpu_usage: 45,
    mem_total: 16_777_216_000,
    mem_used: 10_400_000_000,
    mem_usage: 62,
    disk_total: 500_000_000_000,
    disk_used: 190_000_000_000,
    disk_usage: 38,
    interfaces: [
      { name: 'eth0', status: 'up', ip: '192.168.1.100', mac: '00:1A:2B:3C:4D:5E', rx_bytes: 8_500_000_000, tx_bytes: 3_200_000_000 },
      { name: 'eth1', status: 'up', ip: '10.0.0.1', mac: '00:1A:2B:3C:4D:5F', rx_bytes: 2_100_000_000, tx_bytes: 1_500_000_000 },
      { name: 'eth2', status: 'down', ip: '', mac: '00:1A:2B:3C:4D:60', rx_bytes: 0, tx_bytes: 0 },
    ],
    load_avg_1: 0.85,
    load_avg_5: 0.72,
    load_avg_15: 0.65,
  }
}

// ╔══════════════════════════════════════════════════════════════╗
// ║💾 第四部分：存储管理类 Mock 数据 ✨ 新增                     ║
// ╚══════════════════════════════════════════════════════════════╝

/**
 * 🔟 存储概况数据 (storageOverview) ✨ 新增
 * 
 * 📡 API 接口: GET /storage/overview
 * 🎯 使用页面: 系统维护 → 存储概况 (SmStorageOverviewView.vue)
 * 
 * 📊 数据内容:
 *   ├── 总容量与使用率（圆环图）
 *   ├── 读写速率时序图（折线图）
 *   ├── 存储池列表（ntmlog, ntmpcap）
 *   └── 硬盘概况表（sda, sdb, sdc）
 * 
 * 📈 数据规模:
 *   • 存储池: 2 条记录
 *   • 硬盘: 3 条记录  
 *   • 速率数据: 60 个时间点
 * 
 * @returns 完整的存储概况对象（容量、使用率、存储池、硬盘、速率数据）
 */
export function mockStorageOverview(): {
  totalCapacity: string
  usedPct: string
  freePct: string
  pendingFiles: number
  pools: Array<{
    name: string
    total: string
    used: string
    free: string
    pct: number
    indexMin: string
    indexMax: string
  }>
  disks: Array<{
    name: string
    model: string
    firmware: string
    capacity: string
    rpm: string
    health: string
    badSectors: number
    temp: string
    readBps: number
    writeBps: number
    ioBusy: number
  }>
  rateData: Array<{ t: string; read: number; write: number }>
} {
  const tsList = timeSeries(60, 5)
  const rateSeed = timeSeed(888)
  const rateData = tsList.map((ts, i) => {
    const rng = seededRandom(rateSeed + i)
    const readBase = 800 + Math.sin(i * 0.3) * 400 + rng() * 300
    const writeBase = 200 + Math.cos(i * 0.25) * 100 + rng() * 80
    return {
      t: new Date(ts).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' }),
      read: Math.max(0, Math.round(readBase)),
      write: Math.max(0, Math.round(writeBase)),
    }
  })

  return {
    totalCapacity: '161.89 T',
    usedPct: '76.82',
    freePct: '23.18',
    pendingFiles: 1,
    pools: [
      {
        name: 'ntmlog',
        total: '1.9T',
        used: '1.6T',
        free: '248G',
        pct: 87,
        indexMin: '2026-06-25/15:14:49',
        indexMax: '2026-07-27/08:50:47',
      },
      {
        name: 'ntmpcap',
        total: '161T',
        used: '122T',
        free: '39T',
        pct: 76,
        indexMin: '2026-06-01/05:28:13',
        indexMax: '2025-07-27/08:51:03',
      },
    ],
    disks: [
      {
        name: 'sda',
        model: 'KINGSTON / 50026B76848E3E1C',
        firmware: 'SBFK62A3',
        capacity: '119.24 G',
        rpm: '',
        health: '正常',
        badSectors: 0,
        temp: '34 °C',
        readBps: 0,
        writeBps: 0,
        ioBusy: 0.0,
      },
      {
        name: 'sdb',
        model: 'Samsung / S3RPN0W47716GA',
        firmware: 'SV002B6Q',
        capacity: '1.82 T',
        rpm: '',
        health: '正常',
        badSectors: 0,
        temp: '39 °C',
        readBps: 0,
        writeBps: 0,
        ioBusy: 0.0,
      },
      {
        name: 'sdc',
        model: 'AVAGO / 001f88cdab9ec5a308d19a126b...',
        firmware: '',
        capacity: '160.07 T',
        rpm: '',
        health: '正常',
        badSectors: 0,
        temp: '0 °C',
        readBps: 0,
        writeBps: 63.96e6,
        ioBusy: 8.0,
      },
    ],
    rateData,
  }
}

// ╔══════════════════════════════════════════════════════════════╗
// ║🌐 第五部分：域名概况类 Mock 数据 ✨ 新增                     ║
// ╚══════════════════════════════════════════════════════════════╝

/**
 * 1️⃣1️⃣ 域名概况数据 (domainOverview) ✨ 新增
 * 
 * 📡 API 接口: GET /domain/overview
 * 🎯 使用页面: 域名概况 → 域名概况标签页
 * 
 * 📊 数据内容:
 *   ├── 域名列表（共30711条，此处返回前35条示例）
 *   ├── 每条记录包含：域名、请求IP、地理位置、端口等
 *   └── 请求数统计：总数、DNS/HTTP/HTTPS、HTTP状态码分布
 * 
 * @returns 域名概况数组（35条示例数据）
 */
export function mockDomainOverview(): Array<{
  domain: string
  requestIp: string
  location: string
  port: number | string
  lastVisitTime: string
  totalRequests: number
  dnsRequests: number
  httpRequests: number
  httpsRequests: number
  http2xx: number
  http3xx: number
  http4xx: number
  http5xx: number
}> {
  const locations = ['北京教育网/清华大学', '新泽西', '保留', '广东广州', '北京百度/电信', '北京中国联通']
  
  return [
    { domain: 'mirrors.tuna.tsinghua.edu.cn', requestIp: '101.6.15.130', location: '北京教育网/清华大学', port: '53,443,80,873,22222', lastVisitTime: '2026-07-27/09:29:02', totalRequests: 1350690401, dnsRequests: 225262018, httpRequests: 90852654, httpsRequests: 1034454368, http2xx: 13687356, http3xx: 11356051, http4xx: 65698012, http5xx: 1235 },
    { domain: 'github.com', requestIp: '101.6.6.6', location: '新泽西', port: '443,80', lastVisitTime: '2026-07-27/09:28:45', totalRequests: 987654321, dnsRequests: 156789012, httpRequests: 45678901, httpsRequests: 876543210, http2xx: 8976543, http3xx: 2345678, http4xx: 34567890, http5xx: 567 },
    { domain: 'www.baidu.com', requestIp: '91.127.0.0', location: '保留', port: '443,80', lastVisitTime: '2026-07-27/09:28:30', totalRequests: 876543210, dnsRequests: 134567890, httpRequests: 56789012, httpsRequests: 765432109, http2xx: 7654321, http3xx: 2123456, http4xx: 45678901, http5xx: 432 },
    { domain: 'cdn.jsdelivr.net', requestIp: '101.6.15.130', location: '广东广州', port: '443', lastVisitTime: '2026-07-27/09:28:15', totalRequests: 765432109, dnsRequests: 123456789, httpRequests: 34567890, httpsRequests: 654321098, http2xx: 6543210, http3xx: 1987654, http4xx: 23456789, http5xx: 321 },
    { domain: 'registry.npmjs.org', requestIp: '101.6.6.6', location: '北京百度/电信', port: '443', lastVisitTime: '2026-07-27/09:28:00', totalRequests: 654321098, dnsRequests: 112345678, httpRequests: 23456789, httpsRequests: 543210987, http2xx: 5432098, http3xx: 1765432, http4xx: 19876543, http5xx: 234 },
    { domain: 'api.openai.com', requestIp: '91.127.0.0', location: '北京中国联通', port: '443', lastVisitTime: '2026-07-27/09:27:45', totalRequests: 543210987, dnsRequests: 101234567, httpRequests: 12345678, httpsRequests: 432109876, http2xx: 4320987, http3xx: 1543210, http4xx: 16543210, http5xx: 178 },
    { domain: 'fonts.googleapis.com', requestIp: '101.6.15.130', location: '北京教育网/清华大学', port: '443', lastVisitTime: '2026-07-27/09:27:30', totalRequests: 432109876, dnsRequests: 90123456, httpRequests: 11234567, httpsRequests: 321098765, http2xx: 3209876, http3xx: 1321098, http4xx: 13210987, http5xx: 145 },
    { domain: 'cdnjs.cloudflare.com', requestIp: '101.6.6.6', location: '新泽西', port: '443', lastVisitTime: '2026-07-27/09:27:15', totalRequests: 321098765, dnsRequests: 80123456, httpRequests: 10123456, httpsRequests: 210987654, http2xx: 2098765, http3xx: 1109876, http4xx: 10987654, http5xx: 123 },
    { domain: 'www.google.com', requestIp: '91.127.0.0', location: '保留', port: '443', lastVisitTime: '2026-07-27/09:27:00', totalRequests: 210987654, dnsRequests: 70123456, httpRequests: 9012345, httpsRequests: 109876543, http2xx: 1987654, http3xx: 998765, http4xx: 8765432, http5xx: 102 },
    { domain: 'unpkg.com', requestIp: '101.6.15.130', location: '广东广州', port: '443', lastVisitTime: '2026-07-27/09:26:45', totalRequests: 109876543, dnsRequests: 60123456, httpRequests: 8012345, httpsRequests: 98765432, http2xx: 987654, http3xx: 887654, http4xx: 7654321, http5xx: 89 },
    { domain: 'cdn.staticfile.org', requestIp: '101.6.6.6', location: '北京百度/电信', port: '443', lastVisitTime: '2026-07-27/09:26:30', totalRequests: 98765432, dnsRequests: 50123456, httpRequests: 7012345, httpsRequests: 87654321, http2xx: 876543, http3xx: 776543, http4xx: 6543210, http5xx: 78 },
    { domain: 'pypi.org', requestIp: '91.127.0.0', location: '北京中国联通', port: '443', lastVisitTime: '2026-07-27/09:26:15', totalRequests: 87654321, dnsRequests: 40123456, httpRequests: 6012345, httpsRequests: 76543210, http2xx: 765432, http3xx: 665432, http4xx: 5432109, http5xx: 67 },
    { domain: 'crates.io', requestIp: '101.6.15.130', location: '北京教育网/清华大学', port: '443', lastVisitTime: '2026-07-27/09:26:00', totalRequests: 76543210, dnsRequests: 30123456, httpRequests: 5012345, httpsRequests: 65432109, http2xx: 654321, http3xx: 554321, http4xx: 4321098, http5xx: 56 },
    { domain: 'pkg.go.dev', requestIp: '101.6.6.6', location: '新泽西', port: '443', lastVisitTime: '2026-07-27/09:25:45', totalRequests: 65432109, dnsRequests: 20123456, httpRequests: 4012345, httpsRequests: 54321098, http2xx: 543210, http3xx: 443210, http4xx: 3210987, http5xx: 45 },
    { domain: 'rubygems.org', requestIp: '91.127.0.0', location: '保留', port: '443', lastVisitTime: '2026-07-27/09:25:30', totalRequests: 54321098, dnsRequests: 15123456, httpRequests: 3012345, httpsRequests: 43210987, http2xx: 432109, http3xx: 332109, http4xx: 2109876, http5xx: 34 },
    { domain: 'maven.apache.org', requestIp: '101.6.15.130', location: '广东广州', port: '443,80', lastVisitTime: '2026-07-27/09:25:15', totalRequests: 43210987, dnsRequests: 12123456, httpRequests: 2012345, httpsRequests: 32109876, http2xx: 321098, http3xx: 221098, http4xx: 1098765, http5xx: 23 },
    { domain: 'docker.io', requestIp: '101.6.6.6', location: '北京百度/电信', port: '443', lastVisitTime: '2026-07-27/09:25:00', totalRequests: 32109876, dnsRequests: 10123456, httpRequests: 1512345, httpsRequests: 21098765, http2xx: 210987, http3xx: 110987, http4xx: 987654, http5xx: 12 },
    { domain: 'gcr.io', requestIp: '91.127.0.0', location: '北京中国联通', port: '443', lastVisitTime: '2026-07-27/09:24:45', totalRequests: 21098765, dnsRequests: 8012345, httpRequests: 1012345, httpsRequests: 10987654, http2xx: 109876, http3xx: 99876, http4xx: 876543, http5xx: 11 },
    { domain: 'quay.io', requestIp: '101.6.15.130', location: '北京教育网/清华大学', port: '443', lastVisitTime: '2026-07-27/09:24:30', totalRequests: 10987654, dnsRequests: 7012345, httpRequests: 901234, httpsRequests: 9876543, http2xx: 98765, http3xx: 88765, http4xx: 765432, http5xx: 10 },
    { domain: 'ghcr.io', requestIp: '101.6.6.6', location: '新泽西', port: '443', lastVisitTime: '2026-07-27/09:24:15', totalRequests: 9876543, dnsRequests: 6012345, httpRequests: 801234, httpsRequests: 8765432, http2xx: 87654, http3xx: 77654, http4xx: 654321, http5xx: 9 },
    { domain: 'cloudflare.com', requestIp: '91.127.0.0', location: '保留', port: '443,80', lastVisitTime: '2026-07-27/09:24:00', totalRequests: 8765432, dnsRequests: 5012345, httpRequests: 701234, httpsRequests: 7654321, http2xx: 76543, http3xx: 66543, http4xx: 543210, http5xx: 8 },
    { domain: 'fastly.net', requestIp: '101.6.15.130', location: '广东广州', port: '443', lastVisitTime: '2026-07-27/09:23:45', totalRequests: 7654321, dnsRequests: 4012345, httpRequests: 601234, httpsRequests: 6543210, http2xx: 65432, http3xx: 55432, http4xx: 432109, http5xx: 7 },
    { domain: 'akamai.net', requestIp: '101.6.6.6', location: '北京百度/电信', port: '443', lastVisitTime: '2026-07-27/09:23:30', totalRequests: 6543210, dnsRequests: 3012345, httpRequests: 501234, httpsRequests: 5432109, http2xx: 54321, http3xx: 44321, http4xx: 321098, http5xx: 6 },
    { domain: 'aws.amazon.com', requestIp: '91.127.0.0', location: '北京中国联通', port: '443', lastVisitTime: '2026-07-27/09:23:15', totalRequests: 5432109, dnsRequests: 2012345, httpRequests: 401234, httpsRequests: 4321098, http2xx: 43210, http3xx: 33210, http4xx: 210987, http5xx: 5 },
    { domain: 'azure.microsoft.com', requestIp: '101.6.15.130', location: '北京教育网/清华大学', port: '443', lastVisitTime: '2026-07-27/09:23:00', totalRequests: 4321098, dnsRequests: 1512345, httpRequests: 301234, httpsRequests: 3210987, http2xx: 32109, http3xx: 22109, http4xx: 109876, http5xx: 4 },
    { domain: 'gcp.cloud.google', requestIp: '101.6.6.6', location: '新泽西', port: '443', lastVisitTime: '2026-07-27/09:22:45', totalRequests: 3210987, dnsRequests: 1012345, httpRequests: 201234, httpsRequests: 2109876, http2xx: 21098, http3xx: 11098, http4xx: 98765, http5xx: 3 },
    { domain: 'aliyun.com', requestIp: '91.127.0.0', location: '保留', port: '443,80', lastVisitTime: '2026-07-27/09:22:30', totalRequests: 2109876, dnsRequests: 801234, httpRequests: 151234, httpsRequests: 1098765, http2xx: 10987, http3xx: 9987, http4xx: 87654, http5xx: 2 },
    { domain: 'tencentcloud.com', requestIp: '101.6.15.130', location: '广东广州', port: '443', lastVisitTime: '2026-07-27/09:22:15', totalRequests: 1098765, dnsRequests: 701234, httpRequests: 101234, httpsRequests: 987654, http2xx: 9876, http3xx: 8876, http4xx: 76543, http5xx: 1 },
    { domain: 'huaweicloud.com', requestIp: '101.6.6.6', location: '北京百度/电信', port: '443', lastVisitTime: '2026-07-27/09:22:00', totalRequests: 987654, dnsRequests: 601234, httpRequests: 90123, httpsRequests: 876543, http2xx: 8765, http3xx: 7765, http4xx: 65432, http5xx: 1 },
    { domain: 'vercel.com', requestIp: '91.127.0.0', location: '北京中国联通', port: '443', lastVisitTime: '2026-07-27/09:21:45', totalRequests: 876543, dnsRequests: 501234, httpRequests: 80123, httpsRequests: 765432, http2xx: 7654, http3xx: 6654, http4xx: 54321, http5xx: 1 },
    { domain: 'netlify.com', requestIp: '101.6.15.130', location: '北京教育网/清华大学', port: '443', lastVisitTime: '2026-07-27/09:21:30', totalRequests: 765432, dnsRequests: 401234, httpRequests: 70123, httpsRequests: 654321, http2xx: 6543, http3xx: 5543, http4xx: 43210, http5xx: 0 },
    { domain: 'vercel.net', requestIp: '101.6.6.6', location: '新泽西', port: '443', lastVisitTime: '2026-07-27/09:21:15', totalRequests: 654321, dnsRequests: 301234, httpRequests: 60123, httpsRequests: 543210, http2xx: 5432, http3xx: 4432, http4xx: 32109, http5xx: 0 },
    { domain: 'netlify.app', requestIp: '91.127.0.0', location: '保留', port: '443', lastVisitTime: '2026-07-27/09:21:00', totalRequests: 543210, dnsRequests: 201234, httpRequests: 50123, httpsRequests: 432109, http2xx: 4321, http3xx: 3321, http4xx: 21098, http5xx: 0 },
    { domain: 'pages.dev', requestIp: '101.6.15.130', location: '广东广州', port: '443', lastVisitTime: '2026-07-27/09:20:45', totalRequests: 432109, dnsRequests: 151234, httpRequests: 40123, httpsRequests: 321098, http2xx: 3210, http3xx: 2210, http4xx: 10987, http5xx: 0 },
    { domain: 'surge.sh', requestIp: '101.6.6.6', location: '北京百度/电信', port: '443', lastVisitTime: '2026-07-27/09:20:30', totalRequests: 321098, dnsRequests: 101234, httpRequests: 30123, httpsRequests: 210987, http2xx: 2109, http3xx: 1109, http4xx: 9876, http5xx: 0 },
    { domain: 'render.com', requestIp: '91.127.0.0', location: '北京中国联通', port: '443', lastVisitTime: '2026-07-27/09:20:15', totalRequests: 210987, dnsRequests: 80123, httpRequests: 20123, httpsRequests: 109876, http2xx: 1098, http3xx: 998, http4xx: 8765, http5xx: 0 },
    { domain: 'railway.app', requestIp: '101.6.15.130', location: '北京教育网/清华大学', port: '443', lastVisitTime: '2026-07-27/09:20:00', totalRequests: 109876, dnsRequests: 70123, httpRequests: 10123, httpsRequests: 98765, http2xx: 987, http3xx: 887, http4xx: 7654, http5xx: 0 },
  ]
}

/**
 * 1️⃣2️⃣ 历史请求数据 (historyRequests) ✨ 新增
 * 
 * 📡 API 接口: GET /domain/history
 * 🎯 使用页面: 域名概况 → 历史请求标签页
 * 
 * 📊 数据内容:
 *   ├── 历史请求列表（共25132条，此处返回前35条示例）
 *   ├── 支持IPv4/IPv6切换筛选
 *   └── 包含源IP、目标IP、端口等多维度信息
 * 
 * @returns 历史请求数组（35条示例数据）
 */
export function mockHistoryRequests(): Array<{
  domain: string
  requestIp: string
  location: string
  port: number | string
  lastVisitTime: string
  totalRequests: number
  dnsRequests: number
  httpRequests: number
  httpsRequests: number
  http2xx: number
  http3xx: number
  http4xx: number
  http5xx: number
}> {
  const domains = ['api.example.com', 'static.example.com', 'cdn.example.com', 'img.example.com', 'video.example.com']
  const ips = ['101.6.15.130', '101.6.6.6', '91.127.0.0']
  
  return Array.from({ length: 35 }, (_, i) => ({
    domain: domains[i % domains.length],
    requestIp: ips[i % ips.length],
    location: ['BGP', '北京教育网/清华大学'][i % 2],
    port: [80, 443, 53][i % 3],
    lastVisitTime: `2026-07-27/${String(9 + Math.floor(i / 5)).padStart(2, '0')}:${String(4 + (i % 16)).padStart(2, '0')}:${String(i * 13 % 60).padStart(2, '0')}`,
    totalRequests: Math.floor(Math.random() * 100000000) + 1000000,
    dnsRequests: Math.floor(Math.random() * 20000000) + 100000,
    httpRequests: Math.floor(Math.random() * 10000000) + 50000,
    httpsRequests: Math.floor(Math.random() * 80000000) + 500000,
    http2xx: Math.floor(Math.random() * 9000000) + 40000,
    http3xx: Math.floor(Math.random() * 2000000) + 10000,
    http4xx: Math.floor(Math.random() * 30000000) + 200000,
    http5xx: Math.floor(Math.random() * 2000) + 10,
  }))
}

/**
 * 1️⃣3️⃣ 域名差量数据 (domainDiff) ✨ 新增
 * 
 * 📡 API 接口: GET /domain/diff
 * 🎯 使用页面: 域名概况 → 域名差量标签页
 * 
 * 📊 数据内容:
 *   ├── 两个时间段的对比数据（共40215条，此处返回前35条示例）
 *   ├── 每个时间段独立统计各维度指标
 *   └── 计算差值用于对比分析
 * 
 * @returns 域名差量数组（35条示例数据，含两个时间段对比）
 */
export function mockDomainDiff(): Array<{
  domain: string
  requestIp: string
  location: string
  port: number | string
  totalReq1: number
  totalReq2: number
  dnsReq1: number
  dnsReq2: number
  req20x1: number
  req20x2: number
  req30x1: number
  req30x2: number
  req40x1: number
  req40x2: number
  req50x1: number
  req50x2: number
  https1: number
  https2: number
  errorDiff: number
}> {
  const domains = ['service.api.com', 'data.service.com', 'web.service.com', 'app.service.com', 'mobile.service.com']
  const ips = ['101.6.6.6', '101.6.15.130']
  
  return Array.from({ length: 35 }, (_, i) => {
    const baseTotal = Math.floor(Math.random() * 50000000) + 1000000
    const variation = Math.floor((Math.random() - 0.5) * baseTotal * 0.3)
    
    return {
      domain: domains[i % domains.length],
      requestIp: ips[i % ips.length],
      location: 'BGP',
      port: [80, 443, 53][i % 3],
      totalReq1: baseTotal,
      totalReq2: baseTotal + variation,
      dnsReq1: Math.floor(baseTotal * 0.15),
      dnsReq2: Math.floor((baseTotal + variation) * 0.15),
      req20x1: Math.floor(baseTotal * 0.08),
      req20x2: Math.floor((baseTotal + variation) * 0.08),
      req30x1: Math.floor(baseTotal * 0.02),
      req30x2: Math.floor((baseTotal + variation) * 0.02),
      req40x1: Math.floor(baseTotal * 0.25),
      req40x2: Math.floor((baseTotal + variation) * 0.26),
      req50x1: Math.floor(Math.random() * 1000),
      req50x2: Math.floor(Math.random() * 1200),
      https1: Math.floor(baseTotal * 0.75),
      https2: Math.floor((baseTotal + variation) * 0.74),
      errorDiff: variation,
    }
  })
}

/**
 * 1️⃣4️⃣ 域名趋势数据 (domainTrend) ✨ 新增
 * 
 * 📡 API 接口: GET /domain/trend
 * 🎯 使用页面: 域名概况 → 域名趋势标签页
 * 
 * 📊 数据内容:
 *   ├── 活跃域名个数时序数据（折线图）
 *   ├── 域名请求数堆叠面积图（按状态码分类）
 *   └── 时间范围：最近15分钟，每分钟一个数据点
 * 
 * @returns 趋势数据对象（包含活跃域名和请求数两个时序数组）
 */
export function mockDomainTrend(): {
  activeDomains: Array<{ time: string; count: number }>
  requests: Array<{
    time: string
    all: number
    https20x: number
    http20x: number
    http30x: number
    http50x: number
  }>
} {
  const now = new Date('2026-07-27 09:20:56')
  const activeDomains = []
  const requests = []
  
  for (let i = 14; i >= 0; i--) {
    const time = new Date(now.getTime() - i * 60000)
    const timeStr = `${time.getFullYear()}-${String(time.getMonth() + 1).padStart(2, '0')}-${String(time.getDate()).padStart(2, '0')} ${String(time.getHours()).padStart(2, '0')}:${String(time.getMinutes()).padStart(2, '0')}:${String(time.getSeconds()).padStart(2, '0')}`
    
    const baseActive = 28000 + Math.floor(Math.random() * 4000)
    const baseAll = 1500000 + Math.floor(Math.random() * 500000)
    
    activeDomains.push({
      time: timeStr,
      count: baseActive,
    })
    
    requests.push({
      time: timeStr,
      all: baseAll,
      https20x: Math.floor(baseAll * 0.68),
      http20x: Math.floor(baseAll * 0.06),
      http30x: Math.floor(baseAll * 0.02),
      http50x: Math.floor(baseAll * 0.001),
    })
  }
  
  return { activeDomains, requests }
}