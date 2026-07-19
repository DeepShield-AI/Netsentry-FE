<template>
  <div class="page">
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :md="4">
        <StatCard label="活跃主机" :value="String(hosts.length)" tone="#2563eb" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="高活跃" :value="String(highActivity)" tone="#ef4444" sub="流量 > 平均3倍" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="新出现IP" :value="String(newIPs)" tone="#f59e0b" sub="近1小时首现" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="异常端口" :value="String(unusualPorts)" tone="#8b5cf6" sub="目标端口 > 50" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="内部横向" :value="String(lateralCount)" tone="#dc2626" sub="内网互访异常" />
      </el-col>
      <el-col :xs="12" :md="4">
        <StatCard label="总流量数" :value="fmtNum(totalFlows)" tone="#64748b" />
      </el-col>
    </el-row>

    <el-card shadow="never" style="margin-bottom: 14px;">
      <template #header>
        <div class="hdr">
          <span>主机行为基线 (A3-1)</span>
          <div style="display:flex;gap:8px;align-items:center;">
            <el-select v-model="sortKey" size="small" style="width:130px">
              <el-option label="按流量排序" value="flows" />
              <el-option label="按字节排序" value="bytes" />
              <el-option label="按端口数排序" value="ports" />
              <el-option label="按目标数排序" value="dsts" />
            </el-select>
            <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
          </div>
        </div>
      </template>
      <el-table :data="sortedHosts" stripe size="small" max-height="600" v-loading="loading">
        <el-table-column prop="ip" label="主机IP" width="150" />
        <el-table-column prop="flows" label="会话数" width="100" sortable />
        <el-table-column prop="bytes" label="总字节" width="120" sortable>
          <template #default="{ row }">{{ fmtBytes(row.bytes) }}</template>
        </el-table-column>
        <el-table-column prop="uniqueDsts" label="目标IP数" width="100" sortable />
        <el-table-column prop="uniquePorts" label="目标端口数" width="110" sortable />
        <el-table-column prop="protocols" label="协议分布" min-width="180">
          <template #default="{ row }">
            <el-tag v-for="p in row.topProtos" :key="p" size="small" type="info" style="margin:1px 2px;">{{ p }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="风险标记" width="180">
          <template #default="{ row }">
            <el-tag v-if="row.isHighActivity" type="danger" size="small" style="margin:1px 2px;">高活跃</el-tag>
            <el-tag v-if="row.isLateral" type="warning" size="small" style="margin:1px 2px;">横向移动</el-tag>
            <el-tag v-if="row.manyPorts" type="" size="small" style="margin:1px 2px;">多端口</el-tag>
            <span v-if="!row.isHighActivity && !row.isLateral && !row.manyPorts" class="muted">正常</span>
          </template>
        </el-table-column>
        <el-table-column prop="firstSeen" label="首次活动" width="170">
          <template #default="{ row }">{{ fmtTime(row.firstSeen) }}</template>
        </el-table-column>
        <el-table-column prop="lastSeen" label="最后活动" width="170">
          <template #default="{ row }">{{ fmtTime(row.lastSeen) }}</template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-card shadow="never">
      <template #header><span>分析方法说明 — 设计文档 A3-1</span></template>
      <el-descriptions :column="1" border size="small">
        <el-descriptions-item label="7天滑动基线">对每个内部IP计算 avg_flows, avg_dns_queries, avg_unique_domains, avg_bytes</el-descriptions-item>
        <el-descriptions-item label="偏离检测">当日/当前小时值偏离基线 > 3σ 时产生异常</el-descriptions-item>
        <el-descriptions-item label="新设备上线">首次在本探针出现的内部 IP</el-descriptions-item>
        <el-descriptions-item label="异常时段">非工作时间段（凌晨 2-5 点）的异常活动</el-descriptions-item>
        <el-descriptions-item label="横向移动">内部 IP 间大量 SSH 会话 + 内部端口扫描 + 流量突增</el-descriptions-item>
      </el-descriptions>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { Flow } from '@/api/types'

interface HostProfile {
  ip: string
  flows: number
  bytes: number
  uniqueDsts: number
  uniquePorts: number
  topProtos: string[]
  firstSeen: string
  lastSeen: string
  isHighActivity: boolean
  isLateral: boolean
  manyPorts: boolean
}

const hosts = ref<HostProfile[]>([])
const loading = ref(false)
const sortKey = ref('flows')
const totalFlows = ref(0)

const INTERNAL_RE = /^(10\.|172\.(1[6-9]|2\d|3[01])\.|192\.168\.|fe80:|fc|fd)/

const sortedHosts = computed(() => {
  const k = sortKey.value as keyof HostProfile
  return [...hosts.value].sort((a, b) => (b[k] as number) - (a[k] as number))
})

const highActivity = computed(() => hosts.value.filter(h => h.isHighActivity).length)
const newIPs = computed(() => {
  const cutoff = Date.now() - 3600_000
  return hosts.value.filter(h => new Date(h.firstSeen).getTime() > cutoff).length
})
const unusualPorts = computed(() => hosts.value.filter(h => h.manyPorts).length)
const lateralCount = computed(() => hosts.value.filter(h => h.isLateral).length)

function fmtNum(n: number) {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(n)
}
function fmtBytes(b: number) {
  if (b >= 1e9) return (b / 1e9).toFixed(1) + ' GB'
  if (b >= 1e6) return (b / 1e6).toFixed(1) + ' MB'
  if (b >= 1e3) return (b / 1e3).toFixed(1) + ' KB'
  return b + ' B'
}
function fmtTime(ts: string) {
  if (!ts) return '—'
  return new Date(ts).toLocaleString('zh-CN', { hour12: false })
}

async function refresh() {
  loading.value = true
  try {
    const r = await api.historyFlows({ limit: 5000 })
    totalFlows.value = r.total ?? 0
    const flows = r.items ?? []
    const map = new Map<string, { dsts: Set<string>; ports: Set<number>; protos: Map<string,number>; bytes: number; flows: number; first: string; last: string; lateralDsts: number }>()

    for (const f of flows) {
      const ip = f.five_tuple?.src_ip
      if (!ip) continue
      let h = map.get(ip)
      if (!h) {
        h = { dsts: new Set(), ports: new Set(), protos: new Map(), bytes: 0, flows: 0, first: f.timestamp, last: f.timestamp, lateralDsts: 0 }
        map.set(ip, h)
      }
      h.flows++
      h.bytes += f.bytes_count || 0
      if (f.five_tuple?.dst_ip) {
        h.dsts.add(f.five_tuple.dst_ip)
        if (INTERNAL_RE.test(ip) && INTERNAL_RE.test(f.five_tuple.dst_ip)) h.lateralDsts++
      }
      if (f.five_tuple?.dst_port) h.ports.add(f.five_tuple.dst_port)
      const proto = f.app_proto || f.master_proto || 'Other'
      h.protos.set(proto, (h.protos.get(proto) || 0) + 1)
      if (f.timestamp < h.first) h.first = f.timestamp
      if (f.timestamp > h.last) h.last = f.timestamp
    }

    const avgFlows = flows.length / Math.max(map.size, 1)
    const profiles: HostProfile[] = []
    for (const [ip, h] of map) {
      profiles.push({
        ip,
        flows: h.flows,
        bytes: h.bytes,
        uniqueDsts: h.dsts.size,
        uniquePorts: h.ports.size,
        topProtos: [...h.protos.entries()].sort((a, b) => b[1] - a[1]).slice(0, 4).map(e => e[0]),
        firstSeen: h.first,
        lastSeen: h.last,
        isHighActivity: h.flows > avgFlows * 3,
        isLateral: INTERNAL_RE.test(ip) && h.lateralDsts > 20,
        manyPorts: h.ports.size > 50,
      })
    }
    hosts.value = profiles
  } catch { hosts.value = [] }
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
