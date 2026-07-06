<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>流量诊断</span></div></template>
      <div ref="chartRef" class="chart-box" />
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import * as echarts from 'echarts'

const chartRef = ref<HTMLElement | null>(null)
let chart: echarts.ECharts | null = null

function render() {
  if (!chartRef.value) return
  if (!chart) chart = echarts.init(chartRef.value)
  chart.setOption({
    tooltip: { trigger: 'axis' },
    grid: { left: 50, right: 20, top: 20, bottom: 30 },
    xAxis: { type: 'category', data: ['09:58','09:59','10:00','10:01','10:02','10:03','10:04','10:05','10:06','10:07','10:08','10:09','10:10','10:11'] },
    yAxis: { type: 'value' },
    series: [{ type: 'line', smooth: true, data: [45,52,48,55,42,48,58,22,35,45,50,42,48,44], areaStyle: { opacity: 0.15 }, itemStyle: { color: '#5470c6' } }]
  })
}

onMounted(() => { render(); window.addEventListener('resize', () => chart?.resize()) })
onBeforeUnmount(() => { chart?.dispose() })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-box { height: 400px; }
</style>
