<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="4">
        <StatCard label="引擎状态" :value="status?.enabled ? '运行中' : '未启用'" :tone="status?.enabled ? '#22c55e' : '#94a3b8'" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="DNS异常" :value="String(status?.latest_dns_count ?? 0)" tone="#ef4444" sub="最近一次检测" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="心跳检测" :value="String(status?.latest_beaconing_count ?? 0)" tone="#f59e0b" sub="C2回连嫌疑" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="风险域名" :value="String(status?.latest_domain_risk_count ?? 0)" tone="#8b5cf6" sub="域名评分" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="安全事件" :value="String(status?.latest_incident_count ?? 0)" tone="#ef4444" sub="关联攻击链" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="每日报告" :value="status?.has_daily_stats ? '已生成' : '暂无'" :tone="status?.has_daily_stats ? '#22c55e' : '#94a3b8'" />
      </el-col>
    </el-row>

    <!-- module status -->
    <el-row :gutter="14" style="margin-bottom: 14px;">
      <el-col :span="12">
        <el-card shadow="never">
          <template #header><span>分析模块状态</span></template>
          <el-descriptions :column="2" border size="small">
            <el-descriptions-item label="DNS异常检测">
              <el-tag :type="status?.dns_anomaly ? 'success' : 'info'" size="small">{{ status?.dns_anomaly ? '已启用' : '未启用' }}</el-tag>
            </el-descriptions-item>
            <el-descriptions-item label="心跳(Beaconing)检测">
              <el-tag :type="status?.beaconing ? 'success' : 'info'" size="small">{{ status?.beaconing ? '已启用' : '未启用' }}</el-tag>
            </el-descriptions-item>
            <el-descriptions-item label="域名风险评估">
              <el-tag :type="status?.domain_risk ? 'success' : 'info'" size="small">{{ status?.domain_risk ? '已启用' : '未启用' }}</el-tag>
            </el-descriptions-item>
            <el-descriptions-item label="事件关联器">
              <el-tag :type="status?.correlator ? 'success' : 'info'" size="small">{{ status?.correlator ? '已启用' : '未启用' }}</el-tag>
            </el-descriptions-item>
            <el-descriptions-item label="每日报告">
              <el-tag :type="status?.daily_report ? 'success' : 'info'" size="small">{{ status?.daily_report ? '已启用' : '未启用' }}</el-tag>
            </el-descriptions-item>
          </el-descriptions>
        </el-card>
      </el-col>
      <el-col :span="12">
        <el-card shadow="never">
          <template #header><span>手动触发分析</span></template>
          <div class="manual-triggers">
            <el-button size="small" type="primary" :loading="running === 'dns_anomaly'" @click="runAnalyzer('dns_anomaly')">DNS异常</el-button>
            <el-button size="small" type="warning" :loading="running === 'beaconing'" @click="runAnalyzer('beaconing')">心跳检测</el-button>
            <el-button size="small" type="danger" :loading="running === 'domain_risk'" @click="runAnalyzer('domain_risk')">域名风险</el-button>
            <el-button size="small" :loading="running === 'correlator'" @click="runAnalyzer('correlator')">事件关联</el-button>
            <el-button size="small" :loading="running === 'daily_report'" @click="runAnalyzer('daily_report')">每日报告</el-button>
          </div>
          <el-alert v-if="runResult" :title="runResult" type="success" show-icon closable style="margin-top: 10px;" @close="runResult = ''" />
          <el-alert v-if="runError" :title="runError" type="error" show-icon closable style="margin-top: 10px;" @close="runError = ''" />
        </el-card>
      </el-col>
    </el-row>

    <!-- daily stats summary when available -->
    <el-card v-if="daily && daily.available !== false" shadow="never" style="margin-bottom: 14px;">
      <template #header><span>今日安全态势 — {{ daily.date }}</span></template>
      <el-row :gutter="14">
        <el-col :xs="12" :md="4">
          <div class="daily-stat">
            <div class="daily-stat-val" :style="{ color: riskColor(daily.risk_score) }">{{ (daily.risk_score * 100).toFixed(0) }}</div>
            <div class="daily-stat-label">风险评分</div>
          </div>
        </el-col>
        <el-col :xs="12" :md="4">
          <div class="daily-stat"><div class="daily-stat-val">{{ fmtNum(daily.total_flows) }}</div><div class="daily-stat-label">总流量</div></div>
        </el-col>
        <el-col :xs="12" :md="4">
          <div class="daily-stat"><div class="daily-stat-val">{{ fmtNum(daily.unique_src_ips) }}</div><div class="daily-stat-label">源IP</div></div>
        </el-col>
        <el-col :xs="12" :md="4">
          <div class="daily-stat"><div class="daily-stat-val" style="color:#ef4444">{{ daily.alert_critical }}</div><div class="daily-stat-label">严重告警</div></div>
        </el-col>
        <el-col :xs="12" :md="4">
          <div class="daily-stat"><div class="daily-stat-val" style="color:#f59e0b">{{ daily.alert_warning }}</div><div class="daily-stat-label">警告</div></div>
        </el-col>
        <el-col :xs="12" :md="4">
          <div class="daily-stat"><div class="daily-stat-val">{{ daily.ioc_hit_count }}</div><div class="daily-stat-label">IOC命中</div></div>
        </el-col>
      </el-row>
    </el-card>

    <!-- quick-nav cards -->
    <el-row :gutter="14">
      <el-col :xs="12" :md="8" v-for="item in navItems" :key="item.path">
        <el-card shadow="hover" class="nav-card" @click="$router.push(item.path)">
          <div class="nav-card-inner">
            <el-icon :size="28" :color="item.color"><component :is="item.icon" /></el-icon>
            <div>
              <div class="nav-card-title">{{ item.title }}</div>
              <div class="nav-card-desc">{{ item.desc }}</div>
            </div>
          </div>
        </el-card>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, markRaw } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { AnalysisStatus, SecurityDailyStats } from '@/api/types'
