<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist">
        <button type="button" class="nv-tab active" role="tab" aria-selected="true">流量概况</button>
      </div>
    </div>
    <div class="nv-tabs-body">
      <div class="to-dashboard-scroll">
        <div class="to-dashboard">
          <!-- 4 张统计卡 -->
          <div class="to-summary-row-5">
            <div class="to-stat-card-v2 to-stat-v2-traffic">
              <div class="to-stat-v2-icon to-stat-v2-icon-traffic" aria-hidden="true">
                <svg viewBox="0 0 24 24" focusable="false"><path d="M12 2.5c-3.2 3.8-5.5 6.8-5.5 10.2a5.5 5.5 0 1 0 11 0c0-3.4-2.3-6.4-5.5-10.2z" fill="currentColor"/></svg>
              </div>
              <div class="to-stat-v2-body">
                <div class="to-stat-v2-metric">
                  <span class="to-stat-v2-key">上行</span>
                  <span class="to-stat-v2-val" id="toUpstream">&mdash;</span>
                </div>
                <div class="to-stat-v2-metric">
                  <span class="to-stat-v2-key">下行</span>
                  <span class="to-stat-v2-val" id="toDownstream">&mdash;</span>
                </div>
              </div>
            </div>
            <div class="to-stat-card-v2 to-stat-v2-conn">
              <div class="to-stat-v2-icon to-stat-v2-icon-conn" aria-hidden="true">
                <svg viewBox="0 0 24 24" focusable="false">
                  <circle cx="6" cy="12" r="2.5" fill="currentColor"/>
                  <circle cx="18" cy="6" r="2.5" fill="currentColor"/>
                  <circle cx="18" cy="18" r="2.5" fill="currentColor"/>
                  <path d="M8.5 11.2 15.2 7.2M8.5 12.8l6.7 4" stroke="currentColor" stroke-width="1.6" fill="none" stroke-linecap="round"/>
                </svg>
              </div>
              <div class="to-stat-v2-body">
                <div class="to-stat-v2-metric to-stat-v2-metric-main">
                  <span class="to-stat-v2-key">连接数</span>
                  <span class="to-stat-v2-val to-stat-v2-val-lg" id="toConnValue">&mdash;</span>
                </div>
                <div class="to-stat-v2-subgrid">
                  <div class="to-stat-v2-sub"><span>TCP</span><strong id="toConnTcp">&mdash;</strong></div>
                  <div class="to-stat-v2-sub"><span>UDP</span><strong id="toConnUdp">&mdash;</strong></div>
                  <div class="to-stat-v2-sub"><span>ICMP</span><strong id="toConnIcmp">&mdash;</strong></div>
                </div>
              </div>
            </div>
            <div class="to-stat-card-v2 to-stat-v2-users">
              <div class="to-stat-v2-icon to-stat-v2-icon-user" aria-hidden="true">
                <svg viewBox="0 0 24 24" focusable="false">
                  <circle cx="12" cy="8" r="3.5" fill="currentColor"/>
                  <path d="M5 20.5c0-3.6 3.1-6.5 7-6.5s7 2.9 7 6.5" fill="currentColor"/>
                </svg>
              </div>
              <div class="to-stat-v2-body">
                <div class="to-stat-v2-metric">
                  <span class="to-stat-v2-key">当前</span>
                  <span class="to-stat-v2-val" id="toUsersCurrent">&mdash;</span>
                </div>
                <div class="to-stat-v2-metric">
                  <span class="to-stat-v2-key">峰值</span>
                  <span class="to-stat-v2-val" id="toUsersPeak">&mdash;</span>
                </div>
              </div>
            </div>
            <div class="to-stat-card-v2 to-stat-v2-pps">
              <div class="to-stat-v2-icon to-stat-v2-icon-pps" aria-hidden="true">
                <svg viewBox="0 0 24 24" focusable="false">
                  <path d="M4 14h3v6H4zM10.5 10H14v10h-3.5zM17 6h3v14h-3z" fill="currentColor"/>
                </svg>
              </div>
              <div class="to-stat-v2-body">
                <div class="to-stat-v2-metric">
                  <span class="to-stat-v2-key">PPS</span>
                  <span class="to-stat-v2-val" id="toPpsValue">&mdash;</span>
                </div>
                <div class="to-stat-v2-metric">
                  <span class="to-stat-v2-key">SYN ACK</span>
                  <span class="to-stat-v2-val" id="toSynAckValue">&mdash;</span>
                </div>
              </div>
            </div>
          </div>

          <!-- 图1行：上行趋势 + 流量概况 -->
          <div class="to-chart-row">
            <div class="to-chart-panel to-chart-panel-wide" data-chart="upstream">
              <div class="to-panel-head">
                <div class="to-panel-head-left">
                  <h3 class="to-panel-title">上行趋势</h3>
                  <span class="to-panel-stats"></span>
                </div>
                <button type="button" class="to-panel-menu" title="更多" aria-label="更多">&#9776;</button>
              </div>
              <div class="to-cat-legend" aria-hidden="true"></div>
              <div class="to-panel-chart to-panel-chart-tall">
                <span class="to-yunit-label">bps</span>
                <div class="to-chart-plot to-chart-plot-tall">
                  <div class="to-chart-ylabels" aria-hidden="true"></div>
                  <svg class="to-chart-svg" aria-hidden="true"></svg>
                  <div class="to-chart-xlabels"></div>
                </div>
              </div>
            </div>
            <div class="to-chart-panel to-chart-panel-narrow" data-chart="overview">
              <div class="to-panel-head">
                <div class="to-panel-head-left">
                  <h3 class="to-panel-title">流量概况</h3>
                </div>
                <button type="button" class="to-panel-menu" title="更多" aria-label="更多">&#9776;</button>
              </div>
              <div class="to-combo-legend" aria-hidden="true"></div>
              <div class="to-panel-chart to-panel-chart-combo">
                <div class="to-combo-yaxis">
                  <span class="to-yunit-label to-yunit-left">bps</span>
                  <span class="to-yunit-label to-yunit-right">Session#</span>
                </div>
                <div class="to-combo-plot">
                  <div class="to-combo-ylabels-left" aria-hidden="true"></div>
                  <svg class="to-combo-svg" aria-hidden="true"></svg>
                  <div class="to-combo-ylabels-right" aria-hidden="true"></div>
                  <div class="to-combo-xlabels"></div>
                </div>
              </div>
            </div>
          </div>

          <!-- 图2行：下行趋势 + 流量分布 -->
          <div class="to-chart-row">
            <div class="to-chart-panel to-chart-panel-wide" data-chart="downstream">
              <div class="to-panel-head">
                <div class="to-panel-head-left">
                  <h3 class="to-panel-title">下行趋势</h3>
                  <span class="to-panel-stats"></span>
                </div>
                <button type="button" class="to-panel-menu" title="更多" aria-label="更多">&#9776;</button>
              </div>
              <div class="to-cat-legend" aria-hidden="true"></div>
              <div class="to-panel-chart to-panel-chart-tall">
                <span class="to-yunit-label">bps</span>
                <div class="to-chart-plot to-chart-plot-tall">
                  <div class="to-chart-ylabels" aria-hidden="true"></div>
                  <svg class="to-chart-svg" aria-hidden="true"></svg>
                  <div class="to-chart-xlabels"></div>
                </div>
              </div>
            </div>
            <div class="to-chart-panel to-chart-panel-narrow to-chart-panel-pie">
              <div class="to-panel-head">
                <div class="to-panel-head-left">
                  <h3 class="to-panel-title">流量分布</h3>
                </div>
                <button type="button" class="to-panel-menu" title="更多" aria-label="更多">&#9776;</button>
              </div>
              <div class="to-pie-wrap">
                <svg class="to-pie-svg-ref" aria-hidden="true"></svg>
              </div>
            </div>
          </div>

          <!-- 图3行：连接趋势 + 连接分布 -->
          <div class="to-chart-row">
            <div class="to-chart-panel to-chart-panel-wide" data-chart="connections">
              <div class="to-panel-head">
                <div class="to-panel-head-left">
                  <h3 class="to-panel-title">连接趋势</h3>
                  <span class="to-panel-stats"></span>
                </div>
                <button type="button" class="to-panel-menu" title="更多" aria-label="更多">&#9776;</button>
              </div>
              <div class="to-cat-legend" aria-hidden="true"></div>
              <div class="to-panel-chart to-panel-chart-tall">
                <span class="to-yunit-label">Session#</span>
                <div class="to-chart-plot to-chart-plot-tall">
                  <div class="to-chart-ylabels" aria-hidden="true"></div>
                  <svg class="to-chart-svg" aria-hidden="true"></svg>
                  <div class="to-chart-xlabels"></div>
                </div>
              </div>
            </div>
            <div class="to-chart-panel to-chart-panel-narrow to-chart-panel-pie">
              <div class="to-panel-head">
                <div class="to-panel-head-left">
                  <h3 class="to-panel-title">连接分布</h3>
                </div>
                <button type="button" class="to-panel-menu" title="更多" aria-label="更多">&#9776;</button>
              </div>
              <div class="to-pie-wrap">
                <svg class="to-pie-svg-ref" aria-hidden="true"></svg>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
