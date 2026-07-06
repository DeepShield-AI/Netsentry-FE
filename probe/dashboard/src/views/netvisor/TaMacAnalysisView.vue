<template>
  <div class="nv-page">
    <el-card shadow="never">
      <template #header><div class="card-header"><span>MAC分析</span></div></template>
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
    xAxis: { type: 'category', data: ['00:1A:2B','00:1B:3C','00:1C:4D','00:1D:5E','00:1E:6F'] },
    yAxis: { type: 'value' },
    series: [{ type: 'bar', smooth: true, data: [1250,980,720,580,420], areaStyle: { opacity: 0.15 }, itemStyle: { color: '#5470c6' } }]
  })
}

onMounted(() => { render(); window.addEventListener('resize', () => chart?.resize()) })
onBeforeUnmount(() => { chart?.dispose() })
</script>

<style scoped>
.card-header { display: flex; align-items: center; justify-content: space-between; }
.chart-box { height: 400px; }
</style>
