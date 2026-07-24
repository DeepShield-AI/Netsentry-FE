<template>
  <div class="do-page">
    <!-- Tabs -->
    <el-tabs v-model="activeTab" class="do-tabs" @tab-change="onTabChange">
      <el-tab-pane label="实时请求" name="realtime" />
      <el-tab-pane label="历史请求" name="history" />
      <el-tab-pane label="域名差量" name="delta" />
      <el-tab-pane label="域名趋势" name="trend" />
    </el-tabs>

    <!-- 实时请求 Tab -->
    <div v-if="activeTab === 'realtime'" class="do-realtime">
      <div class="do-toolbar">
        <label class="do-refresh-label">
          <span>自动刷新</span>
          <el-select v-model="refreshInterval" size="default" style="width:100px" @change="onRefreshChange">
            <el-option label="关闭" :value="0" />
            <el-option label="5秒" :value="5" />
            <el-option label="10秒" :value="10" />
            <el-option label="30秒" :value="30" />
            <el-option label="60秒" :value="60" />
          </el-select>
        </label>
        <el-input
          v-model="keyword"
          placeholder="关键字搜索"
          size="default"
          clearable
          style="width:220px"
          @keyup.enter="doSearch"
        />
        <el-button type="primary" size="default" @click="doSearch">
          <el-icon><Search /></el-icon> 搜索
        </el-button>
        <el-button size="default" @click="resetSearch">重置</el-button>
      </div>

      <div class="do-table-wrap">
        <el-table
          :data="pagedItems"
          size="small"
          stripe
          v-loading="loading"
          height="calc(100vh - 260px)"
          style="width:100%"
          :row-style="{ height: '40px' }"
          :cell-style="{ padding: '8px 0' }"
        >
          <template #empty>
            <div class="do-empty">
              <el-empty description="暂无域名数据">
                <template #description>
                  <p>暂无域名数据</p>
                  <p style="font-size: 12px; color: #909399; margin-top: 8px;">
                    请等待流量采集或检查网络连接
                  </p>
                </template>
              </el-empty>
            </div>
          </template>
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ (currentPage - 1) * pageSize + $index + 1 }}</template>
          </el-table-column>
          <el-table-column label="域名" min-width="200">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openOverview(row.domain)" class="do-domain-link">
                {{ row.domain }}
              </el-button>
            </template>
          </el-table-column>
          <el-table-column label="请求IP" min-width="130">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openOverview(row.domain)">
                {{ row.request_ip || '-' }}
              </el-button>
            </template>
          </el-table-column>
          <el-table-column label="地理位置" width="160">
            <template #default="{ row }">
              <span class="do-location">{{ getLocation(row.request_ip) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="请求端口" width="140">
            <template #default="{ row }">
              <span class="do-ports">{{ formatPorts(row.request_port) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="最后访问时间" width="180">
            <template #default="{ row }">{{ formatTime(row.last_seen) }}</template>
          </el-table-column>
          <el-table-column label="总请求次数" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.total_count) }}</template>
          </el-table-column>
          <el-table-column label="DNS请求次数" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.dns_count) }}</template>
          </el-table-column>
          <el-table-column label="HTTP请求次数" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_count) }}</template>
          </el-table-column>
          <el-table-column label="HTTPS请求次数" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.https_count) }}</template>
          </el-table-column>
          <el-table-column label="HTTP20x" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_2xx) }}</template>
          </el-table-column>
          <el-table-column label="HTTP30x" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_3xx) }}</template>
          </el-table-column>
          <el-table-column label="HTTP40x" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_4xx) }}</template>
          </el-table-column>
          <el-table-column label="HTTP50x" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_5xx) }}</template>
          </el-table-column>
        </el-table>
      </div>

      <div class="do-pagination">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :page-sizes="[50, 100, 200, 500]"
          :total="filteredItems.length"
          layout="prev, pager, next, jumper, total, sizes"
          small
        />
      </div>
    </div>

    <!-- 历史请求 Tab -->
    <div v-else-if="activeTab === 'history'" class="do-realtime">
      <!-- 筛选工具栏 -->
      <div class="do-filter-grid">
        <div class="do-filter-row">
          <div class="do-filter-item">
            <el-select v-model="histSrcIpType" size="small" style="width:70px">
              <el-option label="源IP" value="src" />
              <el-option label="目标IP" value="dst" />
            </el-select>
            <el-input v-model="histSrcIp" placeholder="任意IP" size="small" style="width:120px" />
          </div>
          <div class="do-filter-item">
            <el-input v-model="histSrcPort" placeholder="80 / 8000-8080" size="small" style="width:140px" />
          </div>
          <div class="do-filter-item">
            <el-select v-model="histDstIpType" size="small" style="width:70px">
              <el-option label="目标IP" value="dst" />
              <el-option label="源IP" value="src" />
            </el-select>
            <el-input v-model="histDstIp" placeholder="任意IP" size="small" style="width:120px" />
          </div>
          <div class="do-filter-item">
            <el-input v-model="histDstPort" placeholder="80 / 8000-8080" size="small" style="width:140px" />
          </div>
          <div class="do-filter-item">
            <el-input v-model="histDomainKeyword" placeholder="请求域名" size="small" clearable style="width:160px" />
          </div>
          <div class="do-filter-item do-filter-right">
            <el-button-group>
              <el-button :type="histIpVersion === 'ipv4' ? 'danger' : 'default'" size="small" @click="histIpVersion = 'ipv4'">IPv4</el-button>
              <el-button :type="histIpVersion === 'ipv6' ? 'danger' : 'default'" size="small" @click="histIpVersion = 'ipv6'">IPv6</el-button>
            </el-button-group>
          </div>
        </div>
        <div class="do-filter-row">
          <div class="do-filter-item">
            <el-select v-model="histSrcIsp" size="small" placeholder="源IP ISP" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="电信" value="telecom" />
              <el-option label="联通" value="unicom" />
              <el-option label="移动" value="mobile" />
              <el-option label="其他" value="other" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="histDstIsp" size="small" placeholder="目标IP ISP" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="电信" value="telecom" />
              <el-option label="联通" value="unicom" />
              <el-option label="移动" value="mobile" />
              <el-option label="其他" value="other" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="histSrcRegion" size="small" placeholder="源IP区域" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="国内" value="domestic" />
              <el-option label="国外" value="overseas" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="histDstRegion" size="small" placeholder="目标IP区域" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="国内" value="domestic" />
              <el-option label="国外" value="overseas" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="histLink" size="small" placeholder="链路" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="有线" value="wired" />
              <el-option label="无线" value="wireless" />
              <el-option label="蜂窝" value="cellular" />
            </el-select>
          </div>
        </div>
        <div class="do-filter-row">
          <div class="do-filter-item" style="flex:1; max-width:420px">
            <label>时间范围</label>
            <el-date-picker
              v-model="histDateRange1"
              type="datetimerange"
              range-separator="至"
              start-placeholder="开始时间"
              end-placeholder="结束时间"
              size="small"
              style="width:100%"
              value-format="YYYY-MM-DDTHH:mm:ss"
            />
          </div>
          <div class="do-filter-item do-filter-right">
            <el-button type="primary" size="small" @click="doHistSearch">
              <el-icon><Search /></el-icon> 搜索
            </el-button>
            <el-button size="small" @click="resetHistSearch">重置</el-button>
          </div>
        </div>
      </div>

      <div class="do-table-wrap">
        <el-table
          :data="histPagedItems"
          size="small"
          stripe
          v-loading="histLoading"
          height="calc(100vh - 340px)"
          style="width:100%"
          :row-style="{ height: '40px' }"
          :cell-style="{ padding: '8px 0' }"
        >
          <template #empty>
            <div class="do-empty">
              <el-empty description="暂无历史域名数据">
                <template #description>
                  <p>暂无历史域名数据</p>
                  <p style="font-size: 12px; color: #909399; margin-top: 8px;">
                    请等待流量采集或检查网络连接
                  </p>
                </template>
              </el-empty>
            </div>
          </template>
          <el-table-column label="序号" width="60" align="center">
            <template #default="{ $index }">{{ (histPage - 1) * histPageSize + $index + 1 }}</template>
          </el-table-column>
          <el-table-column label="域名" min-width="200">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openOverview(row.domain)" class="do-domain-link">
                {{ row.domain }}
              </el-button>
            </template>
          </el-table-column>
          <el-table-column label="请求IP" min-width="130">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openOverview(row.domain)">
                {{ row.request_ip || '-' }}
              </el-button>
            </template>
          </el-table-column>
          <el-table-column label="地理位置" width="160">
            <template #default="{ row }">
              <span class="do-location">{{ getLocation(row.request_ip) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="请求端口" width="140">
            <template #default="{ row }">
              <span class="do-ports">{{ formatPorts(row.request_port) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="最后访问时间" width="180">
            <template #default="{ row }">{{ formatTime(row.last_seen) }}</template>
          </el-table-column>
          <el-table-column label="总请求次数" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.total_count) }}</template>
          </el-table-column>
          <el-table-column label="DNS请求次数" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.dns_count) }}</template>
          </el-table-column>
          <el-table-column label="HTTP请求次数" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_count) }}</template>
          </el-table-column>
          <el-table-column label="HTTPS请求次数" width="120" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.https_count) }}</template>
          </el-table-column>
          <el-table-column label="HTTP20x" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_2xx) }}</template>
          </el-table-column>
          <el-table-column label="HTTP30x" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_3xx) }}</template>
          </el-table-column>
          <el-table-column label="HTTP40x" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_4xx) }}</template>
          </el-table-column>
          <el-table-column label="HTTP50x" width="100" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.http_5xx) }}</template>
          </el-table-column>
        </el-table>
      </div>

      <div class="do-pagination">
        <el-pagination
          v-model:current-page="histPage"
          v-model:page-size="histPageSize"
          :page-sizes="[50, 100, 200, 500]"
          :total="histFilteredItems.length"
          layout="prev, pager, next, jumper, total, sizes"
          small
        />
      </div>
    </div>

    <!-- 域名差量 Tab -->
    <div v-else-if="activeTab === 'delta'" class="do-realtime">
      <!-- 筛选工具栏 -->
      <div class="do-filter-grid">
        <div class="do-filter-row">
          <div class="do-filter-item">
            <el-select v-model="deltaSrcIpType" size="small" style="width:70px">
              <el-option label="源IP" value="src" />
              <el-option label="目标IP" value="dst" />
            </el-select>
            <el-input v-model="deltaSrcIp" placeholder="任意IP" size="small" style="width:120px" />
          </div>
          <div class="do-filter-item">
            <el-input v-model="deltaSrcPort" placeholder="80 / 8000-8080" size="small" style="width:140px" />
          </div>
          <div class="do-filter-item">
            <el-select v-model="deltaDstIpType" size="small" style="width:70px">
              <el-option label="目标IP" value="dst" />
              <el-option label="源IP" value="src" />
            </el-select>
            <el-input v-model="deltaDstIp" placeholder="任意IP" size="small" style="width:120px" />
          </div>
          <div class="do-filter-item">
            <el-input v-model="deltaDstPort" placeholder="80 / 8000-8080" size="small" style="width:140px" />
          </div>
          <div class="do-filter-item">
            <el-input v-model="deltaDomainKeyword" placeholder="请求域名" size="small" clearable style="width:160px" />
          </div>
          <div class="do-filter-item do-filter-right">
            <el-button-group>
              <el-button :type="deltaIpVersion === 'ipv4' ? 'danger' : 'default'" size="small" @click="deltaIpVersion = 'ipv4'">IPv4</el-button>
              <el-button :type="deltaIpVersion === 'ipv6' ? 'danger' : 'default'" size="small" @click="deltaIpVersion = 'ipv6'">IPv6</el-button>
            </el-button-group>
          </div>
        </div>
        <div class="do-filter-row">
          <div class="do-filter-item">
            <el-select v-model="deltaSrcIsp" size="small" placeholder="源IP ISP" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="电信" value="telecom" />
              <el-option label="联通" value="unicom" />
              <el-option label="移动" value="mobile" />
              <el-option label="其他" value="other" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="deltaDstIsp" size="small" placeholder="目标IP ISP" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="电信" value="telecom" />
              <el-option label="联通" value="unicom" />
              <el-option label="移动" value="mobile" />
              <el-option label="其他" value="other" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="deltaSrcRegion" size="small" placeholder="源IP区域" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="国内" value="domestic" />
              <el-option label="国外" value="overseas" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="deltaDstRegion" size="small" placeholder="目标IP区域" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="国内" value="domestic" />
              <el-option label="国外" value="overseas" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="deltaLink" size="small" placeholder="链路" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="有线" value="wired" />
              <el-option label="无线" value="wireless" />
              <el-option label="蜂窝" value="cellular" />
            </el-select>
          </div>
        </div>
        <div class="do-filter-row">
          <div class="do-filter-item" style="flex:1; max-width:420px">
            <label>时间范围1</label>
            <el-date-picker
              v-model="deltaRange1"
              type="datetimerange"
              range-separator="至"
              start-placeholder="开始时间"
              end-placeholder="结束时间"
              size="small"
              style="width:100%"
              value-format="YYYY-MM-DDTHH:mm:ss"
            />
          </div>
          <div class="do-filter-item" style="flex:1; max-width:420px">
            <label>时间范围2</label>
            <el-date-picker
              v-model="deltaRange2"
              type="datetimerange"
              range-separator="至"
              start-placeholder="开始时间"
              end-placeholder="结束时间"
              size="small"
              style="width:100%"
              value-format="YYYY-MM-DDTHH:mm:ss"
            />
          </div>
          <div class="do-filter-item do-filter-right">
            <el-button type="primary" size="small" @click="doDeltaSearch">
              <el-icon><Search /></el-icon> 搜索
            </el-button>
            <el-button size="small" @click="resetDeltaSearch">重置</el-button>
          </div>
        </div>
      </div>

      <div class="do-table-wrap">
        <el-table
          :data="deltaPagedItems"
          size="small"
          stripe
          v-loading="deltaLoading"
          height="calc(100vh - 340px)"
          style="width:100%"
          :row-style="{ height: '40px' }"
          :cell-style="{ padding: '8px 0' }"
        >
          <template #empty>
            <div class="do-empty">
              <el-empty description="暂无域名差量数据">
                <template #description>
                  <p>暂无域名差量数据</p>
                  <p style="font-size: 12px; color: #909399; margin-top: 8px;">
                    请选择两个时间段进行对比，或等待流量采集
                  </p>
                </template>
              </el-empty>
            </div>
          </template>
          <el-table-column label="序号" width="60" align="center" fixed>
            <template #default="{ $index }">{{ (deltaPage - 1) * deltaPageSize + $index + 1 }}</template>
          </el-table-column>
          <el-table-column label="域名" min-width="180" fixed>
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openDeltaAnalysis(row.domain)" class="do-domain-link">
                {{ row.domain }}
              </el-button>
            </template>
          </el-table-column>
          <el-table-column label="请求IP" min-width="120">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="openDeltaAnalysis(row.domain)">
                {{ row.request_ip || '-' }}
              </el-button>
            </template>
          </el-table-column>
          <el-table-column label="地理位置" width="100">
            <template #default="{ row }">
              <span class="do-location">{{ getLocation(row.request_ip) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="请求端口" width="80">
            <template #default="{ row }">
              <span class="do-ports">{{ formatPorts(row.request_port) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="总请求数1" width="90" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.total_1) }}</template>
          </el-table-column>
          <el-table-column label="总请求数2" width="90" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.total_2) }}</template>
          </el-table-column>
          <el-table-column label="DNS请求1" width="90" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.dns_1) }}</template>
          </el-table-column>
          <el-table-column label="DNS请求2" width="90" align="right" sortable>
            <template #default="{ row }">{{ fmtNum(row.dns_2) }}</template>
          </el-table-column>
          <el-table-column label="20x1" width="70" align="right">
            <template #default="{ row }">{{ fmtNum(row.http_2xx_1) }}</template>
          </el-table-column>
          <el-table-column label="20x2" width="70" align="right">
            <template #default="{ row }">{{ fmtNum(row.http_2xx_2) }}</template>
          </el-table-column>
          <el-table-column label="30x1" width="70" align="right">
            <template #default="{ row }">{{ fmtNum(row.http_3xx_1) }}</template>
          </el-table-column>
          <el-table-column label="30x2" width="70" align="right">
            <template #default="{ row }">{{ fmtNum(row.http_3xx_2) }}</template>
          </el-table-column>
          <el-table-column label="40x1" width="70" align="right">
            <template #default="{ row }">{{ fmtNum(row.http_4xx_1) }}</template>
          </el-table-column>
          <el-table-column label="40x2" width="70" align="right">
            <template #default="{ row }">{{ fmtNum(row.http_4xx_2) }}</template>
          </el-table-column>
          <el-table-column label="50x1" width="70" align="right">
            <template #default="{ row }">{{ fmtNum(row.http_5xx_1) }}</template>
          </el-table-column>
          <el-table-column label="50x2" width="70" align="right">
            <template #default="{ row }">{{ fmtNum(row.http_5xx_2) }}</template>
          </el-table-column>
          <el-table-column label="HTTPS1" width="80" align="right">
            <template #default="{ row }">{{ fmtNum(row.https_1) }}</template>
          </el-table-column>
          <el-table-column label="HTTPS2" width="80" align="right">
            <template #default="{ row }">{{ fmtNum(row.https_2) }}</template>
          </el-table-column>
        </el-table>
      </div>

      <div class="do-pagination">
        <el-pagination
          v-model:current-page="deltaPage"
          v-model:page-size="deltaPageSize"
          :page-sizes="[50, 100, 200, 500]"
          :total="deltaFilteredItems.length"
          layout="prev, pager, next, jumper, total, sizes"
          small
        />
      </div>
    </div>

    <!-- 域名趋势 Tab -->
    <div v-else-if="activeTab === 'trend'" class="do-realtime">
      <!-- 筛选工具栏 -->
      <div class="do-filter-grid">
        <div class="do-filter-row">
          <div class="do-filter-item">
            <el-select v-model="trendSrcIpType" size="small" style="width:70px">
              <el-option label="源IP" value="src" />
              <el-option label="目标IP" value="dst" />
            </el-select>
            <el-input v-model="trendSrcIp" placeholder="任意IP" size="small" style="width:120px" />
          </div>
          <div class="do-filter-item">
            <el-input v-model="trendSrcPort" placeholder="80 / 8000-8080" size="small" style="width:140px" />
          </div>
          <div class="do-filter-item">
            <el-select v-model="trendDstIpType" size="small" style="width:70px">
              <el-option label="目标IP" value="dst" />
              <el-option label="源IP" value="src" />
            </el-select>
            <el-input v-model="trendDstIp" placeholder="任意IP" size="small" style="width:120px" />
          </div>
          <div class="do-filter-item">
            <el-input v-model="trendDstPort" placeholder="80 / 8000-8080" size="small" style="width:140px" />
          </div>
        </div>
        <div class="do-filter-row">
          <div class="do-filter-item">
            <el-select v-model="trendSrcIsp" size="small" placeholder="源IP ISP" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="电信" value="telecom" />
              <el-option label="联通" value="unicom" />
              <el-option label="移动" value="mobile" />
              <el-option label="其他" value="other" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="trendDstIsp" size="small" placeholder="目标IP ISP" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="电信" value="telecom" />
              <el-option label="联通" value="unicom" />
              <el-option label="移动" value="mobile" />
              <el-option label="其他" value="other" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="trendSrcRegion" size="small" placeholder="源IP区域" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="国内" value="domestic" />
              <el-option label="国外" value="overseas" />
            </el-select>
          </div>
          <div class="do-filter-item">
            <el-select v-model="trendDstRegion" size="small" placeholder="目标IP区域" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="国内" value="domestic" />
              <el-option label="国外" value="overseas" />
            </el-select>
          </div>
        </div>
        <div class="do-filter-row">
          <div class="do-filter-item" style="flex:1; max-width:400px">
            <label>时间范围</label>
            <el-date-picker
              v-model="trendDateRange"
              type="datetimerange"
              range-separator="至"
              start-placeholder="开始时间"
              end-placeholder="结束时间"
              size="small"
              style="width:100%"
              value-format="YYYY-MM-DDTHH:mm:ss"
            />
          </div>
          <div class="do-filter-item">
            <el-input v-model="trendDomainKeyword" placeholder="请求域名" size="small" clearable style="width:220px" />
          </div>
          <div class="do-filter-item">
            <el-select v-model="trendLink" size="small" placeholder="链路" style="width:140px">
              <el-option label="任意" value="" />
              <el-option label="有线" value="wired" />
              <el-option label="无线" value="wireless" />
              <el-option label="蜂窝" value="cellular" />
            </el-select>
          </div>
          <div class="do-filter-item do-filter-right">
            <el-button type="primary" size="small" @click="doTrendSearch">
              <el-icon><Search /></el-icon> 搜索
            </el-button>
            <el-button size="small" @click="resetTrendSearch">重置</el-button>
          </div>
        </div>
      </div>

      <!-- 图表区域 -->
      <div class="do-charts">
        <div class="do-chart-card">
          <div class="do-chart-title">活跃域名个数</div>
          <div v-if="trendData.length === 0" class="do-chart-placeholder">
            <div class="do-chart-placeholder-icon">
              <svg viewBox="0 0 24 24" width="48" height="48" fill="none" stroke="#c0c4cc" stroke-width="1.5">
                <polyline points="22 12 18 12 15 21 9 3 6 12 2 12"/>
              </svg>
            </div>
            <div class="do-chart-placeholder-text">暂无数据，等待采集中...</div>
          </div>
          <div v-else ref="activeDomainChart" class="do-chart-body"></div>
          <div v-if="trendData.length > 0" class="do-chart-stats">
            <span class="do-stat-badge do-stat-max">MAX 最大值 {{ trendActiveMax }}</span>
            <span class="do-stat-badge do-stat-min">MIN 最小值 {{ trendActiveMin }}</span>
            <span class="do-stat-badge do-stat-avg">AVG 平均值 {{ trendActiveAvg }}</span>
          </div>
          <div v-else class="do-chart-stats-placeholder">
            <span class="do-stat-badge-placeholder">MAX --</span>
            <span class="do-stat-badge-placeholder">MIN --</span>
            <span class="do-stat-badge-placeholder">AVG --</span>
          </div>
        </div>
        <div class="do-chart-card">
          <div class="do-chart-title">域名请求数</div>
          <div v-if="trendData.length === 0" class="do-chart-placeholder">
            <div class="do-chart-placeholder-icon">
              <svg viewBox="0 0 24 24" width="48" height="48" fill="none" stroke="#c0c4cc" stroke-width="1.5">
                <path d="M3 3v18h18"/>
                <path d="M7 16l4-8 4 4 4-6"/>
              </svg>
            </div>
            <div class="do-chart-placeholder-text">暂无数据，等待采集中...</div>
          </div>
          <div v-else ref="requestChart" class="do-chart-body"></div>
          <div v-if="trendData.length > 0" class="do-chart-stats">
            <span class="do-stat-badge do-stat-max">MAX 最大值 {{ trendReqMax }}</span>
            <span class="do-stat-badge do-stat-min">MIN 最小值 {{ trendReqMin }}</span>
            <span class="do-stat-badge do-stat-avg">AVG 平均值 {{ trendReqAvg }}</span>
          </div>
          <div v-else class="do-chart-stats-placeholder">
            <span class="do-stat-badge-placeholder">MAX --</span>
            <span class="do-stat-badge-placeholder">MIN --</span>
            <span class="do-stat-badge-placeholder">AVG --</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 占位 Tabs -->
    <div v-else class="do-placeholder">
      <el-empty description="功能开发中" />
    </div>

    <!-- 域名概况弹窗 -->
    <DomainOverviewModal v-model="overviewVisible" :domain="selectedDomain" />

    <!-- 域名差量分析弹窗 -->
    <DomainDeltaAnalysisModal
      v-model="deltaAnalysisVisible"
      :domain="deltaAnalysisDomain"
      :start1="deltaStart1"
      :end1="deltaEnd1"
      :start2="deltaStart2"
      :end2="deltaEnd2"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import { Search } from '@element-plus/icons-vue'