</script>

<style scoped>
:root {
  --bg-page: #f0f2f5;
  --bg-white: #ffffff;
  --border: #e8e8e8;
  --border-light: #f0f0f0;
  --text: #303133;
  --text-secondary: #606266;
  --text-muted: #909399;
  --accent: #409eff;
}

.nv-border-card {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  background: #fff;
  overflow: hidden;
}

.nv-tabs-header {
  flex-shrink: 0;
  padding: 0 16px;
  border-bottom: 1px solid #e4e7ed;
  background: #fafafa;
}

.nv-tabs-nav {
  display: flex;
  gap: 0;
}

.nv-tab {
  position: relative;
  padding: 12px 20px;
  border: none;
  background: transparent;
  font-size: 14px;
  font-weight: 600;
  color: #606266;
  cursor: pointer;
  white-space: nowrap;
}

.nv-tab.active {
  color: #409eff;
}

.nv-tab.active::after {
  content: '';
  position: absolute;
  bottom: 0;
  left: 20px;
  right: 20px;
  height: 2px;
  background: #409eff;
  border-radius: 1px 1px 0 0;
}

.nv-tabs-body {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.to-dashboard-scroll {
  flex: 1;
  min-height: 0;
  overflow-x: hidden;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.to-dashboard {
  padding: 12px;
  background: #f0f2f5;
}

.to-dashboard > * + * {
  margin-top: 12px;
}

.to-summary-row-5 {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}

.to-stat-card-v2 {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  padding: 12px 14px;
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.04);
}

.to-stat-v2-icon {
  flex-shrink: 0;
  width: 40px;
  height: 40px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #409eff;
  background: linear-gradient(145deg, #e6f4ff 0%, #ecf5ff 100%);
  box-shadow: inset 0 0 0 1px rgba(64, 158, 255, 0.12);
}

.to-stat-v2-icon svg {
  width: 20px;
  height: 20px;
  display: block;
}

.to-stat-v2-icon-conn { color: #597ef7; background: linear-gradient(145deg, #eef2ff 0%, #f0f5ff 100%); }
.to-stat-v2-icon-user { color: #13c2c2; background: linear-gradient(145deg, #e6fffb 0%, #ecfefe 100%); }
.to-stat-v2-icon-pps { color: #fa8c16; background: linear-gradient(145deg, #fff7e6 0%, #fffbe6 100%); }

.to-stat-v2-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.to-stat-v2-metric {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}

.to-stat-v2-metric-main {
  margin-bottom: 2px;
}

.to-stat-v2-key {
  font-size: 12px;
  color: #606266;
  white-space: nowrap;
  font-weight: 600;
}

.to-stat-v2-val {
  font-size: 16px;
  font-weight: 700;
  color: #303133;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.to-stat-v2-val-lg {
  font-size: 18px;
}

.to-stat-v2-subgrid {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 4px;
  margin-top: 4px;
  width: 100%;
}

.to-stat-v2-sub {
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1;
  min-width: 0;
  font-size: 12px;
  color: #909399;
}

.to-stat-v2-sub:first-child {
  align-items: flex-start;
  text-align: left;
}

.to-stat-v2-sub:nth-child(2) {
  align-items: center;
  text-align: center;
}

.to-stat-v2-sub:last-child {
  align-items: flex-end;
  text-align: right;
}

.to-stat-v2-sub strong {
  font-size: 14px;
  font-weight: 700;
  color: #303133;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.to-chart-row {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
  gap: 12px;
  min-height: 260px;
}

.to-chart-panel {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 260px;
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}

.to-panel-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 14px 6px;
  flex-shrink: 0;
}

.to-panel-head-left {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 8px 14px;
  min-width: 0;
}

.to-panel-title {
  margin: 0;
  font-size: 14px;
  font-weight: 700;
  color: #303133;
  white-space: nowrap;
}

.to-panel-stats {
  font-size: 12px;
  color: #909399;
  font-weight: 500;
  white-space: nowrap;
}

.to-panel-menu {
  flex-shrink: 0;
  width: 28px;
  height: 28px;
  padding: 0;
  border: none;
  background: transparent;
  color: #909399;
  font-size: 16px;
  line-height: 1;
  cursor: pointer;
  border-radius: 4px;
}

.to-panel-menu:hover {
  background: #f5f7fa;
  color: #606266;
}

.to-cat-legend,
.to-combo-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 12px;
  padding: 0 14px 8px;
  flex-shrink: 0;
}

.to-panel-chart {
  position: relative;
  flex: 1;
  min-height: 0;
  padding: 0 10px 8px 0;
}

.to-yunit-label {
  position: absolute;
  left: 14px;
  top: 0;
  z-index: 2;
  font-size: 11px;
  font-weight: 600;
  color: #909399;
  pointer-events: none;
}

.to-panel-chart-tall .to-chart-plot-tall {
  display: grid;
  grid-template-columns: 52px minmax(0, 1fr);
  grid-template-rows: 200px auto;
  column-gap: 10px;
  align-items: stretch;
  contain: layout style;
  padding-top: 14px;
  position: relative;
}

.to-panel-chart-tall .to-chart-ylabels {
  grid-column: 1;
  grid-row: 1;
  position: relative;
  height: 200px;
}

.to-panel-chart-tall .to-chart-svg {
  grid-column: 2;
  grid-row: 1;
  width: 100%;
  height: 200px;
  min-width: 0;
}

.to-panel-chart-tall .to-chart-xlabels {
  grid-column: 2;
  grid-row: 2;
  position: relative;
  height: 28px;
  margin: 0 8px 0 0;
  border-top: 1px solid #c8ccd0;
}

.to-panel-chart-combo {
  padding: 0 8px 10px;
}

.to-combo-legend {
  padding-bottom: 4px;
}

.to-combo-yaxis {
  display: flex;
  justify-content: space-between;
  padding: 0 4px 2px 36px;
}

.to-yunit-left { position: static; }
.to-yunit-right { position: static; text-align: right; }

.to-combo-plot {
  display: grid;
  grid-template-columns: 36px minmax(0, 1fr) 36px;
  grid-template-rows: 200px auto;
  column-gap: 4px;
  align-items: stretch;
  position: relative;
}

.to-combo-ylabels-left {
  grid-column: 1;
  grid-row: 1;
  position: relative;
  height: 200px;
}

.to-combo-svg {
  grid-column: 2;
  grid-row: 1;
  width: 100%;
  height: 200px;
  min-width: 0;
}

.to-combo-ylabels-right {
  grid-column: 3;
  grid-row: 1;
  position: relative;
  height: 200px;
}

.to-combo-xlabels {
  grid-column: 2;
  grid-row: 2;
  position: relative;
  height: 32px;
  margin: 0 4px 0 0;
  border-top: 1px solid #c8ccd0;
}

.to-chart-panel-pie {
  overflow: visible;
}

.to-chart-panel-pie .to-pie-wrap {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  height: 340px;
  min-height: 340px;
  max-height: 340px;
  padding: 4px 8px 12px;
  overflow: visible;
}

.to-pie-svg-ref {
  display: block;
  width: 100%;
  max-width: 100%;
  height: 340px;
  flex-shrink: 0;
  overflow: visible;
}

@media (max-width: 1280px) {
  .to-summary-row-5 {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 960px) {
  .to-summary-row-5 {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .to-chart-row {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 560px) {
  .to-summary-row-5 {
    grid-template-columns: 1fr;
  }
}
</style>
