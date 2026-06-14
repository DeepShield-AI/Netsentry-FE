<template>
  <div class="page">
    <!-- ── KPI cards ───────────────────────────────────────────────── -->
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard
          label="包数"
          :value="formatNumber(stats?.packets ?? 0)"
          :sub="formatRate(rates.pps) + ' pps'"
          tone="#3b82f6"
        />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard
          label="吞吐"
          :value="formatBytes(stats?.bytes ?? 0)"
          :sub="formatBitsPerSec(rates.bps)"
          tone="#22c55e"
        />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard
          label="活跃流"
          :value="formatNumber(stats?.flows ?? 0)"
          tone="#a855f7"
        />
      </el-col>
      <el-col :xs="24" :sm="12" :md="6">
        <StatCard
          label="解析错误"
          :value="formatNumber(stats?.parse_errors ?? 0)"
          :sub="parseErrorRate"
          tone="#ef4444"
        />
      </el-col>
    </el-row>

    <!-- ── system info ─────────────────────────────────────────────── -->
    <el-row :gutter="14" class="body-row">
      <el-col :xs="24" :md="12">
        <el-card shadow="never">
          <template #header><span class="card-title">Capture 进程</span></template>
          <el-descriptions :column="1" border size="small">
            <el-descriptions-item label="状态">
              <el-tag :type="stats ? 'success' : 'danger'" size="small">
                {{ stats ? '运行中' : '未连接' }}
              </el-tag>
            </el-descriptions-item>
            <el-descriptions-item label="nDPI 已分类">
              {{ formatNumber(stats?.ndpi_classified ?? 0) }}
            </el-descriptions-item>
            <el-descriptions-item label="DNS 解析数">{{ formatNumber(stats?.dns_parsed ?? 0) }}</el-descriptions-item>
            <el-descriptions-item label="HTTP 解析数">{{ formatNumber(stats?.http_parsed ?? 0) }}</el-descriptions-item>
            <el-descriptions-item label="TLS 解析数">{{ formatNumber(stats?.tls_parsed ?? 0) }}</el-descriptions-item>
            <el-descriptions-item label="ICMP 解析数">{{ formatNumber(stats?.icmp_parsed ?? 0) }}</el-descriptions-item>
          </el-descriptions>
        </el-card>
      </el-col>
      <el-col :xs="24" :md="12">
        <el-card shadow="never">
          <template #header><span class="card-title">Agent 进程</span></template>
          <el-descriptions :column="1" border size="small">
            <el-descriptions-item label="告警已发出">{{ formatNumber(stats?.alerts_emitted ?? 0) }}</el-descriptions-item>
            <el-descriptions-item label="告警已抑制">{{ formatNumber(stats?.alerts_suppressed ?? 0) }}</el-descriptions-item>
            <el-descriptions-item label="nDPI 风险标记">{{ formatNumber(stats?.ndpi_risk_flagged ?? 0) }}</el-descriptions-item>
            <el-descriptions-item label="轮询间隔">2 秒</el-descriptions-item>
          </el-descriptions>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── connection badge ────────────────────────────────────────── -->
    <el-row :gutter="14" class="body-row">
      <el-col :span="24">
        <el-card shadow="never">
          <template #header><span class="card-title">连接状态</span></template>
          <ConnectionBadge />
        </el-card>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useProbeStore } from '@/stores/probe'
import StatCard from '@/components/StatCard.vue'
import ConnectionBadge from '@/components/ConnectionBadge.vue'
import { formatBitsPerSec, formatBytes, formatNumber, formatRate } from '@/utils/format'

const store = useProbeStore()
const stats = computed(() => store.stats)
const rates = computed(() => store.rates)

const parseErrorRate = computed(() => {
  const errs = stats.value?.parse_errors ?? 0
  const pkts = stats.value?.packets ?? 0
  if (pkts === 0) return '—'
  return `${((errs / pkts) * 100).toFixed(3)}%`
})
</script>

<style scoped>
.kpi-row { margin-bottom: 14px; }
.body-row { margin-bottom: 14px; }
.card-title { font-weight: 600; }
</style>