import * as echarts from 'echarts/core'
import { LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { api } from '@/api/client'
import DomainOverviewModal from './DomainOverviewModal.vue'
import DomainDeltaAnalysisModal from './DomainDeltaAnalysisModal.vue'

echarts.use([LineChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])

interface DomainItem {
  domain: string
  request_ip: string
  request_port: number
  last_seen: string
  total_count: number
  dns_count: number
  http_count: number
  https_count: number
  http_2xx: number
  http_3xx: number
  http_4xx: number
  http_5xx: number
}

interface DeltaItem {
  domain: string
  request_ip: string
  request_port: number
  total_1: number
  dns_1: number
  http_1: number
  https_1: number
  http_2xx_1: number
  http_3xx_1: number
  http_4xx_1: number
  http_5xx_1: number
  total_2: number
  dns_2: number
  http_2: number
  https_2: number
  http_2xx_2: number
  http_3xx_2: number
  http_4xx_2: number
  http_5xx_2: number
}

const activeTab = ref('realtime')

// ─── 实时请求 ───
const items = ref<DomainItem[]>([])
const currentPage = ref(1)
const pageSize = ref(100)
const loading = ref(false)
const keyword = ref('')
const refreshInterval = ref(10)

const filteredItems = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return items.value
  return items.value.filter(row => row.domain.toLowerCase().includes(kw))
})

