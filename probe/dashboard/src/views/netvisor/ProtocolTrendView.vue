<template>
  <el-dialog
    v-model="visible"
    title="趋势图"
    width="1200px"
    align-center
    destroy-on-close
    class="protocol-trend-dialog"
  >
    <!-- 筛选栏 -->
    <div class="pt-toolbar">
      <div class="pt-filter-group">
        <span class="pt-filter-label">应用协议</span>
        <el-select v-model="selectedApp" size="default" style="width:200px" clearable filterable>
          <el-option label="任意协议" value="" />
          <el-option v-for="a in appList" :key="a" :label="a" :value="a" />
        </el-select>
      </div>
      <div class="pt-filter-group">
        <span class="pt-filter-label">时间范围</span>
        <el-date-picker
          v-model="selectedTimeRange"
          type="datetimerange"
          range-separator="至"
          start-placeholder="开始时间"
          end-placeholder="结束时间"
          size="default"
          style="width:380px"
          value-format="YYYY-MM-DD HH:mm:ss"
        />
      </div>
      <el-button type="primary" size="default" @click="load">
        <el-icon><Search /></el-icon> 搜索
      </el-button>
    </div>

    <!-- 图表区域 -->
    <div class="pt-charts">
      <div class="pt-chart-item">
        <div ref="uplinkChartRef" class="pt-chart" />
      </div>
      <div class="pt-chart-item">
        <div ref="downlinkChartRef" class="pt-chart" />
      </div>
      <div class="pt-chart-item">
        <div ref="connChartRef" class="pt-chart" />
      </div>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onBeforeUnmount } from 'vue'
import { Search } from '@element-plus/icons-vue'
import * as echarts from 'echarts'
import { api } from '@/api/client'

const props = defineProps<{
  modelValue: boolean
  protocol: { name: string; first_seen?: string; last_seen?: string } | null
}>()
const emit = defineEmits<{
  (e: 'update:modelValue', val: boolean): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (val) => emit('update:modelValue', val),
})

const selectedApp = ref('')
const selectedTimeRange = ref<[string, string] | null>(null)
const appList = ref<string[]>([])

const uplinkChartRef = ref<HTMLElement>()
const downlinkChartRef = ref<HTMLElement>()
const connChartRef = ref<HTMLElement>()

let uplinkChart: echarts.ECharts | null = null
let downlinkChart: echarts.ECharts | null = null
let connChart: echarts.ECharts | null = null

async function loadAppList() {
  try {
    const data = await api.trafficTopApps(200).catch(() => [] as any[])
    const arr = Array.isArray(data) ? data : []
    appList.value = arr.map((p: any) => p.key || 'Unknown').filter(Boolean)
  } catch {
    // ignore
  }
}

function fmtBps(n: number): string {
  if (n >= 1e9) return (n / 1e9).toFixed(3) + 'G'
  if (n >= 1e6) return (n / 1e6).toFixed(0) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(3) + 'k'
  return n.toFixed(0)
}

function fmtNum(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(Math.round(n))
}

function formatTime(ts: string): string {
  const d = new Date(ts)
  const h = String(d.getHours()).padStart(2, '0')
  const m = String(d.getMinutes()).padStart(2, '0')
  return `${h}:${m}`
}

async function load() {
  if (!selectedApp.value) return

  // Calculate seconds from time range if provided
  let seconds = 300
  if (selectedTimeRange.value && selectedTimeRange.value.length === 2) {
    const start = new Date(selectedTimeRange.value[0]).getTime()
    const end = new Date(selectedTimeRange.value[1]).getTime()
    seconds = Math.max(60, Math.floor((end - start) / 1000))
  }

  const data = await api.trafficAppBandwidth(selectedApp.value, seconds).catch(() => [] as any[])
  const arr = Array.isArray(data) ? data : []

  const timestamps = arr.map((p) => formatTime(p.ts))
  const uplinkData = arr.map((p) => ((p.bytes_out || 0) * 8))
  const downlinkData = arr.map((p) => ((p.bytes_in || 0) * 8))
  const connData = arr.map((p) => p.sessions || 0)

  renderLineChart(uplinkChartRef.value, 'uplink', timestamps, uplinkData, fmtBps)
  renderLineChart(downlinkChartRef.value, 'downlink', timestamps, downlinkData, fmtBps)
  renderLineChart(connChartRef.value, 'conn', timestamps, connData, fmtNum)
}

