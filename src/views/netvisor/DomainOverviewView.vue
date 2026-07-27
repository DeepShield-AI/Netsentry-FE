<template>
  <div class="nv-page">
    <div class="domain-tabs">
      <button type="button" class="domain-tab" :class="{ active: activeTab === 'overview' }" @click="switchTab('overview')">域名概况</button>
      <button type="button" class="domain-tab" :class="{ active: activeTab === 'history' }" @click="switchTab('history')">历史请求</button>
      <button type="button" class="domain-tab" :class="{ active: activeTab === 'diff' }" @click="switchTab('diff')">域名差量</button>
      <button type="button" class="domain-tab" :class="{ active: activeTab === 'trend' }" @click="switchTab('trend')">域名趋势</button>
    </div>

    <!-- Tab 1: 域名概况 -->
    <div v-show="activeTab === 'overview'" class="tab-content">
      <div class="filter-bar">
        <div class="filter-left">
          <label class="filter-label">
            <span>自动刷新</span>
            <select v-model="refreshInterval" class="filter-select">
              <option value="0">10s</option>
              <option value="10">30s</option>
              <option value="30">1min</option>
              <option value="60">5min</option>
            </select>
          </label>
          <label class="filter-label">
            <input type="text" v-model="searchKeyword" placeholder="关键字搜索" class="filter-input" />
          </label>
          <button type="button" class="btn-primary" @click="handleSearch">搜索</button>
          <button type="button" class="btn-secondary" @click="handleReset">重置</button>
        </div>
        <div class="filter-right">
          <el-button size="small" :icon="Download" circle title="导出"></el-button>
          <el-button size="small" :icon="Refresh" circle @click="loadOverviewData" :loading="loading"></el-button>
        </div>
      </div>

      <div class="table-container">
        <table class="data-table">
          <thead>
            <tr>
              <th style="width:50px">序号</th>
              <th style="min-width:200px">域名 <span class="sort-icon">⇅</span></th>
              <th style="width:130px">请求IP</th>
              <th style="width:120px">地理位置</th>
              <th style="width:90px">请求端口</th>
              <th style="width:160px">最后访问时间 <span class="sort-icon">⇅</span></th>
              <th style="width:110px">总请求数 <span class="sort-icon">⇅</span></th>
              <th style="width:105px">DNS请求数 <span class="sort-icon">⇅</span></th>
              <th style="width:108px">HTTP请求数 <span class="sort-icon">⇅</span></th>
              <th style="width:112px">HTTPS请求数 <span class="sort-icon">⇅</span></th>
              <th style="width:88px">HTTP2xx <span class="sort-icon">⇅</span></th>
              <th style="width:88px">HTTP3xx <span class="sort-icon">⇅</span></th>
              <th style="width:88px">HTTP4xx <span class="sort-icon">⇅</span></th>
              <th style="width:88px">HTTP5xx <span class="sort-icon">⇅</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, idx) in paginatedOverviewData" :key="idx" :class="{ 'row-even': idx % 2 === 0 }">
              <td>{{ (currentPage - 1) * pageSize + idx + 1 }}</td>
              <td><a href="#" class="link-text">{{ row.domain }}</a></td>
              <td class="text-muted">{{ row.requestIp }}</td>
              <td><span v-if="row.location" class="location-tag">{{ row.location }}</span><span v-else class="text-muted">—</span></td>
              <td class="text-center">{{ row.port }}</td>
              <td class="text-muted">{{ row.lastVisitTime }}</td>
              <td class="text-right"><strong>{{ formatNumber(row.totalRequests) }}</strong></td>
              <td class="text-right">{{ formatNumber(row.dnsRequests) }}</td>
              <td class="text-right">{{ formatNumber(row.httpRequests) }}</td>
              <td class="text-right">{{ formatNumber(row.httpsRequests) }}</td>
              <td class="text-right">{{ formatNumber(row.http2xx) }}</td>
              <td class="text-right">{{ formatNumber(row.http3xx) }}</td>
              <td class="text-right">{{ formatNumber(row.http4xx) }}</td>
              <td class="text-right">{{ formatNumber(row.http5xx) }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="pagination-bar">
        <div class="pagination-info">共 {{ overviewTotal }} 条</div>
        <div class="pagination-controls">
          <button class="page-btn" :disabled="currentPage === 1" @click="currentPage = 1">&lt;</button>
          <button class="page-btn" :disabled="currentPage === 1" @click="currentPage--">&laquo;</button>
          <button 
            v-for="page in visiblePages" 
            :key="page" 
            class="page-btn" 
            :class="{ active: currentPage === page }"
            @click="currentPage = page"
          >{{ page }}</button>
          <button class="page-btn" :disabled="currentPage >= totalPages" @click="currentPage++">&raquo;</button>
          <button class="page-btn" :disabled="currentPage >= totalPages" @click="currentPage = totalPages">&gt;</button>
          <span class="page-jump">到第</span>
          <input type="number" v-model.number="jumpPage" class="page-input" min="1" :max="totalPages" />
          <span class="page-jump">页</span>
          <select v-model="pageSize" class="page-size-select">
            <option :value="100">100条/页</option>
            <option :value="200">200条/页</option>
            <option :value="500">500条/页</option>
          </select>
        </div>
      </div>
    </div>

    <!-- Tab 2: 历史请求 -->
    <div v-show="activeTab === 'history'" class="tab-content">
      <div class="filter-bar filter-bar-advanced">
        <div class="filter-left">
          <div class="ip-version-toggle">
            <button type="button" class="version-btn" :class="{ active: ipVersion === 'ipv4' }" @click="ipVersion = 'ipv4'">IPv4</button>
            <button type="button" class="version-btn" :class="{ active: ipVersion === 'ipv6' }" @click="ipVersion = 'ipv6'">IPv6</button>
          </div>
          <label class="filter-label">
            <span>源IP</span>
            <select v-model="sourceIpFilter" class="filter-select-sm">
              <option value="">任意</option>
              <option value="101.6.15.130">101.6.15.130</option>
              <option value="101.6.6.6">101.6.6.6</option>
              <option value="91.127.0.0">91.127.0.0</option>
            </select>
          </label>
          <label class="filter-label">
            <span>目标IP</span>
            <select v-model="targetIpFilter" class="filter-select-sm">
              <option value="">任意</option>
              <option value="80/8000-808C">80 / 8000-808C</option>
              <option value="443">443</option>
              <option value="53">53</option>
            </select>
          </label>
          <label class="filter-label">
            <span>源IP口</span>
            <select v-model="sourcePortFilter" class="filter-select-sm">
              <option value="">任意</option>
              <option value="80/8000-808C">80 / 8000-808C</option>
            </select>
          </label>
          <label class="filter-label">
            <span>目标端口</span>
            <select v-model="targetPortFilter" class="filter-select-sm">
              <option value="">80 / 8000-808C</option>
              <option value="80">80</option>
              <option value="443">443</option>
              <option value="53">53</option>
            </select>
          </label>
          <label class="filter-label">
            <span>请求域名</span>
            <input type="text" v-model="historyDomainSearch" placeholder="" class="filter-input-sm" />
          </label>
        </div>
        <div class="filter-right">
          <label class="filter-label-time">
            <span>时间范围</span>
            <input type="text" v-model="historyTimeRange" placeholder="2026-07-27 09:04:19 - 2026-07-27 09:19:19" class="filter-input-time" readonly />
          </label>
          <button type="button" class="btn-primary btn-sm" @click="loadHistoryData">
            <el-icon><Search /></el-icon>
          </button>
          <button type="button" class="btn-secondary btn-sm" @click="loadHistoryData">
            <el-icon><Refresh /></el-icon>
          </button>
        </div>
      </div>

      <div class="table-container">
        <table class="data-table">
          <thead>
            <tr>
              <th style="width:50px">序号</th>
              <th style="min-width:200px">域名 <span class="sort-icon">⇅</span></th>
              <th style="width:130px">请求IP</th>
              <th style="width:120px">地理位置</th>
              <th style="width:90px">请求端口</th>
              <th style="width:160px">最后访问时间 <span class="sort-icon">⇅</span></th>
              <th style="width:110px">总请求数 <span class="sort-icon">⇅</span></th>
              <th style="width:105px">DNS请求数 <span class="sort-icon">⇅</span></th>
              <th style="width:108px">HTTP请求数 <span class="sort-icon">⇅</span></th>
              <th style="width:112px">HTTPS请求数 <span class="sort-icon">⇅</span></th>
              <th style="width:88px">HTTP2xx <span class="sort-icon">⇅</span></th>
              <th style="width:88px">HTTP3xx <span class="sort-icon">⇅</span></th>
              <th style="width:88px">HTTP4xx <span class="sort-icon">⇅</span></th>
              <th style="width:88px">HTTP5xx <span class="sort-icon">⇅</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, idx) in paginatedHistoryData" :key="idx" :class="{ 'row-even': idx % 2 === 0 }">
              <td>{{ (currentPage - 1) * pageSize + idx + 1 }}</td>
              <td><a href="#" class="link-text">{{ row.domain }}</a></td>
              <td class="text-muted">{{ row.requestIp }}</td>
              <td><span v-if="row.location" class="location-tag location-bgp">{{ row.location }}</span></td>
              <td class="text-center">{{ row.port }}</td>
              <td class="text-muted">{{ row.lastVisitTime }}</td>
              <td class="text-right"><strong>{{ formatNumber(row.totalRequests) }}</strong></td>
              <td class="text-right text-link">{{ formatNumber(row.dnsRequests) }}</td>
              <td class="text-right">{{ formatNumber(row.httpRequests) }}</td>
              <td class="text-right">{{ formatNumber(row.httpsRequests) }}</td>
              <td class="text-right">{{ formatNumber(row.http2xx) }}</td>
              <td class="text-right">{{ formatNumber(row.http3xx) }}</td>
              <td class="text-right">{{ formatNumber(row.http4xx) }}</td>
              <td class="text-right">{{ formatNumber(row.http5xx) }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="pagination-bar">
        <div class="pagination-info">共 {{ historyTotal }} 条</div>
        <div class="pagination-controls">
          <button class="page-btn" :disabled="currentPage === 1" @click="currentPage = 1">&lt;</button>
          <button class="page-btn" :disabled="currentPage === 1" @click="currentPage--">&laquo;</button>
          <button 
            v-for="page in visiblePages" 
            :key="page" 
            class="page-btn" 
            :class="{ active: currentPage === page }"
            @click="currentPage = page"
          >{{ page }}</button>
          <button class="page-btn" :disabled="currentPage >= totalPages" @click="currentPage++">&raquo;</button>
          <button class="page-btn" :disabled="currentPage >= totalPages" @click="currentPage = totalPages">&gt;</button>
          <span class="page-jump">到第</span>
          <input type="number" v-model.number="jumpPage" class="page-input" min="1" :max="totalPages" />
          <span class="page-jump">页</span>
          <select v-model="pageSize" class="page-size-select">
            <option :value="100">100条/页</option>
            <option :value="200">200条/页</option>
            <option :value="500">500条/页</option>
          </select>
        </div>
      </div>
    </div>

    <!-- Tab 3: 域名差量 -->
    <div v-show="activeTab === 'diff'" class="tab-content">
      <div class="filter-bar filter-bar-diff">
        <div class="filter-left">
          <label class="filter-label">
            <span>源IP</span>
            <select v-model="diffSourceIp" class="filter-select-sm">
              <option value="">任意</option>
              <option value="101.6.6.6">101.6.6.6</option>
              <option value="101.6.15.130">101.6.15.130</option>
            </select>
          </label>
          <label class="filter-label">
            <span>目标IP</span>
            <select v-model="diffTargetIp" class="filter-select-sm">
              <option value="">任意</option>
              <option value="80/8000-808C">80 / 8000-808C</option>
              <option value="53">53</option>
            </select>
          </label>
          <label class="filter-label">
            <span>源IP口</span>
            <select v-model="diffSourcePort" class="filter-select-sm">
              <option value="">任意</option>
              <option value="80/8000-808C">80 / 8000-808C</option>
            </select>
          </label>
          <label class="filter-label">
            <span>目标端口</span>
            <select v-model="diffTargetPort" class="filter-select-sm">
              <option value="">80 / 8000-808C</option>
              <option value="80">80</option>
              <option value="443">443</option>
              <option value="53">53</option>
            </select>
          </label>
          <label class="filter-label">
            <span>时间段1</span>
            <input type="text" v-model="timeRange1" placeholder="2026-07-27 07:30:07 - 2026-07-27 08:30:07" class="filter-input-md" readonly />
          </label>
          <label class="filter-label">
            <span>时间段2</span>
            <input type="text" v-model="timeRange2" placeholder="2026-07-27 08:30:07 - 2026-07-27 09:30:07" class="filter-input-md" readonly />
          </label>
          <label class="filter-label">
            <span>错误</span>
            <select v-model="errorType" class="filter-select-xs">
              <option value="">任意</option>
              <option value="4xx">4xx</option>
              <option value="5xx">5xx</option>
            </select>
          </label>
          <label class="filter-label">
            <span>请求域名</span>
            <input type="text" v-model="diffDomainSearch" placeholder="" class="filter-input-sm" />
          </label>
        </div>
        <div class="filter-right">
          <label class="filter-label">
            <span>链路</span>
            <select v-model="linkType" class="filter-select-xs">
              <option value="">任意</option>
              <option value="eth0">eth0</option>
              <option value="eth1">eth1</option>
            </select>
          </label>
          <button type="button" class="btn-primary btn-sm" @click="loadDiffData">
            <el-icon><Search /></el-icon>
          </button>
          <button type="button" class="btn-secondary btn-sm" @click="loadDiffData">
            <el-icon><Refresh /></el-icon>
          </button>
        </div>
      </div>

      <div class="table-container table-container-wide">
        <table class="data-table data-table-diff">
          <thead>
            <tr>
              <th style="width:45px">序号</th>
              <th style="min-width:180px">域名 <span class="sort-icon">⇅</span></th>
              <th style="width:120px">请求IP</th>
              <th style="width:110px">地理位置</th>
              <th style="width:85px">请求端口</th>
              <th style="width:105px">总请求数1 <span class="sort-icon">⇅</span></th>
              <th style="width:105px">总请求数2 <span class="sort-icon">⇅</span></th>
              <th style="width:95px">DNS请求1 <span class="sort-icon">⇅</span></th>
              <th style="width:95px">DNS请求2 <span class="sort-icon">⇅</span></th>
              <th style="width:75px">20x1 <span class="sort-icon">⇅</span></th>
              <th style="width:75px">20x2 <span class="sort-icon">⇅</span></th>
              <th style="width:75px">30x1 <span class="sort-icon">⇅</span></th>
              <th style="width:75px">30x2 <span class="sort-icon">⇅</span></th>
              <th style="width:75px">40x1 <span class="sort-icon">⇅</span></th>
              <th style="width:75px">40x2 <span class="sort-icon">⇅</span></th>
              <th style="width:75px">50x1 <span class="sort-icon">⇅</span></th>
              <th style="width:75px">50x2 <span class="sort-icon">⇅</span></th>
              <th style="width:82px">HTTPS1 <span class="sort-icon">⇅</span></th>
              <th style="width:82px">HTTPS2 <span class="sort-icon">⇅</span></th>
              <th style="width:100px">请求差值 <span class="sort-icon">⇅</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, idx) in paginatedDiffData" :key="idx" :class="{ 'row-even': idx % 2 === 0 }">
              <td>{{ (currentPage - 1) * pageSize + idx + 1 }}</td>
              <td><a href="#" class="link-text">{{ row.domain }}</a></td>
              <td class="text-muted">{{ row.requestIp }}</td>
              <td><span class="location-tag location-bgp">{{ row.location }}</span></td>
              <td class="text-center">{{ row.port }}</td>
              <td class="text-right">{{ formatNumber(row.totalReq1) }}</td>
              <td class="text-right">{{ formatNumber(row.totalReq2) }}</td>
              <td class="text-right text-link">{{ formatNumber(row.dnsReq1) }}</td>
              <td class="text-right text-link">{{ formatNumber(row.dnsReq2) }}</td>
              <td class="text-right">{{ formatNumber(row.req20x1) }}</td>
              <td class="text-right">{{ formatNumber(row.req20x2) }}</td>
              <td class="text-right">{{ formatNumber(row.req30x1) }}</td>
              <td class="text-right">{{ formatNumber(row.req30x2) }}</td>
              <td class="text-right">{{ formatNumber(row.req40x1) }}</td>
              <td class="text-right">{{ formatNumber(row.req40x2) }}</td>
              <td class="text-right">{{ formatNumber(row.req50x1) }}</td>
              <td class="text-right">{{ formatNumber(row.req50x2) }}</td>
              <td class="text-right">{{ formatNumber(row.https1) }}</td>
              <td class="text-right">{{ formatNumber(row.https2) }}</td>
              <td class="text-right diff-value" :class="{ positive: row.errorDiff > 0, negative: row.errorDiff < 0 }">
                {{ row.errorDiff > 0 ? '+' : '' }}{{ formatNumber(row.errorDiff) }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="pagination-bar">
        <div class="pagination-info">共 {{ diffTotal }} 条</div>
        <div class="pagination-controls">
          <button class="page-btn" :disabled="currentPage === 1" @click="currentPage = 1">&lt;</button>
          <button class="page-btn" :disabled="currentPage === 1" @click="currentPage--">&laquo;</button>
          <button 
            v-for="page in visiblePages" 
            :key="page" 
            class="page-btn" 
            :class="{ active: currentPage === page }"
            @click="currentPage = page"
          >{{ page }}</button>
          <button class="page-btn" :disabled="currentPage >= totalPages" @click="currentPage++">&raquo;</button>
          <button class="page-btn" :disabled="currentPage >= totalPages" @click="currentPage = totalPages">&gt;</button>
          <span class="page-jump">到第</span>
          <input type="number" v-model.number="jumpPage" class="page-input" min="1" :max="totalPages" />
          <span class="page-jump">页</span>
          <select v-model="pageSize" class="page-size-select">
            <option :value="100">100条/页</option>
            <option :value="200">200条/页</option>
            <option :value="500">500条/页</option>
          </select>
        </div>
      </div>
    </div>

    <!-- Tab 4: 域名趋势 -->
    <div v-show="activeTab === 'trend'" class="tab-content tab-trend">
      <div class="filter-bar">
        <div class="filter-left">
          <label class="filter-label">
            <span>源IP</span>
            <select v-model="trendSourceIp" class="filter-select-sm">
              <option value="">任意</option>
              <option value="101.6.6.6">101.6.6.6</option>
              <option value="101.6.15.130">101.6.15.130</option>
            </select>
          </label>
          <label class="filter-label">
            <span>目标IP</span>
            <select v-model="trendTargetIp" class="filter-select-sm">
              <option value="">任意</option>
              <option value="80/8000-808C">80 / 8000-808C</option>
              <option value="53">53</option>
            </select>
          </label>
          <label class="filter-label">
            <span>源IP口</span>
            <select v-model="trendSourcePort" class="filter-select-sm">
              <option value="">任意</option>
              <option value="80/8000-808C">80 / 8000-808C</option>
            </select>
          </label>
          <label class="filter-label">
            <span>目标端口</span>
            <select v-model="trendTargetPort" class="filter-select-sm">
              <option value="">80 / 8000-808C</option>
              <option value="80">80</option>
              <option value="443">443</option>
              <option value="53">53</option>
            </select>
          </label>
          <label class="filter-label">
            <span>请求域名</span>
            <input type="text" v-model="trendDomainSearch" placeholder="" class="filter-input-sm" />
          </label>
        </div>
        <div class="filter-right">
          <label class="filter-label-time">
            <span>时间范围</span>
            <input type="text" v-model="trendTimeRange" placeholder="2026-07-27 09:05:56 - 2026-07-27 09:20:56" class="filter-input-time" readonly />
          </label>
          <button type="button" class="btn-primary btn-sm" @click="loadTrendData">
            <el-icon><Search /></el-icon>
          </button>
          <button type="button" class="btn-secondary btn-sm" @click="loadTrendData">
            <el-icon><Refresh /></el-icon>
          </button>
        </div>
      </div>

      <!-- 活跃域名个数图表 -->
      <div class="chart-section">
        <h3 class="section-title">活跃域名个数</h3>
        <div ref="activeDomainChartRef" class="chart-box-large"></div>
      </div>

      <!-- 域名请求数图表 -->
      <div class="chart-section">
        <h3 class="section-title">域名请求数</h3>
        <div ref="requestChartRef" class="chart-box-huge"></div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import { Search, Refresh, Download } from '@element-plus/icons-vue'
import * as echarts from 'echarts'
import { mockDomainOverview, mockHistoryRequests, mockDomainDiff, mockDomainTrend } from './mock-data'

// 状态管理
const activeTab = ref('overview')
const loading = ref(false)
const searchKeyword = ref('')
const refreshInterval = ref('0')
const currentPage = ref(1)
const pageSize = ref(100)
const jumpPage = ref(1)

// 历史请求筛选
const ipVersion = ref('ipv4')
const sourceIpFilter = ref('')
const targetIpFilter = ref('')
const sourcePortFilter = ref('')
const targetPortFilter = ref('')
const historyDomainSearch = ref('')
const historyTimeRange = ref('2026-07-27 09:04:19 - 2026-07-27 09:19:19')

// 差量筛选
const diffSourceIp = ref('')
const diffTargetIp = ref('')
const diffSourcePort = ref('')
const diffTargetPort = ref('')
const timeRange1 = ref('2026-07-27 07:30:07 - 2026-07-27 08:30:07')
const timeRange2 = ref('2026-07-27 08:30:07 - 2026-07-27 09:30:07')
const errorType = ref('')
const diffDomainSearch = ref('')
const linkType = ref('')

// 趋势筛选
const trendSourceIp = ref('')
const trendTargetIp = ref('')
const trendSourcePort = ref('')
const trendTargetPort = ref('')
const trendDomainSearch = ref('')
const trendTimeRange = ref('2026-07-27 09:05:56 - 2026-07-27 09:20:56')

// 数据存储
const overviewData = ref<any[]>([])
const historyData = ref<any[]>([])
const diffData = ref<any[]>([])
const trendData = ref<any>(null)

// 图表引用
const activeDomainChartRef = ref<HTMLElement | null>(null)
const requestChartRef = ref<HTMLElement | null>(null)
let activeDomainChart: echarts.ECharts | null = null
let requestChart: echarts.ECharts | null = null

// 计算属性
const overviewTotal = computed(() => 30711)
const historyTotal = computed(() => 25132)
const diffTotal = computed(() => 40215)

const totalPages = computed(() => {
  const total = activeTab.value === 'overview' ? overviewTotal.value : 
                activeTab.value === 'history' ? historyTotal.value :
                activeTab.value === 'diff' ? diffTotal.value : 1
  return Math.ceil(total / pageSize.value)
})

const visiblePages = computed(() => {
  const pages: number[] = []
  const start = Math.max(1, currentPage.value - 2)
  const end = Math.min(totalPages.value, start + 4)
  for (let i = start; i <= end; i++) {
    pages.push(i)
  }
  return pages
})

const paginatedOverviewData = computed(() => {
  return overviewData.value.slice((currentPage.value - 1) * pageSize.value, currentPage.value * pageSize.value)
})

const paginatedHistoryData = computed(() => {
  return historyData.value.slice((currentPage.value - 1) * pageSize.value, currentPage.value * pageSize.value)
})

const paginatedDiffData = computed(() => {
  return diffData.value.slice((currentPage.value - 1) * pageSize.value, currentPage.value * pageSize.value)
})

// 方法
function switchTab(tab: string) {
  activeTab.value = tab
  currentPage.value = 1
  
  if (tab === 'overview' && !overviewData.value.length) loadOverviewData()
  else if (tab === 'history' && !historyData.value.length) loadHistoryData()
  else if (tab === 'diff' && !diffData.value.length) loadDiffData()
  else if (tab === 'trend' && !trendData.value) {
    loadTrendData()
  }
}

async function loadOverviewData() {
  loading.value = true
  try {
    await new Promise(resolve => setTimeout(resolve, 300))
    overviewData.value = mockDomainOverview()
  } finally {
    loading.value = false
  }
}

async function loadHistoryData() {
  loading.value = true
  try {
    await new Promise(resolve => setTimeout(resolve, 300))
    historyData.value = mockHistoryRequests()
  } finally {
    loading.value = false
  }
}

async function loadDiffData() {
  loading.value = true
  try {
    await new Promise(resolve => setTimeout(resolve, 300))
    diffData.value = mockDomainDiff()
  } finally {
    loading.value = false
  }
}

async function loadTrendData() {
  loading.value = true
  try {
    await new Promise(resolve => setTimeout(resolve, 300))
    trendData.value = mockDomainTrend()
    await nextTick()
    renderCharts()
  } finally {
    loading.value = false
  }
}

function renderCharts() {
  if (!trendData.value) return

  // 渲染活跃域名个数图表
  if (activeDomainChartRef.value) {
    if (!activeDomainChart) {
      activeDomainChart = echarts.init(activeDomainChartRef.value)
    }
    
    activeDomainChart.setOption({
      tooltip: {
        trigger: 'axis',
        axisPointer: { type: 'cross' }
      },
      grid: {
        left: 60,
        right: 20,
        top: 40,
        bottom: 60
      },
      xAxis: {
        type: 'category',
        data: trendData.value.activeDomains.map(d => d.time),
        axisLabel: {
          rotate: 45,
          fontSize: 11,
          interval: Math.floor(trendData.value.activeDomains.length / 12)
        },
        boundaryGap: false
      },
      yAxis: {
        type: 'value',
        name: '活跃域名个数',
        axisLabel: {
          fontSize: 11,
          formatter: '{value}'
        },
        splitLine: {
          show: true,
          lineStyle: { type: 'dashed' }
        }
      },
      series: [{
        type: 'line',
        data: trendData.value.activeDomains.map(d => d.count),
        smooth: true,
        symbol: 'none',
        lineStyle: {
          color: '#5470c6',
          width: 2
        },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(84,112,198,0.25)' },
            { offset: 1, color: 'rgba(84,112,198,0.02)' }
          ])
        }
      }]
    })
  }

  // 渲染域名请求数图表（堆叠面积图）
  if (requestChartRef.value) {
    if (!requestChart) {
      requestChart = echarts.init(requestChartRef.value)
    }

    const categories = ['all', 'https20x', 'http20x', 'http30x', 'http50x']
    const colors = ['#5470c6', '#91cc75', '#fac858', '#ee6666', '#73c0de']
    const names = ['全部', 'https20x', 'http20x', 'http30x', 'http50x']

    requestChart.setOption({
      tooltip: {
        trigger: 'axis',
        axisPointer: { type: 'cross' }
      },
      legend: {
        data: names,
        top: 10,
        textStyle: { fontSize: 12 }
      },
      grid: {
        left: 60,
        right: 60,
        top: 60,
        bottom: 60
      },
      xAxis: {
        type: 'category',
        data: trendData.value.requests.map(d => d.time),
        boundaryGap: false,
        axisLabel: {
          rotate: 45,
          fontSize: 11,
          interval: Math.floor(trendData.value.requests.length / 12)
        }
      },
      yAxis: {
        type: 'value',
        name: '请求数',
        axisLabel: {
          fontSize: 11,
          formatter: function(value: number) {
            if (value >= 1000000) return (value / 1000000).toFixed(1) + 'M'
            if (value >= 1000) return (value / 1000).toFixed(0) + 'K'
            return value.toString()
          }
        },
        splitLine: {
          show: true,
          lineStyle: { type: 'dashed' }
        }
      },
      series: categories.map((cat, idx) => ({
        name: names[idx],
        type: 'line',
        stack: 'total',
        smooth: true,
        symbol: 'none',
        emphasis: { focus: 'series' as const },
        data: trendData.value.requests.map(d => d[cat]),
        lineStyle: { color: colors[idx], width: 1.5 },
        itemStyle: { color: colors[idx] },
        areaStyle: { opacity: 0.7 }
      }))
    })
  }
}