const pagedItems = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredItems.value.slice(start, start + pageSize.value)
})

// ─── 历史请求 ───
const histItems = ref<DomainItem[]>([])
const histPage = ref(1)
const histPageSize = ref(100)
const histLoading = ref(false)

// 历史请求筛选条件
const histSrcIpType = ref('src')
const histSrcIp = ref('')
const histSrcPort = ref('')
const histDstIpType = ref('dst')
const histDstIp = ref('')
const histDstPort = ref('')
const histDateRange1 = ref<[string, string] | null>(null)
const histIpVersion = ref('ipv4')
const histSrcIsp = ref('')
const histDstIsp = ref('')
const histSrcRegion = ref('')
const histDstRegion = ref('')
const histDateRange2 = ref<[string, string] | null>(null)
const histLink = ref('')
const histDomainKeyword = ref('')

const histFilteredItems = computed(() => {
  let result = histItems.value
  const kw = histDomainKeyword.value.trim().toLowerCase()
  if (kw) {
    result = result.filter(row => row.domain.toLowerCase().includes(kw))
  }
  if (histSrcIp.value.trim()) {
    result = result.filter(row => (row.request_ip || '').includes(histSrcIp.value.trim()))
  }
  if (histDstIp.value.trim()) {
    result = result.filter(row => (row.request_ip || '').includes(histDstIp.value.trim()))
  }
  if (histDateRange1.value && histDateRange1.value[0] && histDateRange1.value[1]) {
    const start = new Date(histDateRange1.value[0]).getTime()
    const end = new Date(histDateRange1.value[1]).getTime()
    result = result.filter(row => {
      const t = new Date(row.last_seen).getTime()
      return t >= start && t <= end
    })
  }
  return result
})

