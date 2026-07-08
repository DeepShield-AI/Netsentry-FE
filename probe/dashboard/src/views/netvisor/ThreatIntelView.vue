<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist" aria-label="威胁情报">
        <button v-for="tab in tabs" :key="tab.key" type="button" class="nv-tab" :class="{ active: activeTab === tab.key }" role="tab" :aria-selected="activeTab === tab.key" @click="activeTab = tab.key">{{ tab.label }}</button>
      </div>
    </div>
    <div class="nv-tabs-body">
      <!-- 情报概况 -->
      <div class="ti-panel" :class="{ active: activeTab === 'overview' }" data-ti-panel="overview" role="tabpanel">
        <div class="tio-page">
          <div class="tio-toolbar">
            <div class="tih-toolbar-row">
              <div class="tio-range-btns" role="group" aria-label="时间范围">
                <button type="button" class="tio-range-btn active" data-tio-range="day">日</button>
                <button type="button" class="tio-range-btn" data-tio-range="week">周</button>
                <button type="button" class="tio-range-btn" data-tio-range="month">月</button>
              </div>
              <div class="ou-toolbar-item"><span class="ou-toolbar-label">开始时间</span><input class="ou-toolbar-input tih-datetime" type="datetime-local" /></div>
              <div class="ou-toolbar-item"><span class="ou-toolbar-label">结束时间</span><input class="ou-toolbar-input tih-datetime" type="datetime-local" /></div>
              <div class="ou-toolbar-item"><span class="ou-toolbar-label">自动刷新</span>
                <select class="ou-toolbar-select"><option value="0" selected>不刷新</option><option value="10000">10 秒</option><option value="30000">30 秒</option></select>
              </div>
              <button type="button" class="ou-search-btn" title="刷新">刷新</button>
              <button type="button" class="secondary tio-reset-btn">重置</button>
            </div>
          </div>
          <section class="tio-section" style="margin-top:12px">
            <div class="tio-section-head"><h3 class="tio-section-title">情报源</h3><span class="tio-section-meta">共 0 类情报</span></div>
            <div class="ou-table-wrap tio-catalog-wrap">
              <table class="ou-table tim-table tio-catalog-table">
                <thead><tr><th class="col-idx">序号</th><th class="col-source">情报源</th><th class="col-type">情报类型</th><th class="col-metric">成员数量</th><th class="col-metric">时段命中</th><th class="col-metric">24h命中</th><th class="col-metric">累计命中</th></tr></thead>
                <tbody><tr><td colspan="7" class="ou-empty">无数据</td></tr></tbody>
              </table>
            </div>
          </section>
          <div class="tio-mid-grid">
            <section class="tio-section tio-chart-section">
              <div class="tio-section-head"><h3 class="tio-section-title">命中趋势</h3></div>
              <div class="tio-line-legend"></div>
              <div class="til-chart-body to-chart-block tio-trend-chart">
                <div class="to-chart-plot"><div class="to-chart-ylabels" aria-hidden="true"></div><svg class="to-chart-svg tio-trend-svg" aria-hidden="true"></svg><div class="to-chart-xlabels"></div></div>
              </div>
            </section>
            <section class="tio-section tio-chart-section tio-chart-section--pie">
              <div class="tio-section-head"><h3 class="tio-section-title">命中分布</h3></div>
              <div class="to-pie-wrap tio-pie-wrap"><svg class="to-pie-svg-ref" aria-hidden="true"></svg></div>
            </section>
          </div>
          <div class="tio-bottom-grid">
            <section class="tio-section">
              <div class="tio-section-head"><h3 class="tio-section-title">命中日志</h3><button type="button" class="link-btn tio-more-link">查看更多</button></div>
              <div class="ou-table-wrap tio-mini-table-wrap">
                <table class="ou-table til-table tio-mini-table">
                  <thead><tr><th class="col-idx">序号</th><th class="col-time">最新命中时间</th><th class="col-ip">源IP</th><th class="col-ip">目标IP</th><th class="col-proto">协议</th><th class="col-level">威胁等级</th><th class="col-ioc">IOC</th></tr></thead>
                  <tbody><tr><td colspan="7" class="ou-empty">无数据</td></tr></tbody>
                </table>
              </div>
            </section>
            <section class="tio-section">
              <div class="tio-section-head"><h3 class="tio-section-title">命中用户</h3><button type="button" class="link-btn tio-more-link">查看更多</button></div>
              <div class="ou-table-wrap tio-mini-table-wrap">
                <table class="ou-table til-table tio-mini-table">
                  <thead><tr><th class="col-idx">序号</th><th class="col-ip">用户 IP</th><th class="col-metric">命中次数</th></tr></thead>
                  <tbody><tr><td colspan="3" class="ou-empty">无数据</td></tr></tbody>
                </table>
              </div>
            </section>
          </div>
        </div>
      </div>

      <!-- 情报管理 -->
      <div class="ti-panel" :class="{ active: activeTab === 'manage' }" data-ti-panel="manage" role="tabpanel">
        <div class="ou-toolbar">
          <div class="ou-toolbar-item"><span class="ou-toolbar-label">配置探针</span><select class="ou-toolbar-select tim-probe-select"><option value="all" selected>全部探针</option></select></div>
          <div class="ou-toolbar-item"><span class="ou-toolbar-label">自动刷新</span><select class="ou-toolbar-select"><option value="0">不刷新</option><option value="5000">5 秒</option><option value="10000" selected>10 秒</option><option value="30000">30 秒</option></select></div>
          <div class="ou-toolbar-item"><span class="ou-toolbar-label">情报源</span><select class="ou-toolbar-select"><option value="all" selected>全部情报源</option><option value="maltrail">Maltrail</option><option value="ssl_blacklist">SSL Blacklist</option></select></div>
          <div class="ou-toolbar-item tim-search-item"><input class="ou-toolbar-input" type="search" placeholder="关键字搜索" /></div>
          <button type="button" class="ou-search-btn" title="搜索">搜索</button>
        </div>
        <div class="ou-table-wrap">
          <table class="ou-table tim-table">
            <thead><tr><th class="col-check"><input type="checkbox" aria-label="全选" /></th><th class="col-idx">序号</th><th class="col-type">情报类型</th><th class="col-source">情报源</th><th class="col-metric">成员数量</th><th class="col-metric">启用</th><th class="col-metric">命中次数</th><th class="col-metric">24h命中</th><th class="col-desc">说明</th></tr></thead>
            <tbody><tr><td colspan="9" class="ou-empty">无数据</td></tr></tbody>
          </table>
        </div>
        <div class="ou-footer"><div class="ou-footer-left"><span>共 0 条</span></div></div>
      </div>

      <!-- 白名单 -->
      <div class="ti-panel" :class="{ active: activeTab === 'whitelist' }" data-ti-panel="whitelist" role="tabpanel">
        <div class="ou-toolbar tiw-toolbar">
          <div class="ou-toolbar-item tiw-search"><input class="ou-toolbar-input" type="search" placeholder="关键字搜索" disabled /><button type="button" class="ou-search-btn" disabled title="暂未开放">搜索</button></div>
          <div class="tiw-toolbar-actions">
            <button type="button" class="link-btn tiw-action-btn" disabled title="暂未开放">+ 添加</button>
            <button type="button" class="link-btn tiw-action-btn" disabled title="暂未开放">删除</button>
            <button type="button" class="link-btn tiw-action-btn" disabled title="暂未开放">导入</button>
            <button type="button" class="link-btn tiw-action-btn" disabled title="暂未开放">导出</button>
          </div>
        </div>
        <div class="ou-table-wrap">
          <table class="ou-table tim-table tiw-table">
            <thead><tr><th class="col-check"><input type="checkbox" aria-label="全选" disabled /></th><th class="col-idx">序号</th><th class="col-object">白名单对象</th><th class="col-actions">操作</th></tr></thead>
            <tbody><tr><td colspan="4" class="ou-empty">无数据</td></tr></tbody>
          </table>
        </div>
        <div class="ou-footer ou-footer-td">
          <div class="ou-footer-left"></div>
          <div class="ou-footer-right">
            <div class="ou-pager ou-pager-static"><button type="button" class="ou-page-btn" disabled>‹</button><button type="button" class="ou-page-btn active" disabled>1</button><button type="button" class="ou-page-btn" disabled>›</button></div>
            <span>共 0 条</span>
          </div>
        </div>
      </div>

      <!-- 命中用户 -->
      <div class="ti-panel" :class="{ active: activeTab === 'hit-users' }" data-ti-panel="hit-users" role="tabpanel">
        <div class="tih-toolbar tiu-toolbar">
          <div class="tih-toolbar-row">
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">用户 IP</span><input class="ou-toolbar-input tih-input-sm" type="text" placeholder="任意" /></div>
            <div class="ou-toolbar-item tih-grow"><span class="ou-toolbar-label">关键字</span><input class="ou-toolbar-input" type="search" placeholder="IOC / 域名 / IP" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">情报源</span><select class="ou-toolbar-select"><option value="all" selected>任意</option><option value="maltrail">Maltrail</option><option value="ssl_blacklist">SSL Blacklist</option></select></div>
          </div>
          <div class="tih-toolbar-row">
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">开始时间</span><input class="ou-toolbar-input tih-datetime" type="datetime-local" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">结束时间</span><input class="ou-toolbar-input tih-datetime" type="datetime-local" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">自动刷新</span><select class="ou-toolbar-select"><option value="0" selected>不刷新</option><option value="10000">10 秒</option><option value="30000">30 秒</option></select></div>
            <button type="button" class="ou-search-btn" title="搜索">搜索</button>
            <button type="button" class="secondary ou-act-btn">重置</button>
          </div>
        </div>
        <div class="ou-table-wrap">
          <table class="ou-table til-table tiu-table">
            <thead><tr><th class="col-idx">序号</th><th class="col-ip">用户</th><th class="col-metric">命中次数</th><th class="col-metric">命中条数</th><th class="col-time">最近命中</th><th class="col-probe">探针</th></tr></thead>
            <tbody><tr><td colspan="6" class="ou-empty">无数据</td></tr></tbody>
          </table>
        </div>
        <div class="ou-footer"><div class="ou-footer-left"><span>共 0 个用户</span></div><div class="ou-pager"></div></div>
      </div>

      <!-- 命中日志 -->
      <div class="ti-panel" :class="{ active: activeTab === 'hit-logs' }" data-ti-panel="hit-logs" role="tabpanel">
        <div class="til-toolbar til-toolbar-global">
          <div class="til-toolbar-row">
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">开始时间</span><input class="ou-toolbar-input til-datetime" type="datetime-local" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">结束时间</span><input class="ou-toolbar-input til-datetime" type="datetime-local" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">自动刷新</span><select class="ou-toolbar-select"><option value="0" selected>不刷新</option><option value="10000">10 秒</option><option value="30000">30 秒</option></select></div>
            <button type="button" class="ou-search-btn" title="刷新">刷新</button>
            <button type="button" class="secondary ou-act-btn">重置</button>
          </div>
        </div>
        <div class="til-view til-view-active">
          <div class="til-chart-card">
            <div class="til-chart-head"><span class="til-chart-title">全部情报源 · 命中趋势</span><span class="til-chart-unit">(命中次数)</span></div>
            <div class="til-chart-body to-chart-block">
              <div class="to-chart-plot"><div class="to-chart-ylabels" aria-hidden="true"></div><svg class="to-chart-svg" aria-hidden="true"></svg><div class="to-chart-xlabels"></div></div>
            </div>
          </div>
          <div class="ou-table-wrap">
            <table class="ou-table tim-table">
              <thead><tr><th class="col-idx">序号</th><th class="col-type">情报源</th><th class="col-metric">所选时段命中</th><th class="col-metric">24h命中次数</th><th class="col-metric">累计命中次数</th><th class="col-desc">说明</th><th class="col-action">操作</th></tr></thead>
              <tbody><tr><td colspan="7" class="ou-empty">无数据</td></tr></tbody>
            </table>
          </div>
          <div class="ou-footer"><div class="ou-footer-left"><span>共 0 条</span></div></div>
        </div>
      </div>

      <!-- 历史命中 -->
      <div class="ti-panel" :class="{ active: activeTab === 'history' }" data-ti-panel="history" role="tabpanel">
        <div class="tih-toolbar">
          <div class="tih-toolbar-row">
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">源IP</span><input class="ou-toolbar-input tih-input-sm" type="text" placeholder="任意" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">目标IP</span><input class="ou-toolbar-input tih-input-sm" type="text" placeholder="任意" /></div>
            <div class="ou-toolbar-item tih-grow"><span class="ou-toolbar-label">关键字</span><input class="ou-toolbar-input" type="search" placeholder="IOC / 域名 / IP" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">情报源</span><select class="ou-toolbar-select"><option value="all" selected>任意</option><option value="maltrail">Maltrail</option><option value="ssl_blacklist">SSL Blacklist</option></select></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">情报类型</span><select class="ou-toolbar-select tih-select-wide"><option value="" selected>任意</option></select></div>
          </div>
          <div class="tih-toolbar-row">
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">威胁等级</span><select class="ou-toolbar-select"><option value="" selected>任意</option><option value="critical">高</option><option value="warning">中</option><option value="info">低</option></select></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">IP 类型</span><select class="ou-toolbar-select"><option value="all" selected>IPv4 / IPv6</option><option value="ipv4">IPv4</option><option value="ipv6">IPv6</option></select></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">开始时间</span><input class="ou-toolbar-input tih-datetime" type="datetime-local" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">结束时间</span><input class="ou-toolbar-input tih-datetime" type="datetime-local" /></div>
            <div class="ou-toolbar-item"><span class="ou-toolbar-label">自动刷新</span><select class="ou-toolbar-select"><option value="0" selected>不刷新</option><option value="10000">10 秒</option><option value="30000">30 秒</option></select></div>
            <button type="button" class="ou-search-btn" title="搜索">搜索</button>
            <button type="button" class="secondary ou-act-btn">重置</button>
          </div>
        </div>
        <div class="ou-table-wrap">
          <table class="ou-table til-table tih-table">
            <thead><tr><th class="col-check"><input type="checkbox" aria-label="全选" /></th><th class="col-time">最新命中时间</th><th class="col-ip">源IP</th><th class="col-ip">目标IP</th><th class="col-proto">协议</th><th class="col-source">情报源</th><th class="col-probe">探针</th><th class="col-level">威胁等级</th><th class="col-type">情报类型</th><th class="col-family">恶意家族</th><th class="col-ioc">IOC</th><th class="col-metric">命中次数</th><th class="col-actions">操作</th></tr></thead>
            <tbody>
              <tr v-if="!historyRows.length"><td colspan="13" class="ou-empty">无数据</td></tr>
              <tr v-for="(r,i) in historyRows" :key="i"><td class="col-check"><input type="checkbox" /></td><td>{{ r.ts }}</td><td>{{ r.srcIp }}</td><td>{{ r.dstIp }}</td><td>{{ r.proto }}</td><td>{{ r.source }}</td><td>—</td><td><span class="ti-level" :class="'ti-level-'+r.level">{{ r.level }}</span></td><td>{{ r.type }}</td><td>{{ r.family }}</td><td><span class="ti-ioc">{{ r.ioc }}</span></td><td>{{ r.count }}</td><td>—</td></tr>
            </tbody>
          </table>
        </div>
        <div class="ou-footer"><div class="ou-footer-left"><span>共 {{ historyCount }} 条</span></div><div class="ou-pager"></div></div>
      </div>

      <!-- 数据诊断 -->
      <div class="ti-panel" :class="{ active: activeTab === 'data-diagnosis' }" data-ti-panel="data-diagnosis" role="tabpanel">
        <div class="tid-page">
          <div class="tdh-filters tid-filters">
            <div class="tdh-filter-row">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">MAC</span><input class="ou-toolbar-input tid-filter-input" type="text" placeholder="" disabled /></label>
              <label class="tdh-filter-field"><select class="ou-toolbar-select" disabled><option selected>源IP</option></select><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="任意IP" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">源端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="80 / 8000-8080" disabled /></label>
              <label class="tdh-filter-field"><select class="ou-toolbar-select" disabled><option selected>目标IP</option></select><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="任意IP" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">目标端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="80 / 8000-8080" disabled /></label>
              <div class="tdh-filter-field tdh-ip-version" role="group"><div class="tio-range-btns"><button type="button" class="tio-range-btn active" disabled>IPv4</button><button type="button" class="tio-range-btn" disabled>IPv6</button></div></div>
            </div>
            <div class="tdh-filter-row">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">关键字</span><input class="ou-toolbar-input tid-filter-input" type="text" placeholder="" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">情报源</span><select class="ou-toolbar-select" disabled><option selected>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">情报类型</span><select class="ou-toolbar-select tid-select-wide" disabled><option selected>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">威胁等级</span><select class="ou-toolbar-select" disabled><option selected>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">用户账号</span><input class="ou-toolbar-input tid-filter-input" type="text" placeholder="" disabled /></label>
            </div>
            <div class="tdh-filter-row tdh-filter-row-actions">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">链路</span><select class="ou-toolbar-select" disabled><option selected>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">条件关系</span><select class="ou-toolbar-select" disabled><option selected>与</option><option>或</option></select></label>
              <label class="tdh-filter-field tdh-filter-time"><span class="ou-toolbar-label">时间范围</span><input class="ou-toolbar-input tdh-time-range" type="text" value="— - —" disabled /></label>
              <button type="button" class="ou-search-btn" disabled>搜索</button>
              <button type="button" class="secondary td-reset-btn" disabled>重置</button>
              <button type="button" class="link-btn tid-export-btn" disabled>⬇ 导出</button>
            </div>
          </div>
          <div class="tid-scroll">
            <div class="tid-mid-grid">
              <section class="tid-chart-panel">
                <div class="tid-chart-head">
                  <div class="tid-legend" aria-hidden="true">
                    <span class="tid-legend-item"><i class="tid-legend-dot" style="background:#b8e0a8"></i>流氓推广</span>
                    <span class="tid-legend-item"><i class="tid-legend-dot" style="background:#91cc75"></i>远控木马</span>
                    <span class="tid-legend-item"><i class="tid-legend-dot" style="background:#9a60b4"></i>APT活动</span>
                    <span class="tid-legend-item"><i class="tid-legend-dot" style="background:#ee6666"></i>网络蠕虫</span>
                    <span class="tid-legend-item"><i class="tid-legend-dot" style="background:#73c0de"></i>其他</span>
                  </div>
                </div>
                <div class="tid-chart-body tid-chart-body-stack"><span class="tid-yunit">次数</span><div class="to-chart-plot tid-chart-plot"><div class="to-chart-ylabels" aria-hidden="true"></div><svg class="to-chart-svg" aria-hidden="true"></svg><div class="to-chart-xlabels"></div></div></div>
                <div class="dtt-chart-stats"><span class="dtt-stat"><i class="dtt-stat-badge max">MAX</i>最大值 <strong>—</strong></span><span class="dtt-stat"><i class="dtt-stat-badge min">MIN</i>最小值 <strong>—</strong></span><span class="dtt-stat"><i class="dtt-stat-badge avg">AVG</i>平均值 <strong>—</strong></span></div>
              </section>
              <section class="tid-chart-panel tid-chart-panel-pie">
                <div class="tid-chart-body tid-chart-body-pie"><div class="to-pie-wrap tid-pie-wrap"><svg class="to-pie-svg-ref" aria-hidden="true"></svg></div></div>
              </section>
            </div>
            <div class="tid-bottom-grid">
              <section class="tid-mini-panel" v-for="mini in ['源IP','目标IP','IOC']" :key="mini">
                <div class="tid-mini-head"><h3 class="tid-mini-title">{{ mini }}</h3><button type="button" class="tid-expand-btn" disabled title="展开">⛶</button></div>
                <div class="ou-table-wrap tid-mini-table-wrap">
                  <table class="ou-table til-table tid-mini-table">
                    <thead><tr><th class="col-idx">序号</th><th class="col-ip">{{ mini }}</th><th class="col-metric">命中次数</th></tr></thead>
                    <tbody><tr><td colspan="3" class="ou-empty">无数据</td></tr></tbody>
                  </table>
                </div>
              </section>
            </div>
          </div>
        </div>
      </div>

      <!-- IP统计 -->
      <div class="ti-panel" :class="{ active: activeTab === 'ip-stats' }" data-ti-panel="ip-stats" role="tabpanel">
        <div class="tis-page">
          <div class="tdh-filters tis-filters">
            <div class="tdh-filter-row">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">MAC</span><input class="ou-toolbar-input tis-filter-input" type="text" placeholder="" disabled /></label>
              <label class="tdh-filter-field"><select class="ou-toolbar-select" disabled><option selected>源IP</option></select><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="任意IP" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">源端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="80 / 8000-8080" disabled /></label>
              <label class="tdh-filter-field"><select class="ou-toolbar-select" disabled><option selected>目标IP</option></select><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="任意IP" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">目标端口</span><input class="ou-toolbar-input tdh-filter-input" type="text" placeholder="80 / 8000-8080" disabled /></label>
              <div class="tdh-filter-field tdh-ip-version" role="group"><div class="tio-range-btns"><button type="button" class="tio-range-btn active" disabled>IPv4</button><button type="button" class="tio-range-btn" disabled>IPv6</button></div></div>
            </div>
            <div class="tdh-filter-row">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">关键字</span><input class="ou-toolbar-input tis-filter-input" type="text" placeholder="" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">情报源</span><select class="ou-toolbar-select" disabled><option selected>请选择</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">情报类型</span><input class="ou-toolbar-input tis-filter-input" type="text" placeholder="" disabled /></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">威胁等级</span><select class="ou-toolbar-select" disabled><option selected>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">用户账号</span><input class="ou-toolbar-input tis-filter-input" type="text" placeholder="" disabled /></label>
            </div>
            <div class="tdh-filter-row tdh-filter-row-actions">
              <label class="tdh-filter-field"><span class="ou-toolbar-label">链路</span><select class="ou-toolbar-select" disabled><option selected>任意</option></select></label>
              <label class="tdh-filter-field"><span class="ou-toolbar-label">条件关系</span><select class="ou-toolbar-select" disabled><option selected>与</option><option>或</option></select></label>
              <label class="tdh-filter-field tdh-filter-time"><span class="ou-toolbar-label">时间范围</span><input class="ou-toolbar-input tdh-time-range" type="text" value="— - —" disabled /></label>
              <button type="button" class="ou-search-btn" disabled>搜索</button>
              <button type="button" class="secondary td-reset-btn" disabled>重置</button>
              <div class="tdh-filter-field tis-filter-tools"><button type="button" class="td-icon-btn" disabled title="导出">⬇</button><button type="button" class="td-icon-btn" disabled title="列设置">☰</button></div>
            </div>
          </div>
          <div class="ou-table-wrap tis-table-wrap">
            <table class="ou-table til-table tis-table">
              <thead><tr><th class="col-idx">序号</th><th class="col-src-endpoint">源IP:端口</th><th class="col-metric">命中次数</th><th class="col-account">用户账号</th><th class="col-dst-endpoint">目标IP:端口</th><th class="col-ports">目标端口</th><th class="col-source">情报源</th><th class="col-types">情报类型</th><th class="col-ioc">IOC</th><th class="col-level">威胁等级</th></tr></thead>
              <tbody><tr><td colspan="10" class="ou-empty">无数据</td></tr></tbody>
            </table>
          </div>
          <div class="ou-footer ou-footer-td">
            <div class="ou-footer-left"><div class="ou-pager ou-pager-static"><button type="button" class="ou-page-btn" disabled>‹</button><button type="button" class="ou-page-btn active" disabled>1</button><button type="button" class="ou-page-btn" disabled>›</button></div><span>共 0 条</span></div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, watch } from 'vue'