function renderLineChart(
  el: HTMLElement | undefined,
  type: string,
  xData: string[],
  yData: number[],
  formatter: (n: number) => string,
) {
  if (!el) return

  let chart: echarts.ECharts | null = null
  if (type === 'uplink') chart = uplinkChart
  else if (type === 'downlink') chart = downlinkChart
  else if (type === 'conn') chart = connChart

  if (!chart) {
    chart = echarts.init(el)
    if (type === 'uplink') uplinkChart = chart
    else if (type === 'downlink') downlinkChart = chart
    else connChart = chart
  }

  const titleMap: Record<string, string> = {
    uplink: '上行速率',
    downlink: '下行速率',
    conn: '连接数',
  }

  chart.setOption({
    legend: {
      data: [titleMap[type] || ''],
      right: 10,
      top: 10,
      textStyle: { fontSize: 12, color: '#666' },
    },
    tooltip: {
      trigger: 'axis',
      formatter: (params: any) => {
        const p = params[0]
        return `${p.name}<br/>${p.seriesName}: ${formatter(p.value)}`
      },
    },
    grid: { left: 60, right: 20, top: 40, bottom: 40 },
    xAxis: {
      type: 'category',
      data: xData,
      axisLabel: { rotate: 45, fontSize: 11, color: '#666' },
      axisLine: { lineStyle: { color: '#ddd' } },
      splitLine: { show: true, lineStyle: { type: 'dashed', color: '#eee' } },
    },
    yAxis: {
      type: 'value',
      name: 'bps',
      nameLocation: 'middle',
      nameGap: 45,
      nameTextStyle: { fontSize: 11, color: '#666' },
      axisLabel: { formatter, fontSize: 11, color: '#666' },
      axisLine: { lineStyle: { color: '#ddd' } },
      splitLine: { show: true, lineStyle: { type: 'dashed', color: '#eee' } },
    },
    series: [
      {
        name: titleMap[type] || '',
        type: 'line',
        smooth: true,
        symbol: 'none',
        data: yData,
        lineStyle: { width: 1.5, color: '#5b9bd5' },
        itemStyle: { color: '#5b9bd5' },
      },
    ],
  })
}

watch(visible, (val) => {
  if (val) {
    loadAppList()
    if (props.protocol) {
      selectedApp.value = props.protocol.name
      // Set default time range from protocol data
      if (props.protocol.first_seen && props.protocol.last_seen) {
        selectedTimeRange.value = [props.protocol.first_seen, props.protocol.last_seen]
      }
    }
    nextTick(() => {
      load()
    })
  }
})

watch(() => props.protocol, (val) => {
  if (val && visible.value) {
    selectedApp.value = val.name
    if (val.first_seen && val.last_seen) {
      selectedTimeRange.value = [val.first_seen, val.last_seen]
    }
    nextTick(() => {
      load()
    })
  }
})

onBeforeUnmount(() => {
  uplinkChart?.dispose()
  downlinkChart?.dispose()
  connChart?.dispose()
})
</script>

<style scoped>
.pt-toolbar {
  display: flex;
  align-items: center;
  gap: 16px;
  padding-bottom: 12px;
  border-bottom: 1px solid #ebeef5;
  margin-bottom: 12px;
}
.pt-filter-group {
  display: flex;
  align-items: center;
  gap: 8px;
}
.pt-filter-label {
  font-size: 13px;
  color: #606266;
  white-space: nowrap;
}
.pt-charts {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.pt-chart-item {
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 3px;
  padding: 8px;
}
.pt-chart {
  width: 100%;
  height: 300px;
}
</style>

<style>
.protocol-trend-dialog .el-dialog__body {
  padding: 16px 20px;
}
</style>