const histPagedItems = computed(() => {
  const start = (histPage.value - 1) * histPageSize.value
  return histFilteredItems.value.slice(start, start + histPageSize.value)
})

// ─── 域名差量 ──
const deltaItems = ref<DeltaItem[]>([])
const deltaPage = ref(1)
const deltaPageSize = ref(100)
const deltaLoading = ref(false)

// 差量筛选条件
const deltaSrcIpType = ref('src')
const deltaSrcIp = ref('')
const deltaSrcPort = ref('')
const deltaDstIpType = ref('dst')
const deltaDstIp = ref('')
const deltaDstPort = ref('')
const deltaRange1 = ref<[string, string] | null>(null)
const deltaIpVersion = ref('ipv4')
const deltaSrcIsp = ref('')
const deltaDstIsp = ref('')
const deltaSrcRegion = ref('')
const deltaDstRegion = ref('')
const deltaRange2 = ref<[string, string] | null>(null)
const deltaLink = ref('')
const deltaDomainKeyword = ref('')

// 差量分析弹窗
const deltaAnalysisVisible = ref(false)
const deltaAnalysisDomain = ref('')
const deltaStart1 = ref(0)
const deltaEnd1 = ref(0)
const deltaStart2 = ref(0)
const deltaEnd2 = ref(0)