const activeTab = ref('overview')
const tabs = [
  { key: 'overview', label: '情报概况' },
  { key: 'manage', label: '情报管理' },
  { key: 'whitelist', label: '白名单' },
  { key: 'hit-users', label: '命中用户' },
  { key: 'hit-logs', label: '命中日志' },
  { key: 'history', label: '历史命中' },
  { key: 'data-diagnosis', label: '数据诊断' },
  { key: 'ip-stats', label: 'IP统计' },
]

const historyRows = ref<any[]>([])
const historyCount = ref(0)
let timer: ReturnType<typeof setInterval>|null = null

async function fetchAlerts() {
  try {
    const r = await fetch('/recent/alerts')
    if (!r.ok) return
    const d = await r.json()
    historyCount.value = d.count || 0
    historyRows.value = (d.items || []).map((a: any) => ({
      ts: a.timestamp?.slice(0,19)?.replace('T',' ') || '—',
      srcIp: a.five_tuple?.src_ip || '—',
      dstIp: a.five_tuple?.dst_ip || '—',
      proto: a.five_tuple?.protocol || '—',
      source: a.rule_type || '—',
      level: a.alert_level || 'info',
      type: a.rule_name || '—',
      family: '—',
      ioc: a.details?.slice(0,40) || '—',
      count: 1,
    }))
  } catch(e) {}
}

