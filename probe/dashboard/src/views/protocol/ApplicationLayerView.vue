<template>
  <div class="page">
    <!-- ── L7 KPI 卡片 ──────────────────────────────────── -->
    <el-row :gutter="14" class="kpi-row">
      <el-col :xs="12" :sm="8" :md="3">
        <StatCard label="HTTP 请求" :value="formatNumber(stats?.http_parsed ?? 0)"
                  sub="深度解析" :icon="ChromeFilled" tone="#3b82f6" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="3">
        <StatCard label="DNS 查询" :value="formatNumber(stats?.dns_parsed ?? 0)"
                  sub="深度解析" :icon="Search" tone="#22c55e" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="3">
        <StatCard label="TLS 握手" :value="formatNumber(stats?.tls_parsed ?? 0)"
                  sub="JA3 / SNI" :icon="Lock" tone="#f59e0b" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="3">
        <StatCard label="SSH 会话" :value="formatNumber(sshRows.length)"
                  sub="端口 22" :icon="Monitor" tone="#8b5cf6" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="3">
        <StatCard label="nDPI 已识别" :value="formatNumber(stats?.ndpi_classified ?? 0)"
                  sub="应用协议分类" :icon="Promotion" tone="#ec4899" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="3">
        <StatCard label="活跃协议" :value="formatNumber(activeAppCount)"
                  :sub="'Top: ' + topAppName" :icon="DataLine" tone="#64748b" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="3">
        <StatCard label="总流数" :value="formatNumber(allFlows.length)"
                  sub="最近采集" :icon="Connection" tone="#06b6d4" />
      </el-col>
      <el-col :xs="12" :sm="8" :md="3">
        <StatCard label="独立源 IP" :value="formatNumber(uniqueSrcIps)"
                  sub="应用层去重" :icon="Connection" tone="#10b981" />
      </el-col>
    </el-row>

    <!-- ── 应用协议 Tabs ──────────────────────────────────── -->
    <el-tabs v-model="activeTab" class="app-tabs" @tab-change="onTabChange">
      <!-- ═══════ 总览 ═══════ -->
      <el-tab-pane name="overview">
        <el-row :gutter="14" class="body-row">
          <el-col :xs="24" :md="12">
            <el-card shadow="never" class="chart-card">
              <template #header>
                <div class="section-header">
                  <el-icon><PieChart /></el-icon>
                  <span>应用协议分布</span>
                  <span class="muted small">Top {{ appPieData.length }}</span>
                </div>
              </template>
              <div ref="pieEl" class="chart-canvas"></div>
            </el-card>
          </el-col>
          <el-col :xs="24" :md="12">
            <el-card shadow="never" class="chart-card">
              <template #header>
                <div class="section-header">
                  <el-icon><Histogram /></el-icon>
                  <span>Top 应用协议流量排行</span>
                </div>
              </template>
              <div ref="barEl" class="chart-canvas"></div>
            </el-card>
          </el-col>
        </el-row>
        <!-- 总览：应用协议汇总卡片 -->
        <el-card shadow="never" style="margin-top: 14px;">
          <template #header>
            <div class="section-header">
              <el-button size="small" :icon="Refresh" style="margin-left: auto" @click="preloadOverview">刷新</el-button>
            </div>
          </template>
          <el-row :gutter="14">
            <!-- DNS -->
            <el-col :xs="24" :sm="12" :md="6" class="proto-col">
              <div class="proto-card proto-card-dns" @click="goTab('dns')">
                <div class="proto-card-head">
                  <el-icon class="proto-ico"><Search /></el-icon>
                  <span class="proto-card-title">DNS</span>
                  <el-tag size="small" type="success" disable-transitions>{{ formatNumber(stats?.dns_parsed ?? 0) }} 解析</el-tag>
                </div>
                <div class="proto-card-body">
                  <div class="proto-metric"><span class="pm-label">独立域名</span><span class="pm-value">{{ dnsStatsComputed.uniqueDomains }}</span></div>
                  <div class="proto-metric"><span class="pm-label">平均延迟</span><span class="pm-value">{{ dnsStatsComputed.avgLatency }}</span></div>
                  <div class="proto-metric"><span class="pm-label">NXDOMAIN</span><span class="pm-value" :class="{ 'text-warn': dnsStatsComputed.nxdomain > 0 }">{{ dnsStatsComputed.nxdomain }}</span></div>
                  <div class="proto-metric"><span class="pm-label">超时</span><span class="pm-value" :class="{ 'text-warn': dnsStatsComputed.timeouts > 0 }">{{ dnsStatsComputed.timeouts }}</span></div>
                </div>
              </div>
            </el-col>
            <!-- HTTP -->
            <el-col :xs="24" :sm="12" :md="6" class="proto-col">
              <div class="proto-card proto-card-http" @click="goTab('http')">
                <div class="proto-card-head">
                  <el-icon class="proto-ico"><ChromeFilled /></el-icon>
                  <span class="proto-card-title">HTTP</span>
                  <el-tag size="small" type="primary" disable-transitions>{{ formatNumber(stats?.http_parsed ?? 0) }} 请求</el-tag>
                </div>
                <div class="proto-card-body">
                  <div class="proto-metric"><span class="pm-label">独立 Host</span><span class="pm-value">{{ httpStatsComputed.uniqueHosts }}</span></div>
                  <div class="proto-metric"><span class="pm-label">平均延迟</span><span class="pm-value">{{ httpStatsComputed.avgLatency }}</span></div>
                  <div class="proto-metric"><span class="pm-label">4xx/5xx 错误</span><span class="pm-value" :class="{ 'text-warn': httpStatsComputed.errors > 0 }">{{ httpStatsComputed.errors }}</span></div>
                  <div class="proto-metric"><span class="pm-label">最活跃 Host</span><span class="pm-value mono xs">{{ httpStatsComputed.topHost }}</span></div>
                </div>
              </div>
            </el-col>
            <!-- TLS -->
            <el-col :xs="24" :sm="12" :md="6" class="proto-col">
              <div class="proto-card proto-card-tls" @click="goTab('tls')">
                <div class="proto-card-head">
                  <el-icon class="proto-ico"><Lock /></el-icon>
                  <span class="proto-card-title">HTTPS/TLS</span>
                  <el-tag size="small" type="warning" disable-transitions>{{ formatNumber(stats?.tls_parsed ?? 0) }} 握手</el-tag>
                </div>
                <div class="proto-card-body">
                  <div class="proto-metric"><span class="pm-label">独立 SNI</span><span class="pm-value">{{ tlsStatsComputed.uniqueSni }}</span></div>
                  <div class="proto-metric"><span class="pm-label">独立 JA3</span><span class="pm-value">{{ tlsStatsComputed.uniqueJa3 }}</span></div>
                  <div class="proto-metric"><span class="pm-label">含证书</span><span class="pm-value">{{ tlsStatsComputed.withCert }}</span></div>
                  <div class="proto-metric"><span class="pm-label">最活跃 SNI</span><span class="pm-value mono xs">{{ tlsStatsComputed.topSni }}</span></div>
                </div>
              </div>
            </el-col>
            <!-- SSH -->
            <el-col :xs="24" :sm="12" :md="6" class="proto-col">
              <div class="proto-card proto-card-ssh" @click="goTab('ssh')">
                <div class="proto-card-head">
                  <el-icon class="proto-ico"><Monitor /></el-icon>
                  <span class="proto-card-title">SSH</span>
                  <el-tag size="small" type="info" disable-transitions>{{ formatNumber(sshStatsComputed.uniqueSrc) }} 源 IP</el-tag>
                </div>
                <div class="proto-card-body">
                  <div class="proto-metric"><span class="pm-label">会话数</span><span class="pm-value">{{ formatNumber(sshRows.length) }}</span></div>
                  <div class="proto-metric"><span class="pm-label">入站</span><span class="pm-value">{{ sshStatsComputed.inbound }}</span></div>
                  <div class="proto-metric"><span class="pm-label">总字节</span><span class="pm-value">{{ formatBytes(sshStatsComputed.totalBytes) }}</span></div>
                  <div class="proto-metric"><span class="pm-label">总包数</span><span class="pm-value">{{ formatNumber(sshStatsComputed.totalPkts) }}</span></div>
                </div>
              </div>
            </el-col>
            <!-- 其他协议（基于 PROTO_TABS 定义，始终展示） -->
            <el-col v-for="p in protoOverviewCards" :key="p.key" :xs="24" :sm="12" :md="6" class="proto-col">
              <div class="proto-card proto-card-other" :class="{ 'proto-card-empty': p.flows === 0 }" @click="goTab(p.key)">
                <div class="proto-card-head">
                  <el-icon class="proto-ico"><component :is="p.icon" /></el-icon>
                  <span class="proto-card-title">{{ p.name }}</span>
                  <el-tag size="small" :type="p.flows > 0 ? 'info' : 'info'" disable-transitions>{{ formatNumber(p.flows) }} 流</el-tag>
                </div>
                <div class="proto-card-body">
                  <div class="proto-metric"><span class="pm-label">源 IP 数</span><span class="pm-value">{{ formatNumber(p.srcIps) }}</span></div>
                  <div class="proto-metric"><span class="pm-label">目的 IP 数</span><span class="pm-value">{{ formatNumber(p.dstIps) }}</span></div>
                  <div class="proto-metric"><span class="pm-label">总字节</span><span class="pm-value">{{ formatBytes(p.bytes) }}</span></div>
                  <div class="proto-metric"><span class="pm-label">总包数</span><span class="pm-value">{{ formatNumber(p.packets) }}</span></div>
                </div>
              </div>
            </el-col>
          </el-row>
        </el-card>
      </el-tab-pane>

      <!-- ═══════ DNS ═══════ -->
      <el-tab-pane name="dns">
        <template #label><span></span></template>
        <el-row :gutter="12" class="cat-stats-row">
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatNumber(dnsRows.length) }}</div><div class="cat-stat-label">事务数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ dnsStatsComputed.uniqueDomains }}</div><div class="cat-stat-label">独立域名</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ dnsStatsComputed.avgLatency }}</div><div class="cat-stat-label">平均延迟</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ dnsStatsComputed.timeouts }}</div><div class="cat-stat-label">超时数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ dnsStatsComputed.nxdomain }}</div><div class="cat-stat-label">NXDOMAIN</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ dnsStatsComputed.servers }}</div><div class="cat-stat-label">DNS 服务器</div></div></el-col>
        </el-row>
        <div class="tab-toolbar">
          <el-radio-group v-model="dnsMode" size="small" @change="reloadDns">
            <el-radio-button value="live">实时</el-radio-button>
            <el-radio-button value="history" :disabled="chDisabled">历史</el-radio-button>
          </el-radio-group>
          <el-date-picker v-if="dnsMode === 'history'" v-model="dnsRange" type="datetimerange" size="small"
            range-separator="至" start-placeholder="开始" end-placeholder="结束" :shortcuts="rangeShortcuts"
            value-format="YYYY-MM-DDTHH:mm:ss.SSSZ" @change="reloadDns" style="width: 360px" />
          <el-input v-model="dnsSearch" placeholder="搜索域名 / IP…" clearable :prefix-icon="Search" size="small" style="width: 200px" />
          <el-button size="small" :icon="Refresh" @click="reloadDns">刷新</el-button>
        </div>
        <el-table :data="dnsTableRows" v-loading="dnsLoading" size="small" stripe :max-height="520"
                  @row-click="openDnsDetail"
                  :default-sort="{ prop: 'query_ts', order: 'descending' }" empty-text="暂无 DNS 事务数据">
          <el-table-column prop="query_ts" label="查询时间" width="170" sortable>
            <template #default="{ row }"><span class="mono xs">{{ formatTime(row.query_ts) }}</span></template>
          </el-table-column>
          <el-table-column label="响应时间" width="170">
            <template #default="{ row }"><span v-if="row.response_ts" class="mono xs">{{ formatTime(row.response_ts) }}</span><span v-else-if="row.timeout" class="muted small">超时</span><span v-else class="muted small">—</span></template>
          </el-table-column>
          <el-table-column label="客户端 IP" min-width="130">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.client_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="客户端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.client_port ?? '—' }}</span></template>
          </el-table-column>
          <el-table-column label="服务端 IP" min-width="130">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.server_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="服务端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.server_port ?? '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="domain" label="查询域名" min-width="200">
            <template #default="{ row }"><span class="mono xs host-cell">{{ row.domain }}</span></template>
          </el-table-column>
          <el-table-column prop="query_type" label="类型" width="65" align="center">
            <template #default="{ row }"><el-tag size="small" disable-transitions>{{ row.query_type }}</el-tag></template>
          </el-table-column>
          <el-table-column label="响应码" width="90" align="center">
            <template #default="{ row }">
              <el-tag v-if="row.rcode_text" size="small"
                :type="row.rcode_text === 'NOERROR' ? 'success' : row.rcode_text === 'NXDOMAIN' ? 'danger' : 'warning'"
                disable-transitions>{{ row.rcode_text }}</el-tag>
              <span v-else-if="row.timeout" class="muted small">超时</span>
              <span v-else class="muted small">—</span>
            </template>
          </el-table-column>
          <el-table-column label="响应 IP" min-width="150">
            <template #default="{ row }">
              <span v-if="row.response_ips?.length" class="mono xs">{{ row.response_ips.join(', ') }}</span>
              <span v-else class="muted small">—</span>
            </template>
          </el-table-column>
          <el-table-column prop="latency_ms" label="延迟" width="85" align="right" sortable>
            <template #default="{ row }">
              <span v-if="row.latency_ms != null" :class="row.latency_ms > 200 ? 'text-warn' : ''">{{ row.latency_ms.toFixed(1) }} ms</span>
              <span v-else class="muted small">—</span>
            </template>
          </el-table-column>
          <el-table-column label="方向" width="60" align="center">
            <template #default="{ row }"><span :class="'dir dir-' + (row.direction || 'unknown')">{{ dirLabel(row.direction) }}</span></template>
          </el-table-column>
        </el-table>
        <div v-if="dnsMode === 'history'" class="pager">
          <el-pagination size="small" layout="total, sizes, prev, pager, next, jumper"
            :total="dnsTotalH" :page-sizes="[50, 100, 200]" :page-size="dnsPageSize" :current-page="dnsPage"
            @size-change="s => { dnsPageSize = s; dnsPage = 1; reloadDns() }"
            @current-change="p => { dnsPage = p; reloadDns() }" />
        </div>
      </el-tab-pane>

      <!-- ═══════ HTTP ═══════ -->
      <el-tab-pane name="http">
        <template #label><span></span></template>
        <el-row :gutter="12" class="cat-stats-row">
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatNumber(httpRows.length) }}</div><div class="cat-stat-label">事务数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ httpStatsComputed.uniqueHosts }}</div><div class="cat-stat-label">独立 Host</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ httpStatsComputed.avgLatency }}</div><div class="cat-stat-label">平均延迟</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ httpStatsComputed.errors }}</div><div class="cat-stat-label">4xx/5xx 错误</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ httpStatsComputed.methods }}</div><div class="cat-stat-label">请求方法</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ httpStatsComputed.topHost || '—' }}</div><div class="cat-stat-label">最活跃 Host</div></div></el-col>
        </el-row>
        <div class="tab-toolbar">
          <el-radio-group v-model="httpMode" size="small" @change="reloadHttp">
            <el-radio-button value="live">实时</el-radio-button>
            <el-radio-button value="history" :disabled="chDisabled">历史</el-radio-button>
          </el-radio-group>
          <el-date-picker v-if="httpMode === 'history'" v-model="httpRange" type="datetimerange" size="small"
            range-separator="至" start-placeholder="开始" end-placeholder="结束" :shortcuts="rangeShortcuts"
            value-format="YYYY-MM-DDTHH:mm:ss.SSSZ" @change="reloadHttp" style="width: 360px" />
          <el-input v-model="httpSearch" placeholder="搜索 Host / Path / UA…" clearable :prefix-icon="Search" size="small" style="width: 200px" />
          <el-button size="small" :icon="Refresh" @click="reloadHttp">刷新</el-button>
        </div>
        <el-table :data="httpTableRows" v-loading="httpLoading" size="small" stripe :max-height="520"
                  @row-click="openHttpDetail"
                  :default-sort="{ prop: 'request_ts', order: 'descending' }" empty-text="暂无 HTTP 事务数据">
          <el-table-column prop="request_ts" label="请求时间" width="170" sortable>
            <template #default="{ row }"><span class="mono xs">{{ formatTime(row.request_ts) }}</span></template>
          </el-table-column>
          <el-table-column label="响应时间" width="170">
            <template #default="{ row }"><span v-if="row.response_ts" class="mono xs">{{ formatTime(row.response_ts) }}</span><span v-else-if="row.timeout" class="muted small">超时</span><span v-else class="muted small">—</span></template>
          </el-table-column>
          <el-table-column label="客户端 IP" min-width="120">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.client_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="客户端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.client_port ?? '—' }}</span></template>
          </el-table-column>
          <el-table-column label="服务端 IP" min-width="120">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.server_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="服务端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.server_port ?? '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="method" label="方法" width="70" align="center">
            <template #default="{ row }">
              <el-tag size="small" :type="row.method === 'GET' ? '' : row.method === 'POST' ? 'warning' : 'info'" disable-transitions>{{ row.method }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="host" label="Host" min-width="150">
            <template #default="{ row }"><span class="mono xs host-cell">{{ row.host || '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="path" label="Path" min-width="200">
            <template #default="{ row }"><span class="mono xs host-cell" :title="row.path">{{ ellipsis(row.path, 60) || '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="status_code" label="状态码" width="75" align="center" sortable>
            <template #default="{ row }">
              <el-tag v-if="row.status_code" size="small"
                :type="row.status_code < 300 ? 'success' : row.status_code < 400 ? 'info' : row.status_code < 500 ? 'warning' : 'danger'"
                disable-transitions>{{ row.status_code }}</el-tag>
              <span v-else class="muted small">—</span>
            </template>
          </el-table-column>
          <el-table-column prop="response_content_type" label="Content-Type" width="140">
            <template #default="{ row }"><span class="mono xs">{{ row.response_content_type || '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="latency_ms" label="延迟" width="85" align="right" sortable>
            <template #default="{ row }">
              <span v-if="row.latency_ms != null" :class="row.latency_ms > 500 ? 'text-warn' : ''">{{ row.latency_ms.toFixed(1) }} ms</span>
              <span v-else class="muted small">—</span>
            </template>
          </el-table-column>
          <el-table-column label="User-Agent" min-width="160">
            <template #default="{ row }"><span class="mono xs" :title="row.user_agent">{{ ellipsis(row.user_agent, 30) || '—' }}</span></template>
          </el-table-column>
          <el-table-column label="方向" width="60" align="center">
            <template #default="{ row }"><span :class="'dir dir-' + (row.direction || 'unknown')">{{ dirLabel(row.direction) }}</span></template>
          </el-table-column>
        </el-table>
        <div v-if="httpMode === 'history'" class="pager">
          <el-pagination size="small" layout="total, sizes, prev, pager, next, jumper"
            :total="httpTotalH" :page-sizes="[50, 100, 200]" :page-size="httpPageSize" :current-page="httpPage"
            @size-change="s => { httpPageSize = s; httpPage = 1; reloadHttp() }"
            @current-change="p => { httpPage = p; reloadHttp() }" />
        </div>
      </el-tab-pane>

      <!-- ═══════ TLS ═══════ -->
      <el-tab-pane name="tls">
        <template #label><span></span></template>
        <el-row :gutter="12" class="cat-stats-row">
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatNumber(tlsRows.length) }}</div><div class="cat-stat-label">会话数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ tlsStatsComputed.uniqueSni }}</div><div class="cat-stat-label">独立 SNI</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ tlsStatsComputed.uniqueJa3 }}</div><div class="cat-stat-label">独立 JA3</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ tlsStatsComputed.withCert }}</div><div class="cat-stat-label">含证书</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatBytes(tlsStatsComputed.totalBytes) }}</div><div class="cat-stat-label">总载荷</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ tlsStatsComputed.topSni || '—' }}</div><div class="cat-stat-label">最活跃 SNI</div></div></el-col>
        </el-row>
        <div class="tab-toolbar">
          <el-radio-group v-model="tlsMode" size="small" @change="reloadTls">
            <el-radio-button value="live">实时</el-radio-button>
            <el-radio-button value="history" :disabled="chDisabled">历史</el-radio-button>
          </el-radio-group>
          <el-date-picker v-if="tlsMode === 'history'" v-model="tlsRange" type="datetimerange" size="small"
            range-separator="至" start-placeholder="开始" end-placeholder="结束" :shortcuts="rangeShortcuts"
            value-format="YYYY-MM-DDTHH:mm:ss.SSSZ" @change="reloadTls" style="width: 360px" />
          <el-input v-model="tlsSearch" placeholder="搜索 SNI / JA3 / IP…" clearable :prefix-icon="Search" size="small" style="width: 200px" />
          <el-button size="small" :icon="Refresh" @click="reloadTls">刷新</el-button>
        </div>
        <el-table :data="tlsTableRows" v-loading="tlsLoading" size="small" stripe :max-height="520"
                  @row-click="openTlsDetail"
                  :default-sort="{ prop: 'timestamp', order: 'descending' }" empty-text="暂无 TLS 会话数据">
          <el-table-column prop="timestamp" label="时间" width="170" sortable>
            <template #default="{ row }"><span class="mono xs">{{ formatTime(row.timestamp) }}</span></template>
          </el-table-column>
          <el-table-column label="客户端 IP" min-width="130">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.five_tuple.src_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="客户端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.five_tuple.src_port }}</span></template>
          </el-table-column>
          <el-table-column label="服务端 IP" min-width="130">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.five_tuple.dst_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="服务端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.five_tuple.dst_port }}</span></template>
          </el-table-column>
          <el-table-column prop="sni" label="SNI" min-width="200">
            <template #default="{ row }"><span class="mono xs host-cell">{{ row.sni || row.domain || '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="ja3" label="JA3 指纹" min-width="200">
            <template #default="{ row }">
              <span v-if="row.ja3" class="mono xs" :title="row.ja3">{{ ellipsis(row.ja3, 32) }}</span>
              <span v-else class="muted small">—</span>
            </template>
          </el-table-column>
          <el-table-column label="证书 SHA1" min-width="180">
            <template #default="{ row }">
              <span v-if="row.cert_sha1" class="mono xs" :title="row.cert_sha1">{{ ellipsis(row.cert_sha1, 20) }}</span>
              <span v-else class="muted small">—</span>
            </template>
          </el-table-column>
          <el-table-column prop="payload_size" label="载荷" width="80" align="right" sortable>
            <template #default="{ row }">{{ formatBytes(row.payload_size) }}</template>
          </el-table-column>
          <el-table-column label="方向" width="60" align="center">
            <template #default="{ row }"><span :class="'dir dir-' + (row.direction || 'unknown')">{{ dirLabel(row.direction) }}</span></template>
          </el-table-column>
        </el-table>
        <div v-if="tlsMode === 'history'" class="pager">
          <el-pagination size="small" layout="total, sizes, prev, pager, next, jumper"
            :total="tlsTotalH" :page-sizes="[50, 100, 200]" :page-size="tlsPageSize" :current-page="tlsPage"
            @size-change="s => { tlsPageSize = s; tlsPage = 1; reloadTls() }"
            @current-change="p => { tlsPage = p; reloadTls() }" />
        </div>
      </el-tab-pane>

      <!-- ═══════ SSH ═══════ -->
      <el-tab-pane name="ssh">
        <template #label><span></span></template>
        <el-row :gutter="12" class="cat-stats-row">
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatNumber(sshRows.length) }}</div><div class="cat-stat-label">会话数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ sshStatsComputed.uniqueSrc }}</div><div class="cat-stat-label">独立源 IP</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ sshStatsComputed.uniqueDst }}</div><div class="cat-stat-label">独立目的 IP</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatBytes(sshStatsComputed.totalBytes) }}</div><div class="cat-stat-label">总字节</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatNumber(sshStatsComputed.totalPkts) }}</div><div class="cat-stat-label">总包数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ sshStatsComputed.inbound }}</div><div class="cat-stat-label">入站会话</div></div></el-col>
        </el-row>
        <div class="tab-toolbar">
          <el-radio-group v-model="sshMode" size="small" @change="reloadSsh">
            <el-radio-button value="live">实时</el-radio-button>
            <el-radio-button value="history" :disabled="chDisabled">历史</el-radio-button>
          </el-radio-group>
          <el-date-picker v-if="sshMode === 'history'" v-model="sshRange" type="datetimerange" size="small"
            range-separator="至" start-placeholder="开始" end-placeholder="结束" :shortcuts="rangeShortcuts"
            value-format="YYYY-MM-DDTHH:mm:ss.SSSZ" @change="reloadSsh" style="width: 360px" />
          <el-input v-model="sshSearch" placeholder="搜索 IP…" clearable :prefix-icon="Search" size="small" style="width: 200px" />
          <el-button size="small" :icon="Refresh" @click="reloadSsh">刷新</el-button>
        </div>
        <el-table :data="sshTableRows" v-loading="sshLoading" size="small" stripe :max-height="520"
                  @row-click="openSshDetail"
                  :default-sort="{ prop: 'timestamp', order: 'descending' }" empty-text="暂无 SSH 会话数据">
          <el-table-column prop="timestamp" label="时间" width="170" sortable>
            <template #default="{ row }"><span class="mono xs">{{ formatTime(row.timestamp) }}</span></template>
          </el-table-column>
          <el-table-column label="客户端 IP" min-width="130">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.five_tuple.src_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="客户端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.five_tuple.src_port }}</span></template>
          </el-table-column>
          <el-table-column label="服务端 IP" min-width="130">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.five_tuple.dst_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="服务端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.five_tuple.dst_port }}</span></template>
          </el-table-column>
          <el-table-column prop="host" label="主机名" min-width="180">
            <template #default="{ row }"><span class="mono xs host-cell">{{ row.host || row.domain || '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="payload_size" label="载荷" width="90" align="right" sortable>
            <template #default="{ row }">{{ formatBytes(row.payload_size) }}</template>
          </el-table-column>
          <el-table-column label="进程" width="110">
            <template #default="{ row }">
              <span v-if="row.process_name" class="mono xs" :title="row.process_exe">{{ row.process_name }}</span>
              <span v-else class="muted small">—</span>
            </template>
          </el-table-column>
          <el-table-column label="方向" width="60" align="center">
            <template #default="{ row }"><span :class="'dir dir-' + (row.direction || 'unknown')">{{ dirLabel(row.direction) }}</span></template>
          </el-table-column>
        </el-table>
      </el-tab-pane>

      <!-- ═══════ 端口级协议 Tab（通用模板）═══════ -->
      <el-tab-pane v-for="p in PROTO_TABS" :key="p.key" :name="p.key">
        <template #label><span></span></template>
        <!-- 统计 -->
        <el-row :gutter="12" class="cat-stats-row">
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatNumber(protoStat(p).flows) }}</div><div class="cat-stat-label">流数量</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatBytes(protoStat(p).bytes) }}</div><div class="cat-stat-label">总字节</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ formatNumber(protoStat(p).packets) }}</div><div class="cat-stat-label">总包数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ protoStat(p).srcIps }}</div><div class="cat-stat-label">源 IP 数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value">{{ protoStat(p).dstIps }}</div><div class="cat-stat-label">目的 IP 数</div></div></el-col>
          <el-col :xs="12" :sm="6" :md="4"><div class="cat-stat-card"><div class="cat-stat-value mono xs">{{ p.ports.join(', ') }}</div><div class="cat-stat-label">端口</div></div></el-col>
        </el-row>
        <div class="tab-toolbar">
          <el-input v-model="protoSearch" placeholder="搜索 IP / 主机名…" clearable :prefix-icon="Search" size="small" style="width: 220px" />
          <el-button size="small" :icon="Refresh" @click="loadAllFlows">刷新</el-button>
        </div>
        <el-table :data="protoTableRows(p)" v-loading="allFlowsLoading" size="small" stripe :max-height="480"
                  @row-click="openProtoDetail"
                  :default-sort="{ prop: 'timestamp', order: 'descending' }" :empty-text="'暂无 ' + p.label + ' 流量'">
          <el-table-column prop="timestamp" label="时间" width="170" sortable>
            <template #default="{ row }"><span class="mono xs">{{ formatTime(row.timestamp) }}</span></template>
          </el-table-column>
          <el-table-column label="协议" width="90" align="center">
            <template #default="{ row }"><el-tag size="small" type="success" disable-transitions>{{ row.app_proto || row.master_proto || '—' }}</el-tag></template>
          </el-table-column>
          <el-table-column label="客户端 IP" min-width="130">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.five_tuple.src_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="客户端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.five_tuple.src_port }}</span></template>
          </el-table-column>
          <el-table-column label="服务端 IP" min-width="130">
            <template #default="{ row }"><span class="mono xs">{{ prettyIP(row.five_tuple.dst_ip) }}</span></template>
          </el-table-column>
          <el-table-column label="服务端端口" width="90" align="center">
            <template #default="{ row }"><span class="mono xs">{{ row.five_tuple.dst_port }}</span></template>
          </el-table-column>
          <el-table-column label="主机名" min-width="160">
            <template #default="{ row }"><span class="mono xs host-cell">{{ ellipsis(row.host, 36) || '—' }}</span></template>
          </el-table-column>
          <el-table-column prop="bytes_count" label="字节" width="85" align="right" sortable>
            <template #default="{ row }">{{ formatBytes(row.bytes_count) }}</template>
          </el-table-column>
          <el-table-column prop="duration_ms" label="时长" width="80" align="right" sortable>
            <template #default="{ row }">{{ formatDurationMs(row.duration_ms) }}</template>
          </el-table-column>
          <el-table-column label="方向" width="60" align="center">
            <template #default="{ row }"><span :class="'dir dir-' + (row.direction || 'unknown')">{{ dirLabel(row.direction) }}</span></template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
    </el-tabs>

    <!-- ── 事务详情对话框 ── -->
    <el-dialog v-model="detailVisible" :title="detailTitle" width="640px" destroy-on-close>
      <el-descriptions :column="2" border size="small">
        <template v-for="item in detailItems" :key="item.label">
          <el-descriptions-item :label="item.label" :span="item.span || 1">
            <span v-if="item.mono" class="mono xs">{{ item.value }}</span>
            <el-tag v-else-if="item.tag" size="small" :type="item.tagType || ''" disable-transitions>{{ item.value }}</el-tag>
            <span v-else :class="item.class || ''">{{ item.value }}</span>
          </el-descriptions-item>
        </template>
      </el-descriptions>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import * as echarts from 'echarts/core'