const deltaFilteredItems = computed(() => {
  let result = deltaItems.value
  const kw = deltaDomainKeyword.value.trim().toLowerCase()
  if (kw) {
    result = result.filter(row => row.domain.toLowerCase().includes(kw))
  }
  if (deltaSrcIp.value.trim()) {
    result = result.filter(row => (row.request_ip || '').includes(deltaSrcIp.value.trim()))
  }
  if (deltaDstIp.value.trim()) {
    result = result.filter(row => (row.request_ip || '').includes(deltaDstIp.value.trim()))
  }
  return result
})

const deltaPagedItems = computed(() => {
  const start = (deltaPage.value - 1) * deltaPageSize.value
  return deltaFilteredItems.value.slice(start, start + deltaPageSize.value)
})

// ─── 域名趋势 ──
const trendSrcIpType = ref('src')
const trendSrcIp = ref('')
const trendSrcPort = ref('')
const trendDstIpType = ref('dst')
const trendDstIp = ref('')
const trendDstPort = ref('')
const trendSrcIsp = ref('')
const trendDstIsp = ref('')
const trendSrcRegion = ref('')
const trendDstRegion = ref('')
const trendDateRange = ref<[string, string] | null>(null)
const trendDomainKeyword = ref('')
const trendLink = ref('')

