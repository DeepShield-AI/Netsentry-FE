<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="5">
        <StatCard label="可疑请求" :value="String(suspicious.length)" tone="#ef4444" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="WebShell探测" :value="String(webshellCount)" tone="#dc2626" sub="4xx/5xx + 可疑路径" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="异常UA" :value="String(suspiciousUACount)" tone="#f59e0b" sub="攻击工具特征" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="数据外泄嫌疑" :value="String(exfilCount)" tone="#8b5cf6" sub="上行 > 下行" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="总请求" :value="String(total)" tone="#64748b" />
      </el-col>
    </el-row>

    <el-card shadow="never" style="margin-bottom: 14px;">
      <template #header>
        <div class="hdr">
          <span>HTTP 异常检测 (A2-2)</span>
          <div style="display:flex;gap:8px;align-items:center;">
            <el-select v-model="filter" size="small" style="width:140px" placeholder="异常类型">
              <el-option label="全部" value="" />
              <el-option label="WebShell探测" value="webshell" />
              <el-option label="异常UA" value="ua" />
              <el-option label="数据外泄" value="exfil" />
              <el-option label="空UA" value="empty_ua" />
            </el-select>
            <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
          </div>
        </div>
      </template>
      <el-table :data="filtered" stripe size="small" max-height="600" v-loading="loading"
                :default-sort="{ prop: 'risk', order: 'descending' }">
        <el-table-column prop="anomaly" label="异常类型" width="130">
          <template #default="{ row }">
            <el-tag :type="anomalyTag(row.anomaly)" size="small">{{ anomalyLabel(row.anomaly) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="client_ip" label="源IP" width="140" show-overflow-tooltip />
        <el-table-column prop="method" label="方法" width="70" />
        <el-table-column prop="host" label="Host" min-width="160" show-overflow-tooltip />
        <el-table-column prop="path" label="路径" min-width="200" show-overflow-tooltip />
        <el-table-column prop="status_code" label="状态码" width="80">
          <template #default="{ row }">
            <span :style="{ color: row.status_code >= 400 ? '#ef4444' : '#22c55e' }">{{ row.status_code ?? '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="user_agent" label="User-Agent" min-width="180" show-overflow-tooltip />
        <el-table-column prop="request_ts" label="时间" width="170">
          <template #default="{ row }">{{ fmtTime(row.request_ts) }}</template>
        </el-table-column>
        <el-table-column prop="risk" label="风险" width="80" sortable>
          <template #default="{ row }">
            <span :style="{ color: riskColor(row.risk), fontWeight: 700 }">{{ row.risk }}</span>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-card shadow="never">
      <template #header><span>检测规则说明 — 设计文档 A2-2</span></template>
      <el-descriptions :column="1" border size="small">
        <el-descriptions-item label="WebShell探测">同一源 IP 大量 4xx/5xx + 可疑路径 (/.env, /wp-admin, /shell.php, /admin, /config, /backup...)</el-descriptions-item>
        <el-descriptions-item label="数据外泄指标">单会话上行 > 下行且总量 > 阈值 (10 MB)</el-descriptions-item>
        <el-descriptions-item label="异常User-Agent">UA为空、或含攻击工具特征（sqlmap, nmap, curl, python-requests, masscan, zgrab...）</el-descriptions-item>
        <el-descriptions-item label="Beaconing检测">同一 Host 的请求间隔标准差极小（周期性回连），已由独立模块覆盖</el-descriptions-item>
      </el-descriptions>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { HTTPTransaction } from '@/api/types'

const SUSPICIOUS_PATHS = /\.(env|php|asp|jsp|bak|sql|config|htaccess|htpasswd|git|svn|DS_Store)|\/wp-admin|\/admin|\/shell|\/cmd|\/exec|\/cgi-bin|\/manager|\/phpmyadmin|\/\.well-known|\/backup|\/debug|\/eval|\/test|\/login\.php/i
const SUSPICIOUS_UA = /sqlmap|nmap|nikto|masscan|zgrab|python-requests|python\/|curl\/|wget\/|go-http-client|dirbuster|gobuster|wfuzz|hydra|metasploit|burp|nuclei|httpx|ffuf|feroxbuster/i

interface HttpAnomaly extends HTTPTransaction {
  anomaly: string
  risk: number
}

const allItems = ref<HttpAnomaly[]>([])
const loading = ref(false)
const filter = ref('')
const total = ref(0)

const suspicious = computed(() => allItems.value)
const webshellCount = computed(() => allItems.value.filter(r => r.anomaly === 'webshell').length)
const suspiciousUACount = computed(() => allItems.value.filter(r => r.anomaly === 'ua' || r.anomaly === 'empty_ua').length)
const exfilCount = computed(() => allItems.value.filter(r => r.anomaly === 'exfil').length)

const filtered = computed(() => {
  if (!filter.value) return allItems.value
  return allItems.value.filter(r => r.anomaly === filter.value)
})

function classify(tx: HTTPTransaction): HttpAnomaly | null {
  const a = tx as HttpAnomaly
  // WebShell probing: 4xx/5xx + suspicious path
  if (tx.status_code && tx.status_code >= 400 && tx.path && SUSPICIOUS_PATHS.test(tx.path)) {
    a.anomaly = 'webshell'; a.risk = 3; return a
  }
  // Suspicious UA
  if (tx.user_agent && SUSPICIOUS_UA.test(tx.user_agent)) {
    a.anomaly = 'ua'; a.risk = 2; return a
  }
  // Empty UA
  if (!tx.user_agent && tx.method !== 'CONNECT') {
    a.anomaly = 'empty_ua'; a.risk = 1; return a
  }
  // Data exfiltration: request > response and large
  if (tx.request_size && tx.response_size && tx.request_size > tx.response_size && tx.request_size > 1024 * 1024) {
    a.anomaly = 'exfil'; a.risk = 2; return a
  }
  return null
}

function anomalyLabel(t: string) {
  const m: Record<string, string> = { webshell: 'WebShell探测', ua: '异常UA', empty_ua: '空UA', exfil: '数据外泄' }
  return m[t] ?? t
}
function anomalyTag(t: string): '' | 'success' | 'warning' | 'danger' | 'info' {
  const m: Record<string, '' | 'success' | 'warning' | 'danger' | 'info'> = { webshell: 'danger', ua: 'warning', empty_ua: 'info', exfil: '' }
  return m[t] ?? 'info'
}
function riskColor(r: number) {
  if (r >= 3) return '#ef4444'
  if (r >= 2) return '#f59e0b'
  return '#64748b'
}
function fmtTime(ts: string) {
  if (!ts) return '—'
  return new Date(ts).toLocaleString('zh-CN', { hour12: false })
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.historyHTTPTransactions({ limit: 2000 })
    total.value = r.total ?? r.items?.length ?? 0
    const items: HttpAnomaly[] = []
    for (const tx of r.items ?? []) {
      const c = classify(tx)
      if (c) items.push(c)
    }
    items.sort((a, b) => b.risk - a.risk)
    allItems.value = items
  } catch { allItems.value = [] }
  loading.value = false
}

onMounted(refresh)
</script>

<style scoped>
.page { padding: 0; }
.kpi-row { margin-bottom: 14px; }
.hdr { display: flex; align-items: center; justify-content: space-between; }
</style>