import { PieChart as PieChartComponent, BarChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import {
  ChromeFilled, Connection, DataLine, Headset, Histogram,
  Lock, Monitor, PieChart, Promotion, Refresh, Search, VideoCamera,
} from '@element-plus/icons-vue'

import StatCard from '@/components/StatCard.vue'
import { useProbeStore } from '@/stores/probe'
import { api } from '@/api/client'
import type { DNSTransaction, Flow, HistoryQuery, HTTPTransaction, Session } from '@/api/types'
import { ellipsis, formatBytes, formatDurationMs, formatNumber, formatTime, prettyIP } from '@/utils/format'

echarts.use([PieChartComponent, BarChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])

const route = useRoute()
const store = useProbeStore()
const stats = computed(() => store.stats)
const chDisabled = ref(false)

// ── 通用 ──
type Mode = 'live' | 'history'
const rangeShortcuts = [
  { text: '最近 1 小时', value: () => rangeFromMin(60) },
  { text: '最近 24 小时', value: () => rangeFromMin(60 * 24) },
  { text: '最近 7 天', value: () => rangeFromMin(60 * 24 * 7) },
]
function rangeFromMin(min: number): [Date, Date] {
  const end = new Date()
  return [new Date(end.getTime() - min * 60 * 1000), end]
}
function dirLabel(dir?: string): string {
  if (dir === 'inbound') return '↓ 入'
  if (dir === 'outbound') return '↑ 出'
  if (dir === 'internal') return '↔ 内'
  return '?'
}
function l4TagType(proto: string): string {
  if (proto === 'TCP') return 'primary'
  if (proto === 'UDP') return 'success'
  if (proto === 'ICMP') return 'warning'
  return 'info'
}

// ── Tab 管理 ──
const resolveTab = () => (route.meta.tab as string) || (route.query.tab as string) || 'overview'
const activeTab = ref(resolveTab())

// Watch for route changes (same component, different route via sidebar navigation)
watch(() => [route.meta.tab, route.query.tab, route.path], () => {
  const t = resolveTab()
  if (t !== activeTab.value) {
    activeTab.value = t
    nextTick(() => onTabChange())
  }
})

function onTabChange() {
  if (activeTab.value === 'overview') { nextTick(() => { rebuildPie(); rebuildBar() }) }
  if (activeTab.value === 'dns' && dnsRows.value.length === 0) reloadDns()
  if (activeTab.value === 'http' && httpRows.value.length === 0) reloadHttp()
  if (activeTab.value === 'tls' && tlsRows.value.length === 0) reloadTls()
  if (activeTab.value === 'ssh' && sshRows.value.length === 0) reloadSsh()
  // 端口级协议 Tab
  const protoKeys = PROTO_TABS.map(p => p.key)
  if (protoKeys.includes(activeTab.value)) {
    protoSearch.value = ''
    if (allFlows.value.length === 0) void loadAllFlows()
  }
}

function goTab(tab: string) {
  activeTab.value = tab
  onTabChange()
}

async function preloadOverview() {
  void loadAllFlows()
  if (dnsRows.value.length === 0) void reloadDns()
  if (httpRows.value.length === 0) void reloadHttp()
  if (tlsRows.value.length === 0) void reloadTls()
  if (sshRows.value.length === 0) void reloadSsh()
}

// ── 总览：nDPI 统计 ──
const appPieData = computed(() => {
  const rows = store.ndpi?.protocols ?? []
  const totals = new Map<string, number>()
  for (const r of rows) {
    const name = r.app_name || r.master_name
    if (name) totals.set(name, (totals.get(name) ?? 0) + r.count)
  }
  return [...totals.entries()]
    .sort((a, b) => b[1] - a[1])
    .slice(0, 15)
    .map(([name, value]) => ({ name, value }))
})

// ── 总览：其他协议卡片（基于 PROTO_TABS 定义，始终展示）──
const protoOverviewCards = computed(() => {
  return PROTO_TABS.map(p => {
    const flows = protoFlows(p)
    let bytes = 0, packets = 0, inbound = 0
    const srcIps = new Set<string>(), dstIps = new Set<string>()
    for (const f of flows) {
      bytes += f.bytes_count ?? 0
      packets += f.packet_count ?? 0
      srcIps.add(f.five_tuple.src_ip)
      dstIps.add(f.five_tuple.dst_ip)
      if (f.direction === 'inbound') inbound++
    }
    return {
      key: p.key,
      name: p.label,
      icon: p.icon,
      flows: flows.length,
      bytes,
      packets,
      srcIps: srcIps.size,
      dstIps: dstIps.size,
      inbound,
    }
  })
})
const appBarData = computed(() => {
  const rows = store.ndpi?.protocols ?? []
  const totals = new Map<string, number>()
  for (const r of rows) {
    const name = r.app_name || r.master_name
    if (name && r.count > 0) totals.set(name, (totals.get(name) ?? 0) + r.count)
  }
  return [...totals.entries()].sort((a, b) => b[1] - a[1]).slice(0, 15).reverse()
})
const activeAppCount = computed(() => {
  const rows = store.ndpi?.protocols ?? []
  const seen = new Set<string>()
  for (const r of rows) {
    const name = r.app_name || r.master_name
    if (name && r.count > 0) seen.add(name)
  }
  return seen.size
})
const topAppName = computed(() => appPieData.value[0]?.name ?? '—')
const uniqueSrcIps = computed(() => {
  const ips = new Set<string>()
  for (const f of allFlows.value) {
    ips.add(f.five_tuple.src_ip)
  }
  return ips.size
})

// ── DNS 数据 ──
const dnsMode = ref<Mode>('live')
const dnsRange = ref<[string, string] | null>(null)
const dnsSearch = ref('')
const dnsRows = ref<DNSTransaction[]>([])
const dnsLoading = ref(false)
const dnsPage = ref(1)
const dnsPageSize = ref(100)
const dnsTotalH = ref(0)
const dnsTableRows = computed(() => {
  const q = dnsSearch.value.toLowerCase().trim()
  if (!q) return dnsRows.value
  return dnsRows.value.filter(r => [r.domain, r.client_ip, r.server_ip, r.rcode_text, r.query_type].filter(Boolean).join(' ').toLowerCase().includes(q))
})
async function reloadDns() {
  dnsLoading.value = true
  try {
    if (dnsMode.value === 'history') {
      if (!dnsRange.value) { const [s, e] = rangeFromMin(60 * 24); dnsRange.value = [s.toISOString(), e.toISOString()] }
      const params: HistoryQuery = { since: dnsRange.value[0], until: dnsRange.value[1], q: dnsSearch.value.trim() || undefined, limit: dnsPageSize.value, offset: (dnsPage.value - 1) * dnsPageSize.value }
      const env = await api.historyDNSTransactions(params)
      if (env.disabled) { chDisabled.value = true; dnsMode.value = 'live'; reloadDns(); return }
      dnsRows.value = env.items; dnsTotalH.value = env.total
    } else {
      dnsRows.value = await api.recentDNSTransactions(200)
    }
  } catch { dnsRows.value = [] } finally { dnsLoading.value = false }
}
const dnsStatsComputed = computed(() => {
  const rows = dnsRows.value
  const domains = new Set<string>(); const servers = new Set<string>()
  let latSum = 0, latCount = 0, timeouts = 0, nxdomain = 0
  for (const r of rows) {
    if (r.domain) domains.add(r.domain)
    if (r.server_ip) servers.add(r.server_ip)
    if (r.latency_ms != null) { latSum += r.latency_ms; latCount++ }
    if (r.timeout) timeouts++
    if (r.rcode_text === 'NXDOMAIN') nxdomain++
  }
  return {
    uniqueDomains: domains.size,
    servers: servers.size,
    avgLatency: latCount > 0 ? (latSum / latCount).toFixed(1) + ' ms' : '—',
    timeouts,
    nxdomain,
  }
})

// ── HTTP 数据 ──
const httpMode = ref<Mode>('live')
const httpRange = ref<[string, string] | null>(null)
const httpSearch = ref('')
const httpRows = ref<HTTPTransaction[]>([])
const httpLoading = ref(false)
const httpPage = ref(1)
const httpPageSize = ref(100)
const httpTotalH = ref(0)
const httpTableRows = computed(() => {
  const q = httpSearch.value.toLowerCase().trim()
  if (!q) return httpRows.value
  return httpRows.value.filter(r => [r.host, r.path, r.method, r.user_agent, r.client_ip, r.server_ip, r.response_content_type].filter(Boolean).join(' ').toLowerCase().includes(q))
})
async function reloadHttp() {
  httpLoading.value = true
  try {
    if (httpMode.value === 'history') {
      if (!httpRange.value) { const [s, e] = rangeFromMin(60 * 24); httpRange.value = [s.toISOString(), e.toISOString()] }
      const params: HistoryQuery = { since: httpRange.value[0], until: httpRange.value[1], q: httpSearch.value.trim() || undefined, limit: httpPageSize.value, offset: (httpPage.value - 1) * httpPageSize.value }
      const env = await api.historyHTTPTransactions(params)
      if (env.disabled) { chDisabled.value = true; httpMode.value = 'live'; reloadHttp(); return }
      httpRows.value = env.items; httpTotalH.value = env.total
    } else {
      httpRows.value = await api.recentHTTPTransactions(200)
    }
  } catch { httpRows.value = [] } finally { httpLoading.value = false }
}
const httpStatsComputed = computed(() => {
  const rows = httpRows.value
  const hosts = new Map<string, number>(); const methods = new Set<string>()
  let latSum = 0, latCount = 0, errors = 0
  for (const r of rows) {
    if (r.host) hosts.set(r.host, (hosts.get(r.host) ?? 0) + 1)
    if (r.method) methods.add(r.method)
    if (r.latency_ms != null) { latSum += r.latency_ms; latCount++ }
    if (r.status_code && r.status_code >= 400) errors++
  }
  let topHost = '', topCount = 0
  for (const [h, c] of hosts) { if (c > topCount) { topHost = h; topCount = c } }
  return {
    uniqueHosts: hosts.size,
    methods: methods.size,
    avgLatency: latCount > 0 ? (latSum / latCount).toFixed(1) + ' ms' : '—',
    errors,
    topHost: ellipsis(topHost, 20),
  }
})

// ── TLS 数据 ──
const tlsMode = ref<Mode>('live')
const tlsRange = ref<[string, string] | null>(null)
const tlsSearch = ref('')
const tlsRows = ref<Session[]>([])
const tlsLoading = ref(false)
const tlsPage = ref(1)
const tlsPageSize = ref(100)
const tlsTotalH = ref(0)
const tlsTableRows = computed(() => {
  const q = tlsSearch.value.toLowerCase().trim()
  if (!q) return tlsRows.value
  return tlsRows.value.filter(r => [r.sni, r.domain, r.ja3, r.five_tuple.src_ip, r.five_tuple.dst_ip].filter(Boolean).join(' ').toLowerCase().includes(q))
})
async function reloadTls() {
  tlsLoading.value = true
  try {
    if (tlsMode.value === 'history') {
      if (!tlsRange.value) { const [s, e] = rangeFromMin(60 * 24); tlsRange.value = [s.toISOString(), e.toISOString()] }
      const params: HistoryQuery = { since: tlsRange.value[0], until: tlsRange.value[1], q: tlsSearch.value.trim() || undefined, limit: tlsPageSize.value, offset: (tlsPage.value - 1) * tlsPageSize.value }
      const env = await api.historyTLS(params)
      if (env.disabled) { chDisabled.value = true; tlsMode.value = 'live'; reloadTls(); return }
      tlsRows.value = env.items; tlsTotalH.value = env.total
    } else {
      tlsRows.value = await api.recentTLS(200)
    }
  } catch { tlsRows.value = [] } finally { tlsLoading.value = false }
}
const tlsStatsComputed = computed(() => {
  const rows = tlsRows.value
  const snis = new Map<string, number>(); const ja3s = new Set<string>()
  let withCert = 0, totalBytes = 0
  for (const r of rows) {
    const sni = r.sni || r.domain || ''
    if (sni) snis.set(sni, (snis.get(sni) ?? 0) + 1)
    if (r.ja3) ja3s.add(r.ja3)
    if (r.cert_sha1) withCert++
    totalBytes += r.payload_size ?? 0
  }
  let topSni = '', topCount = 0
  for (const [s, c] of snis) { if (c > topCount) { topSni = s; topCount = c } }
  return {
    uniqueSni: snis.size,
    uniqueJa3: ja3s.size,
    withCert,
    totalBytes,
    topSni: ellipsis(topSni, 20),
  }
})

// ── SSH 数据（从 nDPI 流中筛选 session_type=SSH 或 app_proto 含 SSH）──
const sshMode = ref<Mode>('live')
const sshRange = ref<[string, string] | null>(null)
const sshSearch = ref('')
const sshRows = ref<Flow[]>([])
const sshLoading = ref(false)
const sshTableRows = computed(() => {
  const q = sshSearch.value.toLowerCase().trim()
  if (!q) return sshRows.value
  return sshRows.value.filter(r => [r.five_tuple.src_ip, r.five_tuple.dst_ip, r.host].filter(Boolean).join(' ').toLowerCase().includes(q))
})
function isSshFlow(f: Flow): boolean {
  const ap = (f.app_proto || '').toUpperCase()
  const mp = (f.master_proto || '').toUpperCase()
  if (ap.includes('SSH') || mp.includes('SSH')) return true
  if (f.five_tuple.dst_port === 22 || f.five_tuple.src_port === 22) return true
  return false
}

async function reloadSsh() {
  sshLoading.value = true
  try {
    if (sshMode.value === 'history') {
      if (!sshRange.value) { const [s, e] = rangeFromMin(60 * 24); sshRange.value = [s.toISOString(), e.toISOString()] }
      const params: HistoryQuery = { since: sshRange.value[0], until: sshRange.value[1], q: 'SSH', limit: 200 }
      const env = await api.historyFlows(params)
      if (env.disabled) { chDisabled.value = true; sshMode.value = 'live'; reloadSsh(); return }
      sshRows.value = env.items.filter(f => isSshFlow(f))
    } else {
      const flows = await api.recentFlows(500)
      sshRows.value = flows.filter(f => isSshFlow(f))
    }
  } catch { sshRows.value = [] } finally { sshLoading.value = false }
}
const sshStatsComputed = computed(() => {
  const rows = sshRows.value
  const srcIps = new Set<string>(); const dstIps = new Set<string>()
  let totalBytes = 0, totalPkts = 0, inbound = 0
  for (const r of rows) {
    srcIps.add(r.five_tuple.src_ip); dstIps.add(r.five_tuple.dst_ip)
    totalBytes += r.bytes_count ?? 0; totalPkts += r.packet_count ?? 0
    if (r.direction === 'inbound') inbound++
  }
  return { uniqueSrc: srcIps.size, uniqueDst: dstIps.size, totalBytes, totalPkts, inbound }
})

// ── 端口级协议 Tab 定义 ──
interface ProtoTabDef { key: string; label: string; ports: number[]; protos: string[]; icon: any }
const PROTO_TABS: ProtoTabDef[] = [
  { key: 'ftp',        label: 'FTP',        ports: [20, 21],         protos: ['FTP', 'FTP_DATA', 'FTP_CONTROL'], icon: DataLine },
  { key: 'sftp',       label: 'SFTP',       ports: [],               protos: ['SFTP'],            icon: Lock },
  { key: 'tftp',       label: 'TFTP',       ports: [69],             protos: ['TFTP'],            icon: DataLine },
  { key: 'telnet',     label: 'Telnet',     ports: [23],             protos: ['TELNET'],          icon: Monitor },
  { key: 'rdp',        label: 'RDP',        ports: [3389],           protos: ['RDP'],             icon: Monitor },
  { key: 'vnc',        label: 'VNC',        ports: [5900],           protos: ['VNC'],             icon: Monitor },
  { key: 'mysql',      label: 'MySQL',      ports: [3306],           protos: ['MYSQL'],           icon: DataLine },
  { key: 'postgresql',  label: 'PostgreSQL', ports: [5432],           protos: ['POSTGRESQL'],      icon: DataLine },
  { key: 'redis',      label: 'Redis',      ports: [6379],           protos: ['REDIS'],           icon: DataLine },
  { key: 'ldap',       label: 'LDAP',       ports: [389, 636],       protos: ['LDAP', 'LDAPS'],   icon: Connection },
  { key: 'radius',     label: 'RADIUS',     ports: [1812, 1813],     protos: ['RADIUS'],          icon: Connection },
  { key: 'kerberos',   label: 'Kerberos',   ports: [88],             protos: ['KERBEROS'],        icon: Lock },
  { key: 'smtp',       label: 'SMTP',       ports: [25, 465, 587],   protos: ['SMTP', 'SMTPS'],   icon: Connection },
  { key: 'imap',       label: 'IMAP',       ports: [143, 993],       protos: ['IMAP', 'IMAPS'],   icon: Connection },
  { key: 'pop3',       label: 'POP3',       ports: [110, 995],       protos: ['POP3', 'POP3S'],   icon: Connection },
  { key: 'mongodb',    label: 'MongoDB',    ports: [27017],          protos: ['MONGODB'],         icon: DataLine },
  { key: 'mssql',      label: 'MSSQL',      ports: [1433],           protos: ['MSSQL', 'TDS'],    icon: DataLine },
  { key: 'mqtt',       label: 'MQTT',       ports: [1883, 8883],     protos: ['MQTT'],            icon: Connection },
  { key: 'amqp',       label: 'AMQP',       ports: [5672],           protos: ['AMQP'],            icon: Connection },
  { key: 'rtsp',       label: 'RTSP/RTP',   ports: [554],            protos: ['RTSP', 'RTP'],     icon: VideoCamera },
  { key: 'sip',        label: 'SIP',        ports: [5060, 5061],     protos: ['SIP'],             icon: Headset },
]

const allFlows = ref<Flow[]>([])
const allFlowsLoading = ref(false)
const protoSearch = ref('')

// 按端口或协议名匹配流
function protoFlows(p: ProtoTabDef): Flow[] {
  const portSet = new Set(p.ports)
  const protoSet = new Set(p.protos.map(s => s.toUpperCase()))
  return allFlows.value.filter(f => {
    const ap = (f.app_proto || '').toUpperCase()
    const mp = (f.master_proto || '').toUpperCase()
    if (protoSet.has(ap) || protoSet.has(mp)) return true
    if (portSet.has(f.five_tuple.dst_port) || portSet.has(f.five_tuple.src_port)) return true
    return false
  })
}

function protoTableRows(p: ProtoTabDef): Flow[] {
  let list = protoFlows(p)
  const q = protoSearch.value.toLowerCase().trim()
  if (q) list = list.filter(f =>
    [f.five_tuple.src_ip, f.five_tuple.dst_ip, f.host, f.app_proto, f.master_proto]
      .filter(Boolean).join(' ').toLowerCase().includes(q)
  )
  return list
}

interface ProtoStatResult { flows: number; bytes: number; packets: number; srcIps: number; dstIps: number }
function protoStat(p: ProtoTabDef): ProtoStatResult {
  const flows = protoFlows(p)
  let bytes = 0, packets = 0
  const srcIps = new Set<string>(), dstIps = new Set<string>()
  for (const f of flows) {
    bytes += f.bytes_count ?? 0
    packets += f.packet_count ?? 0
    srcIps.add(f.five_tuple.src_ip)
    dstIps.add(f.five_tuple.dst_ip)
  }
  return { flows: flows.length, bytes, packets, srcIps: srcIps.size, dstIps: dstIps.size }
}

async function loadAllFlows() {
  allFlowsLoading.value = true
  try { allFlows.value = await api.recentFlows(500) } catch { /* ignore */ } finally { allFlowsLoading.value = false }
}

// ── ECharts ──
const pieEl = ref<HTMLElement>()
const barEl = ref<HTMLElement>()
let pieChart: echarts.ECharts | null = null
let barChart: echarts.ECharts | null = null

function initPie() {
  if (!pieEl.value) return
  pieChart = echarts.init(pieEl.value)
  pieChart.setOption({
    tooltip: { trigger: 'item', formatter: '{b}: {c} 流 ({d}%)' },
    legend: { bottom: 0, type: 'scroll' },
    series: [{ type: 'pie', radius: ['40%', '70%'], center: ['50%', '45%'], avoidLabelOverlap: true, itemStyle: { borderRadius: 4, borderColor: '#fff', borderWidth: 1 }, label: { show: false }, data: [] }],
  })
}
function initBar() {
  if (!barEl.value) return
  barChart = echarts.init(barEl.value)
  barChart.setOption({
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
    grid: { left: 100, right: 20, top: 10, bottom: 10 },
    xAxis: { type: 'value', axisLabel: { fontSize: 11 } },
    yAxis: { type: 'category', data: [], axisLabel: { fontSize: 11 }, inverse: true },
    series: [{ type: 'bar', barMaxWidth: 24, itemStyle: { borderRadius: [0, 3, 3, 0], color: '#3b82f6' }, data: [] }],
  })
}
function rebuildPie() { pieChart?.setOption({ series: [{ data: appPieData.value }] }); pieChart?.resize() }
function rebuildBar() {
  if (!barChart) return
  const d = appBarData.value
  barChart.setOption({ yAxis: { data: d.map(([n]) => n) }, series: [{ data: d.map(([, v]) => v) }] })
  barChart.resize()
}

const onResize = () => { pieChart?.resize(); barChart?.resize() }

onMounted(() => {
  initPie(); initBar(); rebuildPie(); rebuildBar()
  void preloadOverview()
  window.addEventListener('resize', onResize)
  // Auto-load data for tab specified via route meta or query param
  if (resolveTab() !== 'overview') onTabChange()
})
onBeforeUnmount(() => {
  pieChart?.dispose(); barChart?.dispose()
  pieChart = null; barChart = null
  window.removeEventListener('resize', onResize)
})

watch(appPieData, rebuildPie, { deep: true })
watch(appBarData, rebuildBar, { deep: true })

// ── 事务详情对话框 ──
interface DetailItem { label: string; value: string; span?: number; mono?: boolean; tag?: boolean; tagType?: string; class?: string }
const detailVisible = ref(false)
const detailTitle = ref('')
const detailItems = ref<DetailItem[]>([])

function openDnsDetail(row: DNSTransaction) {
  detailTitle.value = 'DNS 事务详情'
  detailItems.value = [
    { label: '查询域名', value: row.domain || '—', span: 2, mono: true },
    { label: '查询类型', value: row.query_type || '—', tag: true },
    { label: '事务 ID', value: String(row.txid ?? '—'), mono: true },
    { label: '查询时间', value: formatTime(row.query_ts), mono: true },
    { label: '响应时间', value: row.response_ts ? formatTime(row.response_ts) : row.timeout ? '超时' : '—', mono: true },
    { label: '延迟', value: row.latency_ms != null ? row.latency_ms.toFixed(2) + ' ms' : '—', class: row.latency_ms != null && row.latency_ms > 200 ? 'text-warn' : '' },
    { label: '客户端 IP', value: prettyIP(row.client_ip), mono: true },
    { label: '客户端端口', value: String(row.client_port ?? '—'), mono: true },
    { label: '服务端 IP', value: prettyIP(row.server_ip), mono: true },
    { label: '服务端端口', value: String(row.server_port ?? '—'), mono: true },
    { label: '响应码', value: row.rcode_text || (row.timeout ? '超时' : '—'), tag: true, tagType: row.rcode_text === 'NOERROR' ? 'success' : row.rcode_text === 'NXDOMAIN' ? 'danger' : 'warning' },
    { label: '方向', value: dirLabel(row.direction), class: 'dir dir-' + (row.direction || 'unknown') },
    { label: '响应 IP', value: row.response_ips?.length ? row.response_ips.join(', ') : '—', span: 2, mono: true },
    { label: '进程', value: row.process_name || '—', span: 2 },
  ]
  detailVisible.value = true
}

function openHttpDetail(row: HTTPTransaction) {
  detailTitle.value = 'HTTP 事务详情'
  detailItems.value = [
    { label: '方法', value: row.method || '—', tag: true, tagType: row.method === 'GET' ? '' : row.method === 'POST' ? 'warning' : 'info' },
    { label: '状态码', value: row.status_code ? String(row.status_code) : row.timeout ? '超时' : '—', tag: true, tagType: row.status_code && row.status_code < 300 ? 'success' : row.status_code && row.status_code < 400 ? 'info' : row.status_code && row.status_code < 500 ? 'warning' : 'danger' },
    { label: 'Host', value: row.host || '—', span: 2, mono: true },
    { label: 'Path', value: row.path || '—', span: 2, mono: true },
    { label: '请求时间', value: formatTime(row.request_ts), mono: true },
    { label: '响应时间', value: row.response_ts ? formatTime(row.response_ts) : row.timeout ? '超时' : '—', mono: true },
    { label: '延迟', value: row.latency_ms != null ? row.latency_ms.toFixed(2) + ' ms' : '—', class: row.latency_ms != null && row.latency_ms > 500 ? 'text-warn' : '' },
    { label: 'Content-Type', value: row.response_content_type || '—', mono: true },
    { label: '客户端 IP', value: prettyIP(row.client_ip), mono: true },
    { label: '客户端端口', value: String(row.client_port ?? '—'), mono: true },
    { label: '服务端 IP', value: prettyIP(row.server_ip), mono: true },
    { label: '服务端端口', value: String(row.server_port ?? '—'), mono: true },
    { label: '请求大小', value: formatBytes(row.request_size ?? 0), mono: true },
    { label: '响应大小', value: formatBytes(row.response_size ?? 0), mono: true },
    { label: 'User-Agent', value: row.user_agent || '—', span: 2, mono: true },
    { label: '方向', value: dirLabel(row.direction), class: 'dir dir-' + (row.direction || 'unknown') },
    { label: '进程', value: row.process_name || '—' },
  ]
  detailVisible.value = true
}

function openTlsDetail(row: Session) {
  detailTitle.value = 'TLS 会话详情'
  detailItems.value = [
    { label: 'SNI', value: row.sni || row.domain || '—', span: 2, mono: true },
    { label: 'JA3 指纹', value: row.ja3 || '—', span: 2, mono: true },
    { label: '证书 SHA1', value: row.cert_sha1 || '—', span: 2, mono: true },
    { label: '时间', value: formatTime(row.timestamp), mono: true },
    { label: '载荷大小', value: formatBytes(row.payload_size), mono: true },
    { label: '客户端 IP', value: prettyIP(row.five_tuple.src_ip), mono: true },
    { label: '客户端端口', value: String(row.five_tuple.src_port), mono: true },
    { label: '服务端 IP', value: prettyIP(row.five_tuple.dst_ip), mono: true },
    { label: '服务端端口', value: String(row.five_tuple.dst_port), mono: true },
    { label: '传输协议', value: row.five_tuple.protocol, tag: true, tagType: l4TagType(row.five_tuple.protocol) },
    { label: '方向', value: dirLabel(row.direction), class: 'dir dir-' + (row.direction || 'unknown') },
    { label: '进程', value: row.process_name || '—' },
  ]
  detailVisible.value = true
}

function openSshDetail(row: Flow) {
  detailTitle.value = 'SSH 流详情'
  detailItems.value = [
    { label: '时间', value: formatTime(row.timestamp), mono: true },
    { label: '时长', value: formatDurationMs(row.duration_ms), mono: true },
    { label: '客户端 IP', value: prettyIP(row.five_tuple.src_ip), mono: true },
    { label: '客户端端口', value: String(row.five_tuple.src_port), mono: true },
    { label: '服务端 IP', value: prettyIP(row.five_tuple.dst_ip), mono: true },
    { label: '服务端端口', value: String(row.five_tuple.dst_port), mono: true },
    { label: '主机名', value: row.host || '—', span: 2, mono: true },
    { label: '包数', value: formatNumber(row.packet_count), mono: true },
    { label: '字节数', value: formatBytes(row.bytes_count), mono: true },
    { label: 'nDPI 协议', value: row.master_proto || row.app_proto || '—', tag: true },
    { label: '方向', value: dirLabel(row.direction), class: 'dir dir-' + (row.direction || 'unknown') },
    { label: '进程', value: row.process_name || '—' },
    { label: '源 MAC', value: row.src_mac || '—', mono: true },
    { label: '目的 MAC', value: row.dst_mac || '—', mono: true },
  ]
  detailVisible.value = true
}

function openProtoDetail(row: Flow) {
  detailTitle.value = (row.app_proto || row.master_proto || '协议') + ' 流详情'
  detailItems.value = [
    { label: '时间', value: formatTime(row.timestamp), mono: true },
    { label: '时长', value: formatDurationMs(row.duration_ms), mono: true },
    { label: '客户端 IP', value: prettyIP(row.five_tuple.src_ip), mono: true },
    { label: '客户端端口', value: String(row.five_tuple.src_port), mono: true },
    { label: '服务端 IP', value: prettyIP(row.five_tuple.dst_ip), mono: true },
    { label: '服务端端口', value: String(row.five_tuple.dst_port), mono: true },
    { label: '主机名', value: row.host || '—', span: 2, mono: true },
    { label: '包数', value: formatNumber(row.packet_count), mono: true },
    { label: '字节数', value: formatBytes(row.bytes_count), mono: true },
    { label: 'nDPI 主协议', value: row.master_proto || '—', tag: true },
    { label: 'nDPI 应用协议', value: row.app_proto || '—', tag: true },
    { label: '分类', value: row.category || '—' },
    { label: '方向', value: dirLabel(row.direction), class: 'dir dir-' + (row.direction || 'unknown') },
    { label: '进程', value: row.process_name || '—' },
    { label: '源 MAC', value: row.src_mac || '—', mono: true },
    { label: '目的 MAC', value: row.dst_mac || '—', mono: true },
  ]
  detailVisible.value = true
}
</script>

<style scoped>
.kpi-row { margin-bottom: 14px; }
.body-row { margin-bottom: 14px; }
.section-header { display: flex; align-items: center; gap: 8px; font-weight: 600; flex-wrap: wrap; }
.chart-card :deep(.el-card__body) { padding: 12px; }
.chart-canvas { width: 100%; height: 260px; }
.app-tabs :deep(.el-tabs__header) { margin-bottom: 12px; }
.app-tabs :deep(.el-tabs__nav-wrap)::after { display: none; }
.app-tabs :deep(.el-tabs__nav-wrap) { overflow: visible !important; }
.app-tabs :deep(.el-tabs__header) { display: none !important; }
.app-tabs :deep(.el-table__row) { cursor: pointer; }
.tab-toolbar { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; flex-wrap: wrap; }
.pager { margin-top: 12px; display: flex; justify-content: flex-end; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.xs { font-size: 11px; }
.muted { color: var(--el-text-color-secondary); }
.port { color: var(--el-text-color-secondary); }
.host-cell { word-break: break-all; }
.proto-stack { display: inline-flex; align-items: center; gap: 2px; flex-wrap: wrap; }
.proto-sep { color: var(--el-text-color-placeholder); font-size: 11px; }
.dir { font-size: 12px; font-weight: 600; }
.dir-inbound { color: #3b82f6; }
.dir-outbound { color: #22c55e; }
.dir-internal { color: #a855f7; }
.dir-unknown { color: var(--el-text-color-placeholder); }
.text-warn { color: #f59e0b; font-weight: 600; }
.cat-badge { margin-left: 4px; }
.cat-badge :deep(.el-badge__content) { font-size: 10px; height: 16px; line-height: 16px; padding: 0 5px; }
.cat-stats-row { margin-bottom: 14px; }
.cat-stat-card {
  background: var(--el-fill-color-light, #f5f7fa);
  border-radius: 8px;
  padding: 12px 14px;
  text-align: center;
}
.cat-stat-value {
  font-size: 18px;
  font-weight: 700;
  color: var(--el-text-color-primary);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  line-height: 1.3;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.cat-stat-label {
  font-size: 11px;
  color: var(--el-text-color-secondary);
  margin-top: 2px;
}
.proto-col { margin-bottom: 14px; box-sizing: border-box; }
.proto-card {
  border: 1px solid var(--el-border-color-light, #e4e7ed);
  border-radius: 10px;
  padding: 14px 16px;
  cursor: pointer;
  transition: box-shadow .2s, border-color .2s;
  height: 100%;
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
}
.proto-card:hover { box-shadow: 0 2px 12px rgba(0,0,0,.08); border-color: var(--el-color-primary-light-5, #a0cfff); }
.proto-card-head { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; }
.proto-ico { font-size: 18px; }
.proto-card-title { font-weight: 700; font-size: 15px; flex: 1; }
.proto-card-dns .proto-ico { color: #22c55e; }
.proto-card-http .proto-ico { color: #3b82f6; }
.proto-card-tls .proto-ico { color: #f59e0b; }
.proto-card-ssh .proto-ico { color: #8b5cf6; }
.proto-card-other .proto-ico { color: #06b6d4; }
.proto-card-body { display: flex; flex-direction: column; gap: 6px; flex: 1; }
.proto-metric { display: flex; justify-content: space-between; align-items: center; font-size: 12px; line-height: 22px; }
.pm-label { color: var(--el-text-color-secondary); flex-shrink: 0; }
.pm-value { font-weight: 600; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; text-align: right; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; flex: 1; margin-left: 8px; }
</style>