watch(activeTab, () => { if(activeTab.value === 'history') fetchAlerts() })
onMounted(() => { fetchAlerts(); timer = setInterval(fetchAlerts, 10000) })
onBeforeUnmount(() => { if(timer) clearInterval(timer) })
</script>

<style scoped>
.nv-border-card { display:flex; flex-direction:column; height:100%; min-height:0; border:1px solid #e4e7ed; border-radius:4px; background:#fff; overflow:hidden; }
.nv-tabs-header { flex-shrink:0; padding:0 16px; border-bottom:1px solid #e4e7ed; background:#fafafa; }
.nv-tabs-nav { display:flex; gap:0; }
.nv-tab { position:relative; padding:12px 20px; border:none; background:transparent; font-size:14px; font-weight:600; color:#606266; cursor:pointer; white-space:nowrap; }
.nv-tab.active { color:#409eff; }
.nv-tab.active::after { content:''; position:absolute; bottom:0; left:20px; right:20px; height:2px; background:#409eff; border-radius:1px 1px 0 0; }
.nv-tabs-body { flex:1; min-height:0; display:flex; flex-direction:column; overflow:hidden; }

/* Panel visibility */
.ti-panel { flex:1; min-height:0; display:none; flex-direction:column; }
.ti-panel.active { display:flex; }

/* Toolbar common */
.ou-toolbar { display:flex; flex-wrap:wrap; align-items:center; gap:8px 12px; padding:10px 15px; border-bottom:1px solid #ebeef5; }
.ou-toolbar-item { display:inline-flex; align-items:center; gap:6px; }
.ou-toolbar-label { font-size:13px; color:#606266; white-space:nowrap; }
.ou-toolbar-input { height:30px; padding:0 8px; border:1px solid #dcdfe6; border-radius:4px; font-size:13px; color:#303133; }
.ou-toolbar-select { height:30px; padding:0 6px; border:1px solid #dcdfe6; border-radius:4px; font-size:13px; color:#303133; background:#fff; }
.ou-search-btn { height:30px; padding:0 14px; border:1px solid #409eff; border-radius:4px; background:#409eff; color:#fff; font-size:13px; font-weight:500; cursor:pointer; }
.ou-search-btn:disabled { opacity:.55; cursor:not-allowed; }
.secondary { height:30px; padding:0 14px; border:1px solid #dcdfe6; border-radius:4px; background:#fff; color:#606266; font-size:13px; cursor:pointer; }
.secondary:disabled { opacity:.55; cursor:not-allowed; }

/* Table common */
.ou-table-wrap { flex:1; min-height:0; overflow:auto; }
.ou-table { width:100%; border-collapse:collapse; font-size:13px; }
.ou-table th { background:#fafbfc; border-bottom:1px solid #ebeef5; padding:8px 10px; text-align:left; font-weight:600; color:#606266; white-space:nowrap; font-size:12px; }
.ou-table td { border-bottom:1px solid #f0f2f5; padding:8px 10px; color:#303133; }
.ou-empty { text-align:center; color:#909399; padding:32px 10px !important; }
.ou-num { text-align:right; font-variant-numeric:tabular-nums; }
.col-idx { width:52px; text-align:center; }
.col-check { width:42px; text-align:center; }
.col-metric { width:100px; text-align:right; }
.col-time { min-width:140px; }
.col-ip { min-width:100px; }
.col-ioc { min-width:120px; }
.col-proto { width:60px; }
.col-level { width:80px; }
.col-source { width:120px; min-width:120px; }

/* Footer / pager */
.ou-footer { display:flex; align-items:center; justify-content:space-between; gap:12px; padding:8px 14px; border-top:1px solid #ebeef5; font-size:12px; color:#606266; flex-shrink:0; }
.ou-footer-td { flex-shrink:0; }
.ou-footer-left { display:flex; align-items:center; gap:10px; }
.ou-footer-right { display:flex; align-items:center; gap:10px; }
.ou-pager { display:inline-flex; align-items:center; gap:4px; }
.ou-page-btn { min-width:28px; height:28px; padding:0 6px; border:1px solid #dcdfe6; border-radius:3px; background:#fff; color:#303133; font-size:12px; cursor:pointer; }
.ou-page-btn.active { background:#409eff; color:#fff; border-color:#409eff; }
.ou-page-btn:disabled { opacity:.5; cursor:not-allowed; }
.link-btn { padding:0; border:none; background:none; color:#409eff; cursor:pointer; font-size:13px; font-weight:500; }
.link-btn:disabled { opacity:.55; cursor:not-allowed; }

/* TIO - 情报概况 */
.tio-page { flex:1; min-height:0; display:flex; flex-direction:column; overflow:auto; background:#f5f7fa; }
.tio-toolbar { flex-shrink:0; padding:10px 15px; background:#fff; border-bottom:1px solid #ebeef5; }
.tih-toolbar-row { display:flex; flex-wrap:wrap; align-items:center; gap:8px 12px; }
.tio-range-btns { display:inline-flex; border:1px solid #dcdfe6; border-radius:4px; overflow:hidden; }
.tio-range-btn { padding:6px 14px; border:none; background:#fff; color:#303133; font-size:13px; cursor:pointer; }
.tio-range-btn + .tio-range-btn { border-left:1px solid #dcdfe6; }
.tio-range-btn.active { background:#409eff; color:#fff; }
.tio-range-btn:disabled { opacity:.55; cursor:not-allowed; }
.tio-reset-btn { height:30px; padding:0 14px; border:1px solid #dcdfe6; border-radius:4px; background:#fff; color:#606266; font-size:13px; cursor:pointer; }
.tih-datetime { width:170px; }
.tio-section { background:#fff; border:1px solid #ebeef5; border-radius:4px; margin:0 12px 12px; padding:12px 14px 14px; }
.tio-section-head { display:flex; align-items:center; justify-content:space-between; gap:12px; margin-bottom:10px; }
.tio-section-title { margin:0; font-size:14px; font-weight:700; color:#303133; }
.tio-section-meta { font-size:12px; color:#909399; }
.tio-catalog-wrap { max-height:220px; margin:0 -2px; }
.tio-mid-grid, .tio-bottom-grid { display:grid; gap:12px; padding:0 12px 12px; align-items:stretch; }
.tio-mid-grid { grid-template-columns:minmax(0,1.72fr) minmax(260px,0.88fr); }
.tio-bottom-grid { grid-template-columns:minmax(0,1.72fr) minmax(260px,0.88fr); }
.tio-mid-grid .tio-section, .tio-bottom-grid .tio-section { margin:0; height:100%; box-sizing:border-box; }
.tio-chart-section { min-height:280px; display:flex; flex-direction:column; }
.tio-chart-section--pie { overflow:visible; min-height:0; padding-bottom:8px; }
.tio-trend-chart { height:196px; overflow:hidden; }
.tio-pie-wrap { height:248px; display:flex; align-items:center; justify-content:center; }
.tio-line-legend { display:flex; flex-wrap:wrap; gap:8px 14px; margin-bottom:8px; font-size:12px; color:#606266; }
.tio-mini-table-wrap { max-height:240px; }
.tio-more-link { font-size:13px; padding:0; border:none; background:none; color:#409eff; cursor:pointer; font-weight:500; }

/* TIM - 情报管理 */
.tim-search-item { flex:1; min-width:160px; }
.tim-search-item .ou-toolbar-input { width:100%; min-width:180px; }
.tim-table .col-type { min-width:180px; }
.tim-table .col-desc { min-width:220px; }
.tim-probe-select { min-width:200px; max-width:280px; }

/* TIW - 白名单 */
.tiw-toolbar { justify-content:space-between; gap:12px 16px; }
.tiw-search { flex:0 1 360px; min-width:0; }
.tiw-search .ou-toolbar-input { flex:1; min-width:160px; }
.tiw-toolbar-actions { display:flex; align-items:center; flex-wrap:wrap; justify-content:flex-end; gap:4px 18px; margin-left:auto; }
.tiw-action-btn { padding:0; border:none; background:none; font-size:13px; font-weight:500; color:#409eff; cursor:pointer; white-space:nowrap; }
.tiw-action-btn:disabled { opacity:.55; cursor:not-allowed; }
.tiw-table .col-object { min-width:240px; }
.tiw-table .col-actions { width:120px; text-align:center; }

/* TIU - 命中用户 */
.tiu-toolbar { padding:10px 15px; border-bottom:1px solid #ebeef5; }
.tih-toolbar { padding:10px 15px; border-bottom:1px solid #ebeef5; }
.tih-input-sm { width:120px; }
.tih-grow { flex:1; }
.tih-select-wide { min-width:160px; }

/* TIL - 命中日志 */
.til-toolbar { padding:10px 15px; border-bottom:1px solid #ebeef5; }
.til-toolbar-global { border-bottom:1px solid #ebeef5; }
.til-toolbar-row { display:flex; flex-wrap:wrap; align-items:center; gap:8px 12px; }
.til-view { flex:1; min-height:0; overflow:auto; }
.til-view-active { display:flex; flex-direction:column; }
.til-chart-card { background:#fff; border:1px solid #ebeef5; border-radius:4px; margin:12px; padding:12px; }
.til-chart-head { display:flex; align-items:baseline; gap:8px; margin-bottom:8px; }
.til-chart-title { font-size:14px; font-weight:700; color:#303133; }
.til-chart-unit { font-size:12px; color:#909399; }
.til-chart-body { height:160px; }
.to-chart-block { overflow:hidden; }
.to-chart-plot { display:grid; grid-template-columns:42px minmax(0,1fr); grid-template-rows:minmax(0,1fr) 28px; height:100%; }
.to-chart-ylabels { grid-column:1; grid-row:1; }
.to-chart-svg { grid-column:2; grid-row:1; width:100%; height:100%; }
.to-chart-xlabels { grid-column:2; grid-row:2; border-top:1px solid #c8ccd0; }
.to-pie-wrap { display:flex; align-items:center; justify-content:center; }
.to-pie-svg-ref { display:block; width:100%; }
.til-datetime { width:170px; }

/* TID - 数据诊断 */
.tid-page { flex:1; min-height:0; display:flex; flex-direction:column; overflow:hidden; background:#f5f7fa; }
.tdh-filters { padding:10px 15px; background:#fff; border-bottom:1px solid #ebeef5; }
.tdh-filter-row { display:flex; flex-wrap:wrap; align-items:center; gap:8px 12px; margin-bottom:6px; }
.tdh-filter-row:last-child { margin-bottom:0; }
.tdh-filter-row-actions { margin-top:2px; }
.tdh-filter-field { display:inline-flex; align-items:center; gap:6px; }
.tdh-filter-input { width:140px; }
.tdh-filter-time { flex:1; min-width:200px; }
.tdh-time-range { width:100%; min-width:260px; }
.tdh-ip-version { margin-left:auto; }
.td-reset-btn { height:30px; padding:0 14px; border:1px solid #dcdfe6; border-radius:4px; background:#fff; color:#606266; font-size:13px; cursor:pointer; }
.td-reset-btn:disabled { opacity:.55; cursor:not-allowed; }
.td-icon-btn { width:30px; height:30px; border:1px solid #dcdfe6; border-radius:4px; background:#fff; color:#606266; font-size:14px; cursor:pointer; display:inline-flex; align-items:center; justify-content:center; }
.td-icon-btn:disabled { opacity:.55; cursor:not-allowed; }
.tid-scroll { flex:1; min-height:0; overflow:auto; padding-bottom:12px; }
.tid-mid-grid { display:grid; grid-template-columns:minmax(0,1.72fr) minmax(260px,0.88fr); gap:12px; padding:12px 12px 0; align-items:stretch; }
.tid-chart-panel { background:#fff; border:1px solid #ebeef5; border-radius:4px; min-width:0; display:flex; flex-direction:column; }
.tid-chart-head { padding:10px 12px 0; }
.tid-legend { display:flex; flex-wrap:wrap; gap:8px 14px; font-size:12px; color:#606266; }
.tid-legend-item { display:inline-flex; align-items:center; gap:6px; }
.tid-legend-dot { width:10px; height:10px; border-radius:2px; flex-shrink:0; font-style:normal; display:inline-block; }
.tid-chart-body-stack { position:relative; padding:0 8px 4px 6px; }
.tid-yunit { position:absolute; left:6px; top:0; z-index:1; font-size:11px; font-weight:600; color:#909399; pointer-events:none; }
.tid-chart-panel-pie { overflow:visible; justify-content:center; }
.tid-chart-body-pie { flex:1; display:flex; align-items:center; justify-content:center; min-height:290px; padding:8px 6px; }
.tid-pie-wrap { width:100%; height:280px; }
.dtt-chart-stats { display:flex; gap:16px; padding:6px 12px 10px; font-size:12px; color:#606266; }
.dtt-stat { display:inline-flex; align-items:center; gap:4px; }
.dtt-stat-badge { display:inline-block; padding:1px 5px; border-radius:2px; font-size:10px; font-weight:700; font-style:normal; color:#fff; margin-right:2px; }
.dtt-stat-badge.max { background:#ee6666; }
.dtt-stat-badge.min { background:#5470c6; }
.dtt-stat-badge.avg { background:#91cc75; }
.tid-bottom-grid { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:12px; padding:12px; align-items:stretch; }
.tid-mini-panel { background:#fff; border:1px solid #ebeef5; border-radius:4px; min-width:0; display:flex; flex-direction:column; }
.tid-mini-head { display:flex; align-items:center; justify-content:space-between; gap:8px; padding:10px 12px 8px; border-bottom:1px solid #f0f2f5; }
.tid-mini-title { margin:0; font-size:14px; font-weight:700; color:#303133; }
.tid-expand-btn { padding:2px 6px; border:1px solid #dcdfe6; border-radius:3px; background:#fff; color:#909399; font-size:14px; line-height:1; cursor:pointer; }
.tid-expand-btn:disabled { opacity:.5; cursor:not-allowed; }
.tid-mini-table-wrap { flex:1; min-height:0; max-height:220px; }
.tid-export-btn { margin-left:auto; padding:0; border:none; background:none; font-size:13px; font-weight:500; color:#409eff; white-space:nowrap; }
.tid-export-btn:disabled { opacity:.55; cursor:not-allowed; }

/* TIS - IP统计 */
.tis-page { flex:1; min-height:0; display:flex; flex-direction:column; overflow:hidden; background:#f5f7fa; }
.tis-filters .tis-filter-input { width:120px; }
.tis-table-wrap { flex:1; min-height:0; overflow:auto; margin:0 12px; background:#fff; border:1px solid #ebeef5; border-radius:4px; }
.tis-filter-tools { display:inline-flex; gap:4px; margin-left:auto; }

/* Responsive */
@media (max-width:1200px) {
  .tio-mid-grid, .tio-bottom-grid, .tid-mid-grid, .tid-bottom-grid { grid-template-columns:1fr; }
}
</style>