function handleSearch() {
  currentPage.value = 1
  loadOverviewData()
}

function handleReset() {
  searchKeyword.value = ''
  currentPage.value = 1
  loadOverviewData()
}

function formatNumber(num: number): string {
  return num.toLocaleString()
}

// 自动刷新
let timer: any = null
watch(refreshInterval, (val) => {
  if (timer) clearInterval(timer)
  const intervalMap: Record<string, number> = { '0': 10000, '10': 30000, '30': 60000, '60': 300000 }
  const interval = intervalMap[val] || 10000
  if (interval > 0) {
    timer = setInterval(() => {
      if (activeTab.value === 'overview') loadOverviewData()
      else if (activeTab.value === 'history') loadHistoryData()
      else if (activeTab.value === 'diff') loadDiffData()
      else if (activeTab.value === 'trend') loadTrendData()
    }, interval)
  }
})

// 窗口大小变化处理
function handleResize() {
  activeDomainChart?.resize()
  requestChart?.resize()
}

onMounted(async () => {
  await loadOverviewData()
  window.addEventListener('resize', handleResize)
})

onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  window.removeEventListener('resize', handleResize)
  activeDomainChart?.dispose()
  requestChart?.dispose()
})
</script>

<style scoped>
.nv-page {
  padding: 16px;
  background: #f5f7fa;
  min-height: calc(100vh - 84px);
}

