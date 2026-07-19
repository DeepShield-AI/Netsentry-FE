<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="6">
        <StatCard label="场景总数" :value="String(scenarios.length)" tone="#2563eb" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="已触发" :value="String(triggeredCount)" tone="#ef4444" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="高优先级" :value="String(highPriority)" tone="#dc2626" />
      </el-col>
      <el-col :xs="12" :md="6">
        <StatCard label="告警总数" :value="String(totalAlerts)" tone="#f59e0b" />
      </el-col>
    </el-row>

    <el-card shadow="never" style="margin-bottom: 14px;">
      <template #header>
        <div class="hdr">
          <span>预定义场景检测 (A4-3)</span>
          <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
        </div>
      </template>
      <el-table :data="scenarios" stripe size="small" v-loading="loading">
        <el-table-column prop="name" label="场景名称" width="160">
          <template #default="{ row }">
            <span style="font-weight: 600;">{{ row.name }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="priority" label="优先级" width="80">
          <template #default="{ row }">
            <el-tag :type="row.priority === '高' ? 'danger' : 'warning'" size="small">{{ row.priority }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="conditions" label="组合条件" min-width="300" show-overflow-tooltip />
        <el-table-column prop="triggered" label="状态" width="100">
          <template #default="{ row }">
            <el-tag v-if="row.matchCount > 0" type="danger" size="small" effect="dark">{{ row.matchCount }} 命中</el-tag>
            <el-tag v-else type="success" size="small">正常</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="matchCount" label="命中数" width="80" sortable />
        <el-table-column label="关联数据" min-width="200">
          <template #default="{ row }">
            <div v-if="row.evidence.length" class="evidence-list">
              <el-tag v-for="(e, i) in row.evidence.slice(0, 3)" :key="i" size="small" type="info" style="margin:1px 2px;">{{ e }}</el-tag>
              <span v-if="row.evidence.length > 3" class="muted small"> +{{ row.evidence.length - 3 }}</span>
            </div>
            <span v-else class="muted">暂无</span>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-row :gutter="14">
      <el-col :xs="24" :md="12">
        <el-card shadow="never">
          <template #header><span>评分公式 — 设计文档 A4-2</span></template>
          <div class="formula">
            <code>incident_score = Σ(stage_weight × alert_severity × ioc_confidence)</code>
          </div>
          <el-descriptions :column="2" border size="small" style="margin-top: 10px;">
            <el-descriptions-item label="Recon 权重">1</el-descriptions-item>
            <el-descriptions-item label="Delivery 权重">2</el-descriptions-item>
            <el-descriptions-item label="Exploit 权重">3</el-descriptions-item>
            <el-descriptions-item label="Install 权重">4</el-descriptions-item>
            <el-descriptions-item label="C2 权重">5</el-descriptions-item>
            <el-descriptions-item label="Lateral 权重">4</el-descriptions-item>
            <el-descriptions-item label="Exfil 权重">5</el-descriptions-item>
          </el-descriptions>
        </el-card>
      </el-col>
      <el-col :xs="24" :md="12">
        <el-card shadow="never">
          <template #header><span>自动关联规则 — 设计文档 A4-2</span></template>
          <el-descriptions :column="1" border size="small">
            <el-descriptions-item label="锚点">以告警涉及的 IP 为锚点</el-descriptions-item>
            <el-descriptions-item label="BFS展开">在 causal_edges 中 BFS 展开相关事件</el-descriptions-item>
            <el-descriptions-item label="时间窗口">搜集同一 IP 在前后 T 时间内的所有告警</el-descriptions-item>
            <el-descriptions-item label="升级条件">覆盖 ≥ 3 个 Kill Chain 阶段 → 疑似攻击链</el-descriptions-item>
          </el-descriptions>
        </el-card>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { IncidentChain, Alert } from '@/api/types'

interface ScenarioRow {
  name: string
  priority: string
  conditions: string
  matchCount: number
  evidence: string[]
}

const SCENARIO_DEFS = [
  { name: 'C2 通信', priority: '高', conditions: 'Beaconing + (IOC 命中 ∨ 自签名 TLS)', stages: ['c2'], alertKeywords: ['beacon', 'c2', 'callback'] },
  { name: 'DGA 僵尸网络', priority: '高', conditions: 'DGA 集群 + NXDOMAIN 风暴 + 已知 IOC', stages: ['c2', 'install'], alertKeywords: ['dga', 'nxdomain', 'botnet'] },
  { name: 'SSH 暴力破解', priority: '中', conditions: '同源 IP 大量 SSH 会话 + 认证失败', stages: ['recon', 'exploit'], alertKeywords: ['ssh', 'brute', 'auth'] },
  { name: 'Web 攻击', priority: '高', conditions: '目录扫描 + Suricata 签名 + 可疑路径', stages: ['recon', 'exploit'], alertKeywords: ['scan', 'webshell', 'sqli', 'xss', 'rfi', 'lfi'] },
  { name: 'DNS 隧道', priority: '高', conditions: '高频查询 + 长域名 + 低解析 IP 数', stages: ['c2', 'exfil'], alertKeywords: ['tunnel', 'dns_tunnel', 'exfil'] },
  { name: '数据外泄', priority: '高', conditions: '异常上行 + 非标端口 + 新域名', stages: ['exfil'], alertKeywords: ['exfil', 'upload', 'data_leak'] },
  { name: '挖矿活动', priority: '中', conditions: 'Stratum 协议 ∨ 已知矿池域名 + 持续连接', stages: ['install'], alertKeywords: ['mining', 'stratum', 'cryptominer', 'pool'] },
  { name: '内部横向', priority: '高', conditions: '内部端口扫描 + 内部 SSH + 流量突增', stages: ['lateral'], alertKeywords: ['lateral', 'internal', 'pivot'] },
]

const scenarios = ref<ScenarioRow[]>([])
const loading = ref(false)
const totalAlerts = ref(0)

const triggeredCount = computed(() => scenarios.value.filter(s => s.matchCount > 0).length)
const highPriority = computed(() => scenarios.value.filter(s => s.priority === '高').length)

async function refresh() {
  loading.value = true
  try {
    const [incRes, alertRes] = await Promise.all([
      api.analysisIncidents(),
      api.historyAlerts({ limit: 1000 }).catch(() => ({ items: [] as Alert[], total: 0 })),
    ])
    const incidents: IncidentChain[] = incRes.results ?? []
    const alerts = 'items' in alertRes ? (alertRes as any).items ?? [] : []
    totalAlerts.value = (alertRes as any).total ?? alerts.length

    scenarios.value = SCENARIO_DEFS.map(def => {
      const evidence: string[] = []
      let matchCount = 0
      // Match by kill chain stages in incidents
      for (const inc of incidents) {
        const stages = inc.kill_chain_stages || []
        if (def.stages.some(s => stages.includes(s))) {
          matchCount++
          if (evidence.length < 5) evidence.push(`事件#${inc.incident_id} [${stages.join(',')}]`)
        }
      }
      // Match by alert keywords
      for (const a of alerts) {
        const name = ((a as Alert).rule_name || '').toLowerCase()
        const details = ((a as Alert).details || '').toLowerCase()
        if (def.alertKeywords.some(kw => name.includes(kw) || details.includes(kw))) {
          matchCount++
          if (evidence.length < 5) evidence.push(`告警: ${(a as Alert).rule_name}`)
        }
      }
      return {
        name: def.name,
        priority: def.priority,
        conditions: def.conditions,
        matchCount,
        evidence,
      }
    })
  } catch {
    scenarios.value = SCENARIO_DEFS.map(def => ({
      name: def.name, priority: def.priority, conditions: def.conditions, matchCount: 0, evidence: [],
    }))
  }
  loading.value = false
}

onMounted(refresh)
</script>

<style scoped>
.page { padding: 0; }
.kpi-row { margin-bottom: 14px; }
.hdr { display: flex; align-items: center; justify-content: space-between; }
.muted { color: #94a3b8; }
.small { font-size: 12px; }
.formula { padding: 12px; background: #f8fafc; border-radius: 6px; font-family: 'JetBrains Mono', monospace; font-size: 13px; }
.evidence-list { display: flex; flex-wrap: wrap; gap: 2px; }
</style>