const trendData = ref<Array<{
  minute: number
  active_domain: number
  dns_count: number
  http_count: number
  https_count: number
  http_2xx: number
  http_3xx: number
  http_4xx: number
  http_5xx: number
  total_count: number
}>>([])

const trendActiveMax = computed(() => {
  if (trendData.value.length === 0) return 0
  return Math.max(...trendData.value.map(d => d.active_domain))
})

const trendActiveMin = computed(() => {
  if (trendData.value.length === 0) return 0
  return Math.min(...trendData.value.map(d => d.active_domain))
})

const trendActiveAvg = computed(() => {
  if (trendData.value.length === 0) return 0
  const sum = trendData.value.reduce((acc, d) => acc + d.active_domain, 0)
  return Math.round(sum / trendData.value.length)
})

const trendReqMax = computed(() => {
  if (trendData.value.length === 0) return 0
  return Math.max(...trendData.value.map(d => d.total_count))
})

const trendReqMin = computed(() => {
  if (trendData.value.length === 0) return 0
  return Math.min(...trendData.value.map(d => d.total_count))
})

const trendReqAvg = computed(() => {
  if (trendData.value.length === 0) return 0
  const sum = trendData.value.reduce((acc, d) => acc + d.total_count, 0)
  return Math.round(sum / trendData.value.length)
})

const activeDomainChart = ref<HTMLElement>()
const requestChart = ref<HTMLElement>()
let activeDomainChartInstance: echarts.ECharts | null = null
let requestChartInstance: echarts.ECharts | null = null

async function loadTrend() {
  try {
    const res = await api.domainTrend()
    trendData.value = res.points || []
    await nextTick()
    renderTrendCharts()
  } catch (err) {
    console.error('Failed to load trend data:', err)
    trendData.value = []
  }
}

function renderTrendCharts() {
  if (trendData.value.length === 0) return

  const timeLabels = trendData.value.map(d => {
    const date = new Date(d.minute * 60 * 1000)
    return `${date.getHours().toString().padStart(2, '0')}:${date.getMinutes().toString().padStart(2, '0')}`
  })

  // 活跃域名个数折线图
  if (activeDomainChart.value) {
    if (!activeDomainChartInstance) {
      activeDomainChartInstance = echarts.init(activeDomainChart.value)
    }
    activeDomainChartInstance.setOption({
      tooltip: {
        trigger: 'axis',
        formatter: (params: any) => {
          const data = params[0]
          const date = new Date(trendData.value[data.dataIndex].minute * 60 * 1000)
          return `${date.getFullYear()}-${(date.getMonth() + 1).toString().padStart(2, '0')}-${date.getDate().toString().padStart(2, '0')} ${date.getHours().toString().padStart(2, '0')}:${date.getMinutes().toString().padStart(2, '0')}<br/>活跃域名: ${data.value}`
        }
      },
      grid: {
        left: '3%',
        right: '4%',
        bottom: '10%',
        containLabel: true
      },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: timeLabels,
        axisLabel: {
          rotate: 45,
          fontSize: 10
        }
      },
      yAxis: {
        type: 'value',
        name: '个'
      },
      series: [{
        name: '活跃域名',
        type: 'line',
        smooth: true,
        data: trendData.value.map(d => d.active_domain),
        itemStyle: {
          color: '#409eff'
        },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(64, 158, 255, 0.3)' },
            { offset: 1, color: 'rgba(64, 158, 255, 0.05)' }
          ])
        }
      }]
    })
  }

  // 域名请求数堆叠面积图
  if (requestChart.value) {
    if (!requestChartInstance) {
      requestChartInstance = echarts.init(requestChart.value)
    }
    requestChartInstance.setOption({
      tooltip: {
        trigger: 'axis',
        axisPointer: { type: 'cross' }
      },
      legend: {
        data: ['DNS', 'HTTPS', 'HTTP20x', 'HTTP30x', 'HTTP40x', 'HTTP50x'],
        bottom: '5%'
      },
      grid: {
        left: '3%',
        right: '4%',
        bottom: '15%',
        containLabel: true
      },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: timeLabels,
        axisLabel: {
          rotate: 45,
          fontSize: 10
        }
      },
      yAxis: {
        type: 'value',
        name: '请求次数'
      },
      series: [
        {
          name: 'DNS',
          type: 'line',
          stack: 'Total',
          smooth: true,
          areaStyle: {},
          data: trendData.value.map(d => d.dns_count),
          itemStyle: { color: '#409eff' }
        },
        {
          name: 'HTTPS',
          type: 'line',
          stack: 'Total',
          smooth: true,
          areaStyle: {},
          data: trendData.value.map(d => d.https_count),
          itemStyle: { color: '#67c23a' }
        },
        {
          name: 'HTTP20x',
          type: 'line',
          stack: 'Total',
          smooth: true,
          areaStyle: {},
          data: trendData.value.map(d => d.http_2xx),
          itemStyle: { color: '#e6a23c' }
        },
        {
          name: 'HTTP30x',
          type: 'line',
          stack: 'Total',
          smooth: true,
          areaStyle: {},
          data: trendData.value.map(d => d.http_3xx),
          itemStyle: { color: '#f56c6c' }
        },
        {
          name: 'HTTP40x',
          type: 'line',
          stack: 'Total',
          smooth: true,
          areaStyle: {},
          data: trendData.value.map(d => d.http_4xx),
          itemStyle: { color: '#909399' }
        },
        {
          name: 'HTTP50x',
          type: 'line',
          stack: 'Total',
          smooth: true,
          areaStyle: {},
          data: trendData.value.map(d => d.http_5xx),
          itemStyle: { color: '#c0c4cc' }
        }
      ]
    })
  }
}

function doTrendSearch() {
  loadTrend()
}

function resetTrendSearch() {
  trendSrcIpType.value = 'src'
  trendSrcIp.value = ''
  trendSrcPort.value = ''
  trendDstIpType.value = 'dst'
  trendDstIp.value = ''
  trendDstPort.value = ''
  trendSrcIsp.value = ''
  trendDstIsp.value = ''
  trendSrcRegion.value = ''
  trendDstRegion.value = ''
  trendDateRange.value = null
  trendDomainKeyword.value = ''
  trendLink.value = ''
  loadTrend()
}

