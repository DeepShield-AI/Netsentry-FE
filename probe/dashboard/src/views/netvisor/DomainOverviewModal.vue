<template>
  <el-dialog
    v-model="visible"
    title="域名概况"
    width="90%"
    :close-on-click-modal="false"
    destroy-on-close
  >
    <div v-loading="loading" class="dom-modal">
      <!-- 顶部筛选栏 -->
      <div class="dom-filters">
        <el-select v-model="filterSrcIP" placeholder="源IP" clearable style="width: 160px">
          <el-option v-for="ip in availableSrcIPs" :key="ip" :label="ip" :value="ip" />
        </el-select>
        <el-select v-model="filterDstIP" placeholder="目标IP" clearable style="width: 160px">
          <el-option v-for="ip in availableDstIPs" :key="ip" :label="ip" :value="ip" />
        </el-select>
        <el-select v-model="filterPort" placeholder="端口" clearable style="width: 120px">
          <el-option v-for="port in availablePorts" :key="port" :label="String(port)" :value="port" />
        </el-select>
        <el-date-picker
          v-model="dateRange"
          type="datetimerange"
          range-separator="至"
          start-placeholder="开始时间"
          end-placeholder="结束时间"
          style="width: 360px"
          value-format="YYYY-MM-DDTHH:mm:ss"
        />
        <el-button type="primary" @click="applyFilter">应用筛选</el-button>
        <el-button @click="resetFilter">重置</el-button>
      </div>

      <!-- 统计卡片 -->
      <div class="dom-stats">
        <div class="dom-stat-card">
          <div class="dom-stat-label">DNS请求</div>
          <div class="dom-stat-value">{{ overview?.total_dns || 0 }}</div>
        </div>
        <div class="dom-stat-card">
          <div class="dom-stat-label">HTTP请求</div>
          <div class="dom-stat-value">{{ overview?.total_http || 0 }}</div>
        </div>
        <div class="dom-stat-card">
          <div class="dom-stat-label">HTTPS请求</div>
          <div class="dom-stat-value">{{ overview?.total_https || 0 }}</div>
        </div>
        <div class="dom-stat-card">
          <div class="dom-stat-label">HTTP 2xx</div>
          <div class="dom-stat-value">{{ overview?.total_2xx || 0 }}</div>
        </div>
        <div class="dom-stat-card">
          <div class="dom-stat-label">HTTP 3xx</div>
          <div class="dom-stat-value">{{ overview?.total_3xx || 0 }}</div>
        </div>
        <div class="dom-stat-card">
          <div class="dom-stat-label">HTTP 4xx</div>
          <div class="dom-stat-value">{{ overview?.total_4xx || 0 }}</div>
        </div>
        <div class="dom-stat-card">
          <div class="dom-stat-label">HTTP 5xx</div>
          <div class="dom-stat-value">{{ overview?.total_5xx || 0 }}</div>
        </div>
      </div>

      <!-- 图表区域 -->
      <div class="dom-charts">
        <!-- 第一行：4个柱状图 -->
        <div class="dom-chart-row">
          <div class="dom-chart-box">
            <div class="dom-chart-title">访问最多用户 (Top 10)</div>
            <div ref="topUsersChart" class="dom-chart"></div>
          </div>
          <div class="dom-chart-box">
            <div class="dom-chart-title">最多访问服务器 (Top 10)</div>
            <div ref="topServersChart" class="dom-chart"></div>
          </div>
          <div class="dom-chart-box">
            <div class="dom-chart-title">最慢访问用户 (Top 10)</div>
            <div ref="slowUsersChart" class="dom-chart"></div>
          </div>
          <div class="dom-chart-box">
            <div class="dom-chart-title">最慢访问服务器 (Top 10)</div>
            <div ref="slowServersChart" class="dom-chart"></div>
          </div>
        </div>

        <!-- 第二行：3个图表 -->
        <div class="dom-chart-row">
          <div class="dom-chart-box">
            <div class="dom-chart-title">连接分布图</div>
            <div ref="connDistChart" class="dom-chart"></div>
          </div>
          <div class="dom-chart-box">
            <div class="dom-chart-title">连接趋势图</div>
            <div ref="trendChart" class="dom-chart"></div>
          </div>
          <div class="dom-chart-box">
            <div class="dom-chart-title">时延趋势图</div>
            <div ref="latencyChart" class="dom-chart"></div>
          </div>
        </div>
      </div>

      <!-- 空状态提示 -->
      <div v-if="!loading && !overview" class="dom-empty">
        <el-empty description="暂无该域名的概况数据">
          <div style="font-size: 12px; color: #909399; margin-top: 8px;">
            请等待流量采集或检查网络连接
          </div>
        </el-empty>
      </div>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue'