/* Tabs 样式 */
.domain-tabs {
  display: flex;
  gap: 2px;
  margin-bottom: 16px;
  padding: 0 4px;
  border-bottom: 2px solid #e4e7ed;
}

.domain-tab {
  padding: 10px 24px;
  font-size: 14px;
  font-weight: 500;
  color: #606266;
  background: transparent;
  border: none;
  border-bottom: 2px solid transparent;
  cursor: pointer;
  transition: all 0.3s ease;
  position: relative;
  bottom: -2px;
}

.domain-tab:hover {
  color: #409eff;
}

.domain-tab.active {
  color: #409eff;
  border-bottom-color: #409eff;
  font-weight: 600;
}

.tab-content {
  animation: fadeIn 0.3s ease-in-out;
}

@keyframes fadeIn {
  from {
    opacity: 0;
    transform: translateY(8px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

/* 过滤栏样式 */
.filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 16px;
  background: white;
  border-radius: 4px;
  margin-bottom: 12px;
  box-shadow: 0 1px 4px rgba(0,0,0,0.08);
  flex-wrap: wrap;
  gap: 12px;
}

.filter-left {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.filter-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.filter-label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: #606266;
}

.filter-label span {
  white-space: nowrap;
  color: #909399;
}

.filter-select,
.filter-select-sm,
.filter-select-xs {
  padding: 6px 10px;
  border: 1px solid #dcdfe6;
  border-radius: 4px;
  font-size: 13px;
  color: #303133;
  outline: none;
  background: white;
  cursor: pointer;
}

.filter-select { min-width: 120px; }
.filter-select-sm { min-width: 110px; }
.filter-select-xs { min-width: 70px; }

.filter-input,
.filter-input-sm,
.filter-input-md,
.filter-input-time {
  padding: 6px 10px;
  border: 1px solid #dcdfe6;
  border-radius: 4px;
  font-size: 13px;
  color: #303133;
  outline: none;
  background: white;
}

.filter-input { width: 200px; }
.filter-input-sm { width: 140px; }
.filter-input-md { width: 280px; }
.filter-input-time { width: 320px; }

.btn-primary,
.btn-secondary {
  padding: 6px 16px;
  border: none;
  border-radius: 4px;
  font-size: 13px;
  cursor: pointer;
  transition: all 0.3s;
  font-weight: 500;
}

.btn-primary {
  background: #409eff;
  color: white;
}

.btn-primary:hover {
  background: #66b1ff;
}

.btn-secondary {
  background: #f0f2f5;
  color: #606266;
  border: 1px solid #dcdfe6;
}

.btn-secondary:hover {
  background: #e4e7ed;
}

.btn-sm {
  padding: 6px 12px;
}

/* IP版本切换 */
.ip-version-toggle {
  display: flex;
  gap: 2px;
  background: #f0f2f5;
  border-radius: 4px;
  padding: 2px;
}

.version-btn {
  padding: 5px 16px;
  border: none;
  background: transparent;
  border-radius: 3px;
  font-size: 13px;
  color: #606266;
  cursor: pointer;
  transition: all 0.3s;
  font-weight: 500;
}

.version-btn.active {
  background: #f56c6c;
  color: white;
}

/* 表格容器 */
.table-container {
  background: white;
  border-radius: 4px;
  overflow-x: auto;
  box-shadow: 0 1px 4px rgba(0,0,0,0.08);
}

.table-container-wide {
  max-width: 100%;
  overflow-x: auto;
}

.data-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
  min-width: 1400px;
}

.data-table-diff {
  min-width: 2200px;
}

.data-table thead th {
  background: #f5f7fa;
  color: #303133;
  font-weight: 600;
  padding: 12px 8px;
  text-align: left;
  border-bottom: 2px solid #ebeef5;
  position: sticky;
  top: 0;
  z-index: 10;
  white-space: nowrap;
}

.data-table tbody td {
  padding: 10px 8px;
  border-bottom: 1px solid #f0f0f0;
  color: #606266;
  vertical-align: middle;
}

.row-even {
  background-color: #fafafa;
}

.sort-icon {
  color: #c0c4cc;
  font-size: 11px;
  margin-left: 4px;
}

.link-text {
  color: #409eff;
  text-decoration: none;
  font-weight: 500;
}

.link-text:hover {
  text-decoration: underline;
  color: #66b1ff;
}

.text-muted {
  color: #909399;
}

.text-center {
  text-align: center;
}

.text-right {
  text-align: right;
}

.text-link {
  color: #409eff;
  cursor: pointer;
}

.text-link:hover {
  color: #66b1ff;
}

.location-tag {
  display: inline-block;
  padding: 2px 8px;
  background: #fef0f0;
  color: #f56c6c;
  border-radius: 3px;
  font-size: 12px;
  font-weight: 500;
}

.location-bgp {
  background: #fdf6ec;
  color: #e6a23c;
}

.diff-value.positive {
  color: #67c23a;
  font-weight: 600;
}

.diff-value.negative {
  color: #f56c6c;
  font-weight: 600;
}

/* 分页栏 */
.pagination-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 16px;
  background: white;
  border-radius: 4px;
  margin-top: 12px;
  box-shadow: 0 1px 4px rgba(0,0,0,0.08);
}