import { Warning, Connection, Compass, WarningFilled, DataAnalysis, Calendar, Monitor, Lock, User, Link, Aim, TrendCharts } from '@element-plus/icons-vue'

const status = ref<AnalysisStatus | null>(null)
const daily = ref<SecurityDailyStats | null>(null)
const running = ref('')
const runResult = ref('')
const runError = ref('')

const navItems = [
  { path: '/sec/analysis/dns-anomaly', title: 'DNS异常检测', desc: '检测DGA域名、NXDOMAIN风暴、DNS隧道', color: '#ef4444', icon: markRaw(Warning) },
  { path: '/sec/analysis/http-anomaly', title: 'HTTP异常检测', desc: 'WebShell探测、异常UA、数据外泄检测', color: '#ea580c', icon: markRaw(Monitor) },
  { path: '/sec/analysis/tls-anomaly', title: 'TLS异常检测', desc: '自签名证书、JA3指纹、证书过期、TLS降级', color: '#0891b2', icon: markRaw(Lock) },
  { path: '/sec/analysis/beaconing', title: '心跳检测', desc: '检测C2回连模式、周期性通信', color: '#f59e0b', icon: markRaw(Connection) },
  { path: '/sec/analysis/domain-risk', title: '域名风险评估', desc: '综合DGA评分、IOC匹配、访问量评估', color: '#8b5cf6', icon: markRaw(Compass) },
  { path: '/sec/analysis/host-baseline', title: '主机行为基线', desc: '内部主机画像、偏离检测、新设备上线', color: '#2563eb', icon: markRaw(User) },
  { path: '/sec/analysis/traffic-cluster', title: '流量模式聚类', desc: '流特征聚类、孤立点检测、异常流量标记', color: '#059669', icon: markRaw(TrendCharts) },
  { path: '/sec/analysis/kill-chain', title: '攻击链映射', desc: 'Kill Chain阶段分布、多源关联攻击链重建', color: '#dc2626', icon: markRaw(Link) },
  { path: '/sec/analysis/scenarios', title: '场景检测', desc: '8种预定义攻击场景检测（C2/DGA/SSH暴破/DNS隧道等）', color: '#7c3aed', icon: markRaw(Aim) },
  { path: '/sec/analysis/incidents', title: '安全事件关联', desc: '多阶段攻击链自动关联、MITRE ATT&CK映射', color: '#b91c1c', icon: markRaw(WarningFilled) },
  { path: '/sec/analysis/daily-stats', title: '每日安全报告', desc: '流量、告警、IOC命中汇总', color: '#64748b', icon: markRaw(Calendar) },
]

function fmtNum(n: number) {
  if (n >= 1e9) return (n / 1e9).toFixed(1) + 'B'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(n)
}
function riskColor(s: number) {
  if (s >= 0.7) return '#ef4444'
  if (s >= 0.4) return '#f59e0b'
  return '#22c55e'
}

async function load() {
  try { status.value = await api.analysisStatus() } catch {}
  try { daily.value = await api.analysisDailyStats() } catch {}
}

async function runAnalyzer(name: string) {
  running.value = name
  runResult.value = ''
  runError.value = ''
  try {
    const r = await api.analysisRunManual(name)
    runResult.value = `${name} 完成`
    await load()
  } catch (e: any) {
    runError.value = e.message || String(e)
  } finally {
    running.value = ''
  }
}

onMounted(load)
</script>

<style scoped>
.page { padding: 0; }
.kpi-row { margin-bottom: 14px; }
.manual-triggers { display: flex; gap: 8px; flex-wrap: wrap; }
.daily-stat { text-align: center; padding: 8px 0; }
.daily-stat-val { font-size: 28px; font-weight: 700; line-height: 1.2; }
.daily-stat-label { font-size: 12px; color: #94a3b8; margin-top: 2px; }
.nav-card { cursor: pointer; margin-bottom: 14px; transition: transform .15s; }
.nav-card:hover { transform: translateY(-2px); }
.nav-card-inner { display: flex; align-items: center; gap: 14px; }
.nav-card-title { font-size: 15px; font-weight: 600; }
.nav-card-desc { font-size: 12px; color: #94a3b8; margin-top: 2px; }
</style>