import * as echarts from 'echarts/core'
import { BarChart, LineChart, PieChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent, TitleComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { api } from '@/api/client'

echarts.use([BarChart, LineChart, PieChart, GridComponent, LegendComponent, TooltipComponent, TitleComponent, CanvasRenderer])

const props = defineProps<{
  modelValue: boolean
  domain: string
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const loading = ref(false)
const overview = ref<any>(null)

// 筛选条件
const filterSrcIP = ref('')
const filterDstIP = ref('')
const filterPort = ref<number | ''>('')
const dateRange = ref<[string, string] | null>(null)

// 可用的筛选选项
const availableSrcIPs = computed(() => {
  if (!overview.value?.top_src_ips) return []
  return overview.value.top_src_ips.map((item: any) => item.ip)
})

const availableDstIPs = computed(() => {
  if (!overview.value?.top_dst_ips) return []
  return overview.value.top_dst_ips.map((item: any) => item.ip)
})

const availablePorts = computed(() => {
  // 从趋势数据中提取端口信息（如果有）
  return []
})

// 图表实例
const topUsersChart = ref<HTMLElement | null>(null)
const topServersChart = ref<HTMLElement | null>(null)
const slowUsersChart = ref<HTMLElement | null>(null)
const slowServersChart = ref<HTMLElement | null>(null)
const connDistChart = ref<HTMLElement | null>(null)
const trendChart = ref<HTMLElement | null>(null)
const latencyChart = ref<HTMLElement | null>(null)

let chartInstances: echarts.ECharts[] = []

async function load() {
  if (!props.domain) return
  loading.value = true
  try {
    const data = await api.domainOverview(props.domain)
    if (data.found && data.overview) {
      overview.value = data.overview
      await nextTick()
      renderCharts()
    } else {
      overview.value = null
    }
  } catch {
    overview.value = null
  } finally {
    loading.value = false
  }
}

function renderCharts() {
  if (!overview.value) return

  // 清理旧图表
  chartInstances.forEach(chart => chart.dispose())
  chartInstances = []

  // 访问最多用户
  if (topUsersChart.value && overview.value.top_src_ips?.length > 0) {
    const chart = echarts.init(topUsersChart.value)
    chart.setOption({
      tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
      grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
      xAxis: { type: 'value' },
      yAxis: {
        type: 'category',
        data: overview.value.top_src_ips.map((item: any) => item.ip).reverse(),
        axisLabel: { fontSize: 10 }
      },
      series: [{
        name: '请求数',
        type: 'bar',
        data: overview.value.top_src_ips.map((item: any) => item.requests).reverse(),
        itemStyle: { color: '#409eff' }
      }]
    })
    chartInstances.push(chart)
  }

  // 最多访问服务器
  if (topServersChart.value && overview.value.top_dst_ips?.length > 0) {
    const chart = echarts.init(topServersChart.value)
    chart.setOption({
      tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
      grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
      xAxis: { type: 'value' },
      yAxis: {
        type: 'category',
        data: overview.value.top_dst_ips.map((item: any) => item.ip).reverse(),
        axisLabel: { fontSize: 10 }
      },
      series: [{
        name: '请求数',
        type: 'bar',
        data: overview.value.top_dst_ips.map((item: any) => item.requests).reverse(),
        itemStyle: { color: '#67c23a' }
      }]
    })
    chartInstances.push(chart)
  }

  // 最慢访问用户
  if (slowUsersChart.value && overview.value.slow_src_ips?.length > 0) {
    const chart = echarts.init(slowUsersChart.value)
    chart.setOption({
      tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
      grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
      xAxis: { type: 'value', name: 'ms' },
      yAxis: {
        type: 'category',
        data: overview.value.slow_src_ips.map((item: any) => item.ip).reverse(),
        axisLabel: { fontSize: 10 }
      },
      series: [{
        name: '平均时延',
        type: 'bar',
        data: overview.value.slow_src_ips.map((item: any) => item.avg_latency_ms.toFixed(2)).reverse(),
        itemStyle: { color: '#e6a23c' }
      }]
    })
    chartInstances.push(chart)
  }

  // 最慢访问服务器
  if (slowServersChart.value && overview.value.slow_dst_ips?.length > 0) {
    const chart = echarts.init(slowServersChart.value)
    chart.setOption({
      tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
      grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
      xAxis: { type: 'value', name: 'ms' },
      yAxis: {
        type: 'category',
        data: overview.value.slow_dst_ips.map((item: any) => item.ip).reverse(),
        axisLabel: { fontSize: 10 }
      },
      series: [{
        name: '平均时延',
        type: 'bar',
        data: overview.value.slow_dst_ips.map((item: any) => item.avg_latency_ms.toFixed(2)).reverse(),
        itemStyle: { color: '#f56c6c' }
      }]
    })
    chartInstances.push(chart)
  }

  // 连接分布图
  if (connDistChart.value && overview.value.conn_dist?.length > 0) {
    const chart = echarts.init(connDistChart.value)
    chart.setOption({
      tooltip: { trigger: 'item' },
      legend: { bottom: '5%', left: 'center' },
      series: [{
        name: '连接分布',
        type: 'pie',
        radius: ['40%', '70%'],
        avoidLabelOverlap: false,
        itemStyle: { borderRadius: 10, borderColor: '#fff', borderWidth: 2 },
        label: { show: false, position: 'center' },
        emphasis: { label: { show: true, fontSize: 14, fontWeight: 'bold' } },
        labelLine: { show: false },
        data: overview.value.conn_dist.map((item: any) => ({
          name: item.name,
          value: item.value
        }))
      }]
    })
    chartInstances.push(chart)
  }

  // 连接趋势图
  if (trendChart.value && overview.value.trend?.length > 0) {
    const chart = echarts.init(trendChart.value)
    const trendData = overview.value.trend
    const timeLabels = trendData.map((item: any) => {
      const date = new Date(item.minute * 60000)
      return `${date.getHours().toString().padStart(2, '0')}:${date.getMinutes().toString().padStart(2, '0')}`
    })
    chart.setOption({
      tooltip: { trigger: 'axis' },
      legend: { data: ['DNS', 'HTTP', 'HTTPS'], bottom: '5%' },
      grid: { left: '3%', right: '4%', bottom: '15%', containLabel: true },
      xAxis: { type: 'category', boundaryGap: false, data: timeLabels },
      yAxis: { type: 'value' },
      series: [
        {
          name: 'DNS',
          type: 'line',
          smooth: true,
          data: trendData.map((item: any) => item.dns_count),
          itemStyle: { color: '#409eff' }
        },
        {
          name: 'HTTP',
          type: 'line',
          smooth: true,
          data: trendData.map((item: any) => item.http_count),
          itemStyle: { color: '#67c23a' }
        },
        {
          name: 'HTTPS',
          type: 'line',
          smooth: true,
          data: trendData.map((item: any) => item.https_count),
          itemStyle: { color: '#e6a23c' }
        }
      ]
    })
    chartInstances.push(chart)
  }

  // 时延趋势图
  if (latencyChart.value && overview.value.latency?.length > 0) {
    const chart = echarts.init(latencyChart.value)
    const latencyData = overview.value.latency
    const timeLabels = latencyData.map((item: any) => {
      const date = new Date(item.minute * 60000)
      return `${date.getHours().toString().padStart(2, '0')}:${date.getMinutes().toString().padStart(2, '0')}`
    })
    chart.setOption({
      tooltip: { trigger: 'axis' },
      legend: { data: ['DNS时延', 'HTTP时延'], bottom: '5%' },
      grid: { left: '3%', right: '4%', bottom: '15%', containLabel: true },
      xAxis: { type: 'category', boundaryGap: false, data: timeLabels },
      yAxis: { type: 'value', name: 'ms' },
      series: [
        {
          name: 'DNS时延',
          type: 'line',
          smooth: true,
          data: latencyData.map((item: any) => item.dns_latency),
          itemStyle: { color: '#409eff' }
        },
        {
          name: 'HTTP时延',
          type: 'line',
          smooth: true,
          data: latencyData.map((item: any) => item.http_latency),
          itemStyle: { color: '#f56c6c' }
        }
      ]
    })
    chartInstances.push(chart)
  }
}

function applyFilter() {
  // 筛选功能暂时保留，后续可以根据需要实现后端筛选
  console.log('应用筛选:', { filterSrcIP: filterSrcIP.value, filterDstIP: filterDstIP.value, filterPort: filterPort.value, dateRange: dateRange.value })
}

function resetFilter() {
  filterSrcIP.value = ''
  filterDstIP.value = ''
  filterPort.value = ''
  dateRange.value = null
}

watch(() => props.domain, (newDomain) => {
  if (newDomain && props.modelValue) {
    load()
  }
})

watch(() => props.modelValue, (val) => {
  if (val && props.domain) {
    load()
  }
})

onMounted(() => {
  window.addEventListener('resize', handleResize)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  chartInstances.forEach(chart => chart.dispose())
  chartInstances = []
})

function handleResize() {
  chartInstances.forEach(chart => chart.resize())
}
</script>

<style scoped>
.dom-modal {
  min-height: 400px;
}

.dom-filters {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 16px;
  border-bottom: 1px solid #ebeef5;
  margin-bottom: 16px;
}

.dom-stats {
  display: flex;
  gap: 12px;
  padding: 0 16px 16px;
  flex-wrap: wrap;
}

.dom-stat-card {
  flex: 1;
  min-width: 120px;
  padding: 12px;
  background: #f5f7fa;
  border-radius: 4px;
  text-align: center;
}

.dom-stat-label {
  font-size: 12px;
  color: #909399;
  margin-bottom: 4px;
}

.dom-stat-value {
  font-size: 20px;
  font-weight: 600;
  color: #303133;
}

.dom-charts {
  padding: 0 16px 16px;
}

.dom-chart-row {
  display: flex;
  gap: 16px;
  margin-bottom: 16px;
}

.dom-chart-box {
  flex: 1;
  min-width: 0;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-radius: 4px;
  padding: 12px;
}

.dom-chart-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 12px;
}

.dom-chart {
  width: 100%;
  height: 240px;
}

.dom-empty {
  padding: 60px 0;
  text-align: center;
}
</style>
