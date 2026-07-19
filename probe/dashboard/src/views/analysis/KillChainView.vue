<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="4">
        <StatCard label="攻击链事件" :value="String(incidents.length)" tone="#ef4444" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="严重级" :value="String(bySeverity('critical'))" tone="#dc2626" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="高危级" :value="String(bySeverity('high'))" tone="#f59e0b" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="覆盖阶段数" :value="String(maxStages)" tone="#8b5cf6" sub="Kill Chain" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="涉及源IP" :value="String(uniqueSrcIPs)" tone="#0891b2" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="涉及域名" :value="String(uniqueDomains)" tone="#64748b" />
      </el-col>
    </el-row>

    <!-- Kill Chain Stage Map -->
    <el-card shadow="never" style="margin-bottom: 14px;">
      <template #header><span>Cyber Kill Chain 阶段分布 (A4-1)</span></template>
      <div class="kc-stages">
        <div v-for="stage in kcStages" :key="stage.key" class="kc-stage" :style="{ borderColor: stage.color }">
          <div class="kc-stage-count" :style="{ color: stage.color }">{{ stageCount(stage.key) }}</div>
          <div class="kc-stage-label">{{ stage.label }}</div>
          <div class="kc-stage-en">{{ stage.key }}</div>
        </div>
      </div>
    </el-card>

    <!-- Incident Details -->
    <el-card shadow="never" style="margin-bottom: 14px;">
      <template #header>
        <div class="hdr">
          <span>攻击链事件详情</span>
          <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
        </div>
      </template>
      <el-table :data="incidents" stripe size="small" max-height="500" v-loading="loading"
                :default-sort="{ prop: 'score', order: 'descending' }">
        <el-table-column prop="severity" label="严重级别" width="100">
          <template #default="{ row }">
            <el-tag :type="sevTag(row.severity)" size="small">{{ sevLabel(row.severity) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="score" label="评分" width="80" sortable>
          <template #default="{ row }">
            <span :style="{ color: scoreColor(row.score), fontWeight: 700 }">{{ row.score?.toFixed(2) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="kill_chain_stages" label="Kill Chain阶段" min-width="220">
          <template #default="{ row }">
            <el-tag v-for="s in (row.kill_chain_stages || [])" :key="s" size="small" 
                    :color="kcColor(s)" style="margin:1px 2px; color:#fff; border:none;">{{ kcLabel(s) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="involved_src_ips" label="涉及源IP" min-width="160">
          <template #default="{ row }">
            <span v-for="ip in (row.involved_src_ips || []).slice(0, 3)" :key="ip" class="ip-chip">{{ ip }}</span>
            <span v-if="(row.involved_src_ips || []).length > 3" class="muted"> +{{ row.involved_src_ips.length - 3 }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="involved_domains" label="涉及域名" min-width="160">
          <template #default="{ row }">
            <span v-for="d in (row.involved_domains || []).slice(0, 2)" :key="d" class="ip-chip">{{ d }}</span>
            <span v-if="(row.involved_domains || []).length > 2" class="muted"> +{{ row.involved_domains.length - 2 }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="summary" label="摘要" min-width="200" show-overflow-tooltip />
        <el-table-column prop="created_at" label="创建时间" width="170">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
      </el-table>
    </el-card>

    <!-- Predefined Scenarios Reference -->
    <el-card shadow="never">
      <template #header><span>Kill Chain 阶段映射参考 — 设计文档 A4-1</span></template>
      <el-table :data="scenarioRef" stripe size="small">
        <el-table-column prop="stage" label="阶段" width="120" />
        <el-table-column prop="indicators" label="检测指标" min-width="400" />
        <el-table-column prop="weight" label="权重" width="80" />
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { IncidentChain } from '@/api/types'

const incidents = ref<IncidentChain[]>([])
const loading = ref(false)

const kcStages = [
  { key: 'recon', label: '侦查', color: '#3b82f6' },
  { key: 'delivery', label: '投递', color: '#f59e0b' },
  { key: 'exploit', label: '利用', color: '#ef4444' },
  { key: 'install', label: '安装', color: '#dc2626' },
  { key: 'c2', label: 'C2通信', color: '#7c3aed' },
  { key: 'lateral', label: '横向移动', color: '#ea580c' },
  { key: 'exfil', label: '数据外泄', color: '#b91c1c' },
]

const scenarioRef = [
  { stage: '侦查 (Recon)', indicators: '端口扫描、DNS枚举（大量子域名查询）、HTTP目录遍历（4xx序列）', weight: '1' },
  { stage: '投递 (Delivery)', indicators: 'IOC命中（已知恶意IP/域名）、可疑下载（大文件+可疑域名+非标端口）', weight: '2' },
  { stage: '利用 (Exploit)', indicators: 'Suricata签名命中（CVE相关）、异常HTTP请求（WebShell/SQLi/XSS）', weight: '3' },
  { stage: '安装 (Install)', indicators: 'DNS回连到新出现域名、TLS连接到自签名证书服务器', weight: '4' },
  { stage: 'C2 通信', indicators: 'Beaconing检测（周期性回连）、DNS隧道、非标端口TLS', weight: '5' },
  { stage: '横向移动', indicators: '内部IP间大量SSH会话、内部端口扫描、内部IP异常流量突增', weight: '4' },
  { stage: '数据外泄', indicators: '异常上行流量、DNS外带（长查询名+大量子域名）、大文件到外部IP', weight: '5' },
]

function stageCount(key: string) {
  return incidents.value.filter(i => (i.kill_chain_stages || []).includes(key)).length
}

const bySeverity = (s: string) => incidents.value.filter(i => i.severity === s).length
const maxStages = computed(() => {
  let max = 0
  for (const i of incidents.value) max = Math.max(max, (i.kill_chain_stages || []).length)
  return max
})
const uniqueSrcIPs = computed(() => {
  const s = new Set<string>()
  for (const i of incidents.value) for (const ip of i.involved_src_ips || []) s.add(ip)
  return s.size
})
const uniqueDomains = computed(() => {
  const s = new Set<string>()
  for (const i of incidents.value) for (const d of i.involved_domains || []) s.add(d)
  return s.size
})

function kcColor(key: string) {
  return kcStages.find(s => s.key === key)?.color || '#64748b'
}
function kcLabel(key: string) {
  return kcStages.find(s => s.key === key)?.label || key
}
function sevTag(s: string): '' | 'success' | 'warning' | 'danger' | 'info' {
  const m: Record<string, '' | 'success' | 'warning' | 'danger' | 'info'> = { critical: 'danger', high: 'warning', medium: '', low: 'info' }
  return m[s] ?? 'info'
}
function sevLabel(s: string) {
  const m: Record<string, string> = { critical: '严重', high: '高危', medium: '中等', low: '低危' }
  return m[s] ?? s
}
function scoreColor(s: number) {
  if (s >= 0.7) return '#ef4444'
  if (s >= 0.4) return '#f59e0b'
  return '#22c55e'
}
function fmtTime(ts: string) {
  if (!ts) return '—'
  return new Date(ts).toLocaleString('zh-CN', { hour12: false })
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.analysisIncidents()
    incidents.value = r.results ?? []
  } catch { incidents.value = [] }
  loading.value = false
}

onMounted(refresh)
</script>

<style scoped>
.page { padding: 0; }
.kpi-row { margin-bottom: 14px; }
.hdr { display: flex; align-items: center; justify-content: space-between; }
.muted { color: #94a3b8; }
.ip-chip { display: inline-block; padding: 1px 6px; margin: 1px 2px; background: #f1f5f9; border-radius: 3px; font-size: 12px; font-family: 'JetBrains Mono', monospace; }
.kc-stages { display: flex; gap: 8px; flex-wrap: wrap; justify-content: center; padding: 12px 0; }
.kc-stage { text-align: center; padding: 12px 16px; border: 2px solid; border-radius: 8px; min-width: 90px; background: #fafbfc; }
.kc-stage-count { font-size: 28px; font-weight: 800; line-height: 1.2; }
.kc-stage-label { font-size: 13px; font-weight: 600; margin-top: 2px; }
.kc-stage-en { font-size: 10px; color: #94a3b8; }
</style>
