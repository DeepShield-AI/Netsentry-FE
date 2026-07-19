<template>
  <div class="page">
    <el-card shadow="never" v-loading="loading">
      <template #header>
        <div class="hdr">
          <span>每日安全态势报告</span>
          <el-button size="small" :loading="loading" @click="refresh">刷新</el-button>
        </div>
      </template>

      <el-empty v-if="!stats || stats.available === false" description="暂无每日报告数据，请等待分析引擎生成或手动触发" />

      <template v-else>
        <el-descriptions :column="3" border size="small" style="margin-bottom: 20px;">
          <el-descriptions-item label="报告日期">{{ stats.date }}</el-descriptions-item>
          <el-descriptions-item label="租户ID">{{ stats.tenant_id }}</el-descriptions-item>
          <el-descriptions-item label="探针ID">{{ stats.probe_id }}</el-descriptions-item>
        </el-descriptions>

        <!-- risk gauge -->
        <el-row :gutter="14" style="margin-bottom: 20px;">
          <el-col :xs="24" :md="8">
            <div class="risk-gauge">
              <div class="risk-gauge-val" :style="{ color: riskColor(stats.risk_score) }">
                {{ (stats.risk_score * 100).toFixed(0) }}
              </div>
              <div class="risk-gauge-label">综合风险评分</div>
              <el-progress
                :percentage="Math.round(stats.risk_score * 100)"
                :color="riskColor(stats.risk_score)"
                :stroke-width="20"
                :text-inside="true"
                style="margin-top: 8px;"
              />
            </div>
          </el-col>
          <el-col :xs="24" :md="16">
            <el-row :gutter="14">
              <el-col :span="6">
                <StatCard label="总流量" :value="fmtNum(stats.total_flows)" tone="#2563eb" />
              </el-col>
              <el-col :span="6">
                <StatCard label="总字节" :value="fmtBytes(stats.total_bytes)" tone="#8b5cf6" />
              </el-col>
              <el-col :span="6">
                <StatCard label="源IP数" :value="String(stats.unique_src_ips)" tone="#0891b2" />
              </el-col>
              <el-col :span="6">
                <StatCard label="目标IP数" :value="String(stats.unique_dst_ips)" tone="#0891b2" />
              </el-col>
            </el-row>
          </el-col>
        </el-row>

        <!-- alert breakdown -->
        <el-row :gutter="14" style="margin-bottom: 20px;">
          <el-col :xs="24" :md="12">
            <el-card shadow="never">
              <template #header><span>告警分布</span></template>
              <el-descriptions :column="1" border size="small">
                <el-descriptions-item label="信息级">
                  <el-tag type="info" size="small">{{ stats.alert_info }}</el-tag>
                </el-descriptions-item>
                <el-descriptions-item label="警告级">
                  <el-tag type="warning" size="small">{{ stats.alert_warning }}</el-tag>
                </el-descriptions-item>
                <el-descriptions-item label="严重级">
                  <el-tag type="danger" size="small">{{ stats.alert_critical }}</el-tag>
                </el-descriptions-item>
                <el-descriptions-item label="IOC命中">
                  <el-tag type="danger" effect="dark" size="small">{{ stats.ioc_hit_count }}</el-tag>
                </el-descriptions-item>
                <el-descriptions-item label="Suricata规则">
                  <el-tag size="small">{{ stats.suricata_count }}</el-tag>
                </el-descriptions-item>
              </el-descriptions>
            </el-card>
          </el-col>
          <el-col :xs="24" :md="12">
            <el-card shadow="never">
              <template #header><span>Top 列表</span></template>
              <el-descriptions :column="1" border size="small">
                <el-descriptions-item label="Top 源IP">
                  <div class="tag-list">
                    <el-tag v-for="ip in (stats.top_src_ips || [])" :key="ip" size="small" type="info">{{ ip }}</el-tag>
                    <span v-if="!stats.top_src_ips?.length" class="muted">—</span>
                  </div>
                </el-descriptions-item>
                <el-descriptions-item label="Top 目标IP">
                  <div class="tag-list">
                    <el-tag v-for="ip in (stats.top_dst_ips || [])" :key="ip" size="small" type="info">{{ ip }}</el-tag>
                    <span v-if="!stats.top_dst_ips?.length" class="muted">—</span>
                  </div>
                </el-descriptions-item>
                <el-descriptions-item label="Top 域名">
                  <div class="tag-list">
                    <el-tag v-for="d in (stats.top_domains || [])" :key="d" size="small" type="warning">{{ d }}</el-tag>
                    <span v-if="!stats.top_domains?.length" class="muted">—</span>
                  </div>
                </el-descriptions-item>
              </el-descriptions>
            </el-card>
          </el-col>
        </el-row>
      </template>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { api } from '@/api/client'
import StatCard from '@/components/StatCard.vue'
import type { SecurityDailyStats } from '@/api/types'

const stats = ref<SecurityDailyStats | null>(null)
const loading = ref(false)

function riskColor(s: number) {
  if (s >= 0.7) return '#ef4444'
  if (s >= 0.4) return '#f59e0b'
  return '#22c55e'
}

function fmtNum(n: number) {
  if (n >= 1e9) return (n / 1e9).toFixed(1) + 'B'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(n)
}

function fmtBytes(b: number) {
  if (b >= 1e12) return (b / 1e12).toFixed(1) + ' TB'
  if (b >= 1e9) return (b / 1e9).toFixed(1) + ' GB'
  if (b >= 1e6) return (b / 1e6).toFixed(1) + ' MB'
  if (b >= 1e3) return (b / 1e3).toFixed(1) + ' KB'
  return b + ' B'
}

async function refresh() {
  loading.value = true
  try {
    stats.value = await api.analysisDailyStats()
  } catch { stats.value = null }
  loading.value = false
}

onMounted(refresh)
</script>

<style scoped>
.page { padding: 0; }
.hdr { display: flex; align-items: center; justify-content: space-between; }
.risk-gauge { text-align: center; padding: 12px; }
.risk-gauge-val { font-size: 48px; font-weight: 800; line-height: 1.1; }
.risk-gauge-label { font-size: 13px; color: #94a3b8; margin-top: 4px; }
.tag-list { display: flex; gap: 4px; flex-wrap: wrap; }
.muted { color: #94a3b8; }
</style>