.pagination-info {
  font-size: 13px;
  color: #606266;
}

.pagination-controls {
  display: flex;
  align-items: center;
  gap: 4px;
}

.page-btn {
  min-width: 32px;
  height: 32px;
  padding: 0 8px;
  border: 1px solid #dcdfe6;
  background: white;
  border-radius: 4px;
  font-size: 13px;
  color: #606266;
  cursor: pointer;
  transition: all 0.3s;
}

.page-btn:hover:not(:disabled) {
  color: #409eff;
  border-color: #409eff;
}

.page-btn:disabled {
  color: #c0c4cc;
  cursor: not-allowed;
  background: #fafafa;
}

.page-btn.active {
  background: #409eff;
  color: white;
  border-color: #409eff;
}

.page-jump {
  font-size: 13px;
  color: #606266;
  margin: 0 4px;
}

.page-input {
  width: 48px;
  height: 32px;
  padding: 0 6px;
  border: 1px solid #dcdfe6;
  border-radius: 4px;
  font-size: 13px;
  text-align: center;
  outline: none;
}

.page-size-select {
  height: 32px;
  padding: 0 8px;
  border: 1px solid #dcdfe6;
  border-radius: 4px;
  font-size: 13px;
  margin-left: 8px;
  outline: none;
  background: white;
  cursor: pointer;
}

/* 趋势图表区域 */
.tab-trend {
  background: white;
  border-radius: 4px;
  padding: 16px;
  box-shadow: 0 1px 4px rgba(0,0,0,0.08);
}

.chart-section {
  margin-bottom: 32px;
}

.section-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
  margin: 0 0 16px 0;
  padding-left: 10px;
  border-left: 3px solid #409eff;
}

.chart-box-large {
  height: 320px;
  width: 100%;
  border: 1px solid #ebeef5;
  border-radius: 4px;
  padding: 16px;
  box-sizing: border-box;
  background: white;
}

.chart-box-huge {
  height: 400px;
  width: 100%;
  border: 1px solid #ebeef5;
  border-radius: 4px;
  padding: 16px;
  box-sizing: border-box;
  background: white;
}
</style>