function openDeltaAnalysis(domain: string) {
  deltaAnalysisDomain.value = domain
  // 计算时间戳
  if (deltaRange1.value && deltaRange1.value[0] && deltaRange1.value[1]) {
    deltaStart1.value = Math.floor(new Date(deltaRange1.value[0]).getTime() / 1000)
    deltaEnd1.value = Math.floor(new Date(deltaRange1.value[1]).getTime() / 1000)
  } else {
    const now = Math.floor(Date.now() / 1000)
    deltaStart1.value = now - 3600
    deltaEnd1.value = now
  }
  if (deltaRange2.value && deltaRange2.value[0] && deltaRange2.value[1]) {
    deltaStart2.value = Math.floor(new Date(deltaRange2.value[0]).getTime() / 1000)
    deltaEnd2.value = Math.floor(new Date(deltaRange2.value[1]).getTime() / 1000)
  } else {
    const now = Math.floor(Date.now() / 1000)
    deltaStart2.value = now - 7200
    deltaEnd2.value = now - 3600
  }
  deltaAnalysisVisible.value = true
}

// ─── 域名概况弹窗 ───
const overviewVisible = ref(false)
const selectedDomain = ref('')

function openOverview(domain: string) {
  selectedDomain.value = domain
  overviewVisible.value = true
}

// ── 通用工具 ───
function fmtNum(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'
  return String(Math.round(n))
}

function formatTime(ts: string): string {
  if (!ts) return '-'
  const d = new Date(ts)
  if (isNaN(d.getTime())) return ts
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function formatPorts(port: number): string {
  if (!port) return '-'
  return String(port)
}

function getLocation(ip: string): string {
  if (!ip) return '保留'
  const parts = ip.split('.')
  if (parts.length !== 4) return '保留'
  const first = parseInt(parts[0])
  const second = parseInt(parts[1])
  if (first === 10) return '保留'
  if (first === 172 && second >= 16 && second <= 31) return '保留'
  if (first === 192 && second === 168) return '保留'
  if (first === 127) return '保留'
  return '未知'
}

function mapDomainEntry(e: any): DomainItem {
  return {
    domain: e.domain || '',
    request_ip: e.request_ip || '',
    request_port: e.request_port || 0,
    last_seen: e.last_seen || '',
    total_count: e.total_count || 0,
    dns_count: e.dns_count || 0,
    http_count: e.http_count || 0,
    https_count: e.https_count || 0,
    http_2xx: e.http_2xx || 0,
    http_3xx: e.http_3xx || 0,
    http_4xx: e.http_4xx || 0,
    http_5xx: e.http_5xx || 0,
  }
}

function mapDeltaEntry(e: any): DeltaItem {
  return {
    domain: e.domain || '',
    request_ip: e.request_ip || '',
    request_port: e.request_port || 0,
    total_1: e.total_1 || 0,
    dns_1: e.dns_1 || 0,
    http_1: e.http_1 || 0,
    https_1: e.https_1 || 0,
    http_2xx_1: e.http_2xx_1 || 0,
    http_3xx_1: e.http_3xx_1 || 0,
    http_4xx_1: e.http_4xx_1 || 0,
    http_5xx_1: e.http_5xx_1 || 0,
    total_2: e.total_2 || 0,
    dns_2: e.dns_2 || 0,
    http_2: e.http_2 || 0,
    https_2: e.https_2 || 0,
    http_2xx_2: e.http_2xx_2 || 0,
    http_3xx_2: e.http_3xx_2 || 0,
    http_4xx_2: e.http_4xx_2 || 0,
    http_5xx_2: e.http_5xx_2 || 0,
  }
}

// ─── 实时请求加载 ───
async function loadRealtime() {
  loading.value = true
  try {
    const data = await api.domainRealtime(500)
    items.value = (Array.isArray(data) ? data : []).map(mapDomainEntry)
  } catch {
    items.value = []
  } finally {
    loading.value = false
  }
}

// ─── 历史请求加载 ───
async function loadHistory() {
  histLoading.value = true
  try {
    const data = await api.domainHistory(500)
    histItems.value = (Array.isArray(data) ? data : []).map(mapDomainEntry)
  } catch {
    histItems.value = []
  } finally {
    histLoading.value = false
  }
}

// ─── 域名差量加载 ───
async function loadDelta() {
  deltaLoading.value = true
  try {
    // 默认时间范围：时间段1=最近1小时，时间段2=前1小时
    const now = Math.floor(Date.now() / 1000)
    let start1 = now - 3600
    let end1 = now
    let start2 = now - 7200
    let end2 = now - 3600

    if (deltaRange1.value && deltaRange1.value[0] && deltaRange1.value[1]) {
      start1 = Math.floor(new Date(deltaRange1.value[0]).getTime() / 1000)
      end1 = Math.floor(new Date(deltaRange1.value[1]).getTime() / 1000)
    }
    if (deltaRange2.value && deltaRange2.value[0] && deltaRange2.value[1]) {
      start2 = Math.floor(new Date(deltaRange2.value[0]).getTime() / 1000)
      end2 = Math.floor(new Date(deltaRange2.value[1]).getTime() / 1000)
    }

    const data = await api.domainDelta(start1, end1, start2, end2, 500)
    deltaItems.value = (Array.isArray(data) ? data : []).map(mapDeltaEntry)
  } catch {
    deltaItems.value = []
  } finally {
    deltaLoading.value = false
  }
}

function doSearch() {
  currentPage.value = 1
}

function resetSearch() {
  keyword.value = ''
  currentPage.value = 1
}

function doHistSearch() {
  histPage.value = 1
}

function resetHistSearch() {
  histSrcIpType.value = 'src'
  histSrcIp.value = ''
  histSrcPort.value = ''
  histDstIpType.value = 'dst'
  histDstIp.value = ''
  histDstPort.value = ''
  histDateRange1.value = null
  histIpVersion.value = 'ipv4'
  histSrcIsp.value = ''
  histDstIsp.value = ''
  histSrcRegion.value = ''
  histDstRegion.value = ''
  histDateRange2.value = null
  histLink.value = ''
  histDomainKeyword.value = ''
  histPage.value = 1
}

function doDeltaSearch() {
  deltaPage.value = 1
  loadDelta()
}

function resetDeltaSearch() {
  deltaSrcIpType.value = 'src'
  deltaSrcIp.value = ''
  deltaSrcPort.value = ''
  deltaDstIpType.value = 'dst'
  deltaDstIp.value = ''
  deltaDstPort.value = ''
  deltaRange1.value = null
  deltaIpVersion.value = 'ipv4'
  deltaSrcIsp.value = ''
  deltaDstIsp.value = ''
  deltaSrcRegion.value = ''
  deltaDstRegion.value = ''
  deltaRange2.value = null
  deltaLink.value = ''
  deltaDomainKeyword.value = ''
  deltaPage.value = 1
  loadDelta()
}

function onTabChange() {
  if (activeTab.value === 'realtime') {
    loadRealtime()
  } else if (activeTab.value === 'history') {
    loadHistory()
  } else if (activeTab.value === 'delta') {
    loadDelta()
  } else if (activeTab.value === 'trend') {
    loadTrend()
  }
}

function onRefreshChange() {
  if (timer) clearInterval(timer)
  if (refreshInterval.value > 0 && activeTab.value === 'realtime') {
    timer = setInterval(loadRealtime, refreshInterval.value * 1000)
  }
}

let timer: any = null
onMounted(() => {
  loadRealtime()
  if (refreshInterval.value > 0) {
    timer = setInterval(loadRealtime, refreshInterval.value * 1000)
  }
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  if (activeDomainChartInstance) {
    activeDomainChartInstance.dispose()
    activeDomainChartInstance = null
  }
  if (requestChartInstance) {
    requestChartInstance.dispose()
    requestChartInstance = null
  }
})

watch(activeTab, (val) => {
  if (timer) clearInterval(timer)
  if (val === 'realtime' && refreshInterval.value > 0) {
    timer = setInterval(loadRealtime, refreshInterval.value * 1000)
  }
})

// 窗口resize时重绘图表
window.addEventListener('resize', () => {
  if (activeDomainChartInstance) {
    activeDomainChartInstance.resize()
  }
  if (requestChartInstance) {
    requestChartInstance.resize()
  }
})
</script>

<style scoped>
.do-page {
  padding: 0 4px;
  height: 100%;
  display: flex;
  flex-direction: column;
}

.do-tabs {
  flex-shrink: 0;
  margin-bottom: 0;
}
.do-tabs :deep(.el-tabs__header) {
  margin-bottom: 0;
}
.do-tabs :deep(.el-tabs__nav-wrap::after) {
  height: 1px;
}

.do-realtime {
  flex: 1;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-top: none;
  border-radius: 0 0 6px 6px;
}

.do-toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 16px;
  border-bottom: 1px solid #ebeef5;
  flex-shrink: 0;
}
.do-refresh-label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: #606266;
  white-space: nowrap;
}

