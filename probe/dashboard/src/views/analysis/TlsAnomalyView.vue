<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="5">
        <StatCard label="TLS异常" :value="String(anomalies.length)" tone="#ef4444" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="自签名证书" :value="String(selfSignedCount)" tone="#dc2626" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="证书过期" :value="String(expiredCount)" tone="#f59e0b" />
      </el-col>
      <el-col :xs="12" :md="5">
        <StatCard label="TLS降级" :value="String(downgradedCount)" tone="#8b5cf6" sub="< TLS 1.2" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="总TLS会话" :value="String(total)" tone="#64748b" />
      </el-col>
    </el-row>

    <el-card shadow="never" style="margin-bottom: 14px;">
      <template #header>
        <div class="hdr">
          <span>TLS 异常检测 (A2-3)</span>
          <div style="display:flex;gap:8px;align-items:center;">
            <el-select v-model="filter" size="small" style="width:140px" placeholder="异常类型">
              <el-option label="全部" value="" />
              <el-option label="自签名证书" value="self_signed" />
              <el-option label="证书过期" value="cert_expired" />
              <el-option label="TLS降级" value="tls_downgrade" />
              <el-option label="弱加密套件" value="weak_cipher" />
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
        <el-table-column label="源IP" width="140">
          <template #default="{ row }">{{ row.five_tuple?.src_ip }}</template>
        </el-table-column>
        <el-table-column label="目标IP" width="140">
          <template #default="{ row }">{{ row.five_tuple?.dst_ip }}</template>
        </el-table-column>
        <el-table-column prop="sni" label="SNI" min-width="200" show-overflow-tooltip />
        <el-table-column prop="tls_version" label="TLS版本" width="100">
          <template #default="{ row }">
            <span :style="{ color: isTLSWeak(row.tls_version) ? '#ef4444' : '#22c55e' }">{{ row.tls_version || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="ja3" label="JA3" width="140" show-overflow-tooltip />
        <el-table-column prop="cert_subject" label="证书Subject" min-width="180" show-overflow-tooltip />
        <el-table-column prop="cert_issuer" label="证书Issuer" min-width="160" show-overflow-tooltip />
        <el-table-column label="证书有效期" width="170">
          <template #default="{ row }">
            <span v-if="row.cert_not_after" :style="{ color: isCertExpired(row.cert_not_after) ? '#ef4444' : '#64748b' }">
              {{ fmtDate(row.cert_not_after) }}
            </span>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
        <el-table-column label="自签名" width="70">
          <template #default="{ row }">
            <el-tag v-if="row.cert_self_signed" type="danger" size="small">是</el-tag>
            <span v-else class="muted">否</span>
          </template>
        </el-table-column>
        <el-table-column prop="timestamp" label="时间" width="170">
          <template #default="{ row }">{{ fmtTime(row.timestamp) }}</template>
        </el-table-column>
        <el-table-column prop="risk" label="风险" width="70" sortable>
          <template #default="{ row }">
            <span :style="{ color: riskColor(row.risk), fontWeight: 700 }">{{ row.risk }}</span>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-card shadow="never">
      <template #header><span>检测规则说明 — 设计文档 A2-3</span></template>
      <el-descriptions :column="1" border size="small">
        <el-descriptions-item label="自签名证书">cert_self_signed = 1 的外部连接，常见于 C2 通信</el-descriptions-item>
        <el-descriptions-item label="JA3 指纹聚类">少见的 JA3 哈希（已知恶意工具的 JA3 签名）</el-descriptions-item>
        <el-descriptions-item label="证书过期">cert_not_after &lt; now，可能表示恶意基础设施</el-descriptions-item>
        <el-descriptions-item label="SNI 与证书不匹配">SNI 域名与 cert_subject 不一致（需 cert_subject 字段）</el-descriptions-item>
        <el-descriptions-item label="TLS 降级">tls_version &lt; TLS 1.2，可能为旧版恶意软件</el-descriptions-item>
      </el-descriptions>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { Session } from '@/api/types'

interface TlsAnomaly extends Session {
  anomaly: string
  risk: number
}

const allItems = ref<TlsAnomaly[]>([])
const loading = ref(false)
const filter = ref('')
const total = ref(0)

const anomalies = computed(() => allItems.value)
const selfSignedCount = computed(() => allItems.value.filter(r => r.anomaly === 'self_signed').length)
const expiredCount = computed(() => allItems.value.filter(r => r.anomaly === 'cert_expired').length)
const downgradedCount = computed(() => allItems.value.filter(r => r.anomaly === 'tls_downgrade').length)

const filtered = computed(() => {
  if (!filter.value) return allItems.value
  return allItems.value.filter(r => r.anomaly === filter.value)
})

function isTLSWeak(v?: string) {
  if (!v) return false
  return v === 'SSLv3' || v === 'TLSv1' || v === 'TLSv1.0' || v === 'TLSv1.1' || v === 'TLS 1.0' || v === 'TLS 1.1' || v === 'SSL 3.0'
}

function isCertExpired(notAfter?: string) {
  if (!notAfter) return false
  return new Date(notAfter) < new Date()
}

function classify(s: Session): TlsAnomaly | null {
  if (s.type !== 'TLS') return null
  const a = s as TlsAnomaly
  if (s.cert_self_signed) {
    a.anomaly = 'self_signed'; a.risk = 3; return a
  }
  if (s.cert_not_after && isCertExpired(s.cert_not_after)) {
    a.anomaly = 'cert_expired'; a.risk = 2; return a
  }
  if (isTLSWeak(s.tls_version)) {
    a.anomaly = 'tls_downgrade'; a.risk = 2; return a
  }
  return null
}

function anomalyLabel(t: string) {
  const m: Record<string, string> = { self_signed: '自签名证书', cert_expired: '证书过期', tls_downgrade: 'TLS降级', weak_cipher: '弱加密套件' }
  return m[t] ?? t
}
function anomalyTag(t: string): '' | 'success' | 'warning' | 'danger' | 'info' {
  const m: Record<string, '' | 'success' | 'warning' | 'danger' | 'info'> = { self_signed: 'danger', cert_expired: 'warning', tls_downgrade: '', weak_cipher: 'info' }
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
function fmtDate(ts: string) {
  if (!ts) return '—'
  return new Date(ts).toLocaleDateString('zh-CN')
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.historyTLS({ limit: 2000 })
    total.value = r.total ?? r.items?.length ?? 0
    const items: TlsAnomaly[] = []
    for (const s of r.items ?? []) {
      const c = classify(s)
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
.muted { color: #94a3b8; }
</style>
