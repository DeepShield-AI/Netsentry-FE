<template>
  <el-dialog
    v-model="visible"
    :title="`域名分析 -> ${domain}`"
    width="90%"
    :close-on-click-modal="false"
    destroy-on-close
  >
    <div v-loading="loading" class="dda-modal">
      <div class="dda-panels">
        <!-- 源IP表 -->
        <div class="dda-panel">
          <el-table
            :data="srcPagedItems"
            size="small"
            stripe
            height="480"
            style="width:100%"
            :row-style="{ height: '36px' }"
            :cell-style="{ padding: '6px 0' }"
          >
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ (srcPage - 1) * srcPageSize + $index + 1 }}</template>
            </el-table-column>
            <el-table-column label="源IP" min-width="140">
              <template #default="{ row }">
                <el-button link type="primary" size="small">{{ row.ip }}</el-button>
              </template>
            </el-table-column>
            <el-table-column label="总请求数" min-width="160">
              <template #default="{ row }">
                <div class="dda-bar-cell">
                  <span class="dda-bar-val">{{ row.requests }}</span>
                  <div class="dda-bar-bg">
                    <div
                      class="dda-bar-fill"
                      :style="{ width: barWidth(row.requests, row.max_requests) }"
                    ></div>
                  </div>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="失败次数" width="100" align="center">
              <template #default="{ row }">{{ row.failures }}</template>
            </el-table-column>
            <el-table-column label="平均时延" width="100" align="center">
              <template #default="{ row }">{{ row.avg_latency_ms > 0 ? row.avg_latency_ms.toFixed(1) + 'ms' : '-' }}</template>
            </el-table-column>
          </el-table>
          <div class="dda-pagination">
            <el-pagination
              v-model:current-page="srcPage"
              v-model:page-size="srcPageSize"
              :page-sizes="[20, 50, 100]"
              :total="srcIPs.length"
              layout="prev, pager, next, total"
              small
            />
          </div>
        </div>

        <!-- 目标IP表 -->
        <div class="dda-panel">
          <el-table
            :data="dstPagedItems"
            size="small"
            stripe
            height="480"
            style="width:100%"
            :row-style="{ height: '36px' }"
            :cell-style="{ padding: '6px 0' }"
          >
            <el-table-column label="序号" width="60" align="center">
              <template #default="{ $index }">{{ (dstPage - 1) * dstPageSize + $index + 1 }}</template>
            </el-table-column>
            <el-table-column label="目标IP" min-width="140">
              <template #default="{ row }">
                <el-button link type="primary" size="small">{{ row.ip }}</el-button>
              </template>
            </el-table-column>
            <el-table-column label="总请求数" min-width="160">
              <template #default="{ row }">
                <div class="dda-bar-cell">
                  <span class="dda-bar-val">{{ row.requests }}</span>
                  <div class="dda-bar-bg">
                    <div
                      class="dda-bar-fill"
                      :style="{ width: barWidth(row.requests, row.max_requests) }"
                    ></div>
                  </div>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="失败次数" width="100" align="center">
              <template #default="{ row }">{{ row.failures }}</template>
            </el-table-column>
            <el-table-column label="平均时延" width="100" align="center">
              <template #default="{ row }">{{ row.avg_latency_ms > 0 ? row.avg_latency_ms.toFixed(1) + 'ms' : '-' }}</template>
            </el-table-column>
          </el-table>
          <div class="dda-pagination">
            <el-pagination
              v-model:current-page="dstPage"
              v-model:page-size="dstPageSize"
              :page-sizes="[20, 50, 100]"
              :total="dstIPs.length"
              layout="prev, pager, next, total"
              small
            />
          </div>
        </div>
      </div>

      <!-- 空状态 -->
      <div v-if="!loading && !analysis" class="dda-empty">
        <el-empty description="暂无该域名的分析数据" />
      </div>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed } from 'vue'
import { api } from '@/api/client'

const props = defineProps<{
  modelValue: boolean
  domain: string
  start1: number
  end1: number
  start2: number
  end2: number
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const loading = ref(false)
const analysis = ref<any>(null)

const srcIPs = computed(() => analysis.value?.src_ips ?? [])
const dstIPs = computed(() => analysis.value?.dst_ips ?? [])

const srcPage = ref(1)
const srcPageSize = ref(20)
const dstPage = ref(1)
const dstPageSize = ref(20)

const srcPagedItems = computed(() => {
  const start = (srcPage.value - 1) * srcPageSize.value
  return srcIPs.value.slice(start, start + srcPageSize.value)
})

const dstPagedItems = computed(() => {
  const start = (dstPage.value - 1) * dstPageSize.value
  return dstIPs.value.slice(start, start + dstPageSize.value)
})

function barWidth(val: number, max: number): string {
  if (!max || max <= 0) return '0%'
  return Math.max((val / max) * 100, 2) + '%'
}

async function loadAnalysis() {
  if (!props.domain) return
  loading.value = true
  try {
    const data = await api.domainDeltaAnalysis(
      props.domain,
      props.start1, props.end1,
      props.start2, props.end2,
    )
    analysis.value = data.found ? data.analysis : null
  } catch {
    analysis.value = null
  } finally {
    loading.value = false
  }
}

// Watch for domain changes to reload
import { watch } from 'vue'
watch(() => props.domain, () => {
  if (props.domain && props.modelValue) {
    srcPage.value = 1
    dstPage.value = 1
    loadAnalysis()
  }
})

watch(() => props.modelValue, (v) => {
  if (v && props.domain) {
    srcPage.value = 1
    dstPage.value = 1
    loadAnalysis()
  }
})
</script>

<style scoped>
.dda-modal {
  min-height: 300px;
}

.dda-panels {
  display: flex;
  gap: 16px;
}

.dda-panel {
  flex: 1;
  min-width: 0;
}

.dda-bar-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}

.dda-bar-val {
  min-width: 40px;
  font-size: 13px;
  color: #303133;
  text-align: right;
}

.dda-bar-bg {
  flex: 1;
  height: 16px;
  background: #f0f0f0;
  border-radius: 2px;
  overflow: hidden;
}

.dda-bar-fill {
  height: 100%;
  background: #67c23a;
  border-radius: 2px;
  transition: width 0.3s;
}

.dda-pagination {
  margin-top: 8px;
  display: flex;
  justify-content: flex-start;
}

.dda-empty {
  padding: 40px 0;
}
</style>