/* 筛选工具栏 - Flexbox 行布局 */
.do-filter-grid {
  flex-shrink: 0;
  border-bottom: 1px solid #ebeef5;
  background: #fafafa;
  padding: 10px 16px 8px;
}

.do-filter-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}
.do-filter-row:last-child {
  margin-bottom: 0;
}

.do-filter-item {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.do-filter-item label {
  font-size: 12px;
  color: #606266;
  white-space: nowrap;
  flex-shrink: 0;
}

.do-filter-item :deep(.el-input__wrapper),
.do-filter-item :deep(.el-select .el-input__wrapper) {
  border-radius: 3px;
}

.do-filter-spacer { flex: 1; }
.do-filter-right  { margin-left: auto; }

/* 搜索行 */
.do-filter-search {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-top: 8px;
  border-top: 1px solid #e8e8e8;
}

.do-table-wrap {
  flex: 1;
  overflow: hidden;
}

.do-pagination {
  padding: 10px 16px;
  border-top: 1px solid #ebeef5;
  flex-shrink: 0;
  display: flex;
  justify-content: flex-end;
}

.do-empty {
  padding: 40px 0;
}

.do-domain-link {
  color: #409eff;
  font-weight: 500;
}
.do-domain-link:hover {
  text-decoration: underline;
}

.do-location {
  font-size: 12px;
  color: #606266;
}

.do-ports {
  font-size: 12px;
  color: #409eff;
}

.do-placeholder {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #fff;
  border: 1px solid #e8e8e8;
  border-top: none;
  border-radius: 0 0 6px 6px;
  min-height: 400px;
}

/* 图表区域 */
.do-charts {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 16px;
  overflow: auto;
}

.do-charts-empty {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 400px;
}

.do-chart-placeholder {
  width: 100%;
  height: 300px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  background: #fafafa;
  border: 1px dashed #dcdfe6;
  border-radius: 4px;
}

.do-chart-placeholder-icon {
  margin-bottom: 12px;
  opacity: 0.5;
}

.do-chart-placeholder-text {
  font-size: 13px;
  color: #909399;
}

.do-chart-stats-placeholder {
  display: flex;
  gap: 16px;
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid #ebeef5;
}

.do-stat-badge-placeholder {
  font-size: 12px;
  padding: 2px 8px;
  border-radius: 3px;
  color: #c0c4cc;
  background: #f5f7fa;
}

.do-chart-card {
  background: #fff;
  border: 1px solid #e8e8e8;
  border-radius: 6px;
  padding: 16px;
}

.do-chart-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 12px;
}

.do-chart-body {
  width: 100%;
  height: 300px;
}

.do-chart-stats {
  display: flex;
  gap: 16px;
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid #ebeef5;
}

.do-stat-badge {
  font-size: 12px;
  padding: 2px 8px;
  border-radius: 3px;
  font-weight: 500;
}

.do-stat-max {
  background: #f0f9eb;
  color: #67c23a;
}

.do-stat-min {
  background: #fef0f0;
  color: #f56c6c;
}

.do-stat-avg {
  background: #ecf5ff;
  color: #409eff;
}
</style>
