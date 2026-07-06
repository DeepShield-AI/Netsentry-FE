<template>
  <div class="nv-border-card">
    <div class="nv-tabs-header">
      <div class="nv-tabs-nav" role="tablist">
        <button type="button" class="nv-tab active" role="tab" aria-selected="true">系统信息</button>
      </div>
    </div>
    <div class="nv-tabs-body">
      <div class="si-dashboard-scroll">
        <div class="si-charts-stack">
          <!-- 在线用户 -->
          <div class="si-chart-panel" data-chart="online-users">
            <div class="si-panel-head">
              <div class="si-panel-head-left">
                <h3 class="si-panel-title">在线用户</h3>
                <span class="si-panel-current">[<span id="siUsersCurrent">&mdash;</span>]</span>
                <span class="si-panel-stats"></span>
              </div>
              <div class="si-range-tabs" role="tablist" aria-label="时间范围">
                <button type="button" class="si-range-tab active" data-range="day" aria-selected="true">日</button>
                <button type="button" class="si-range-tab" data-range="week" aria-selected="false">周</button>
                <button type="button" class="si-range-tab" data-range="month" aria-selected="false">月</button>
              </div>
            </div>
            <div class="si-dual-legend" aria-hidden="true"></div>
            <div class="si-panel-chart">
              <span class="si-yunit">用户数</span>
              <div class="to-chart-plot to-chart-plot-tall si-chart-plot">
                <div class="to-chart-ylabels" aria-hidden="true"></div>
                <svg class="to-chart-svg" aria-hidden="true"></svg>
                <div class="to-chart-xlabels"></div>
              </div>
            </div>
          </div>

          <!-- 连接新建 -->
          <div class="si-chart-panel" data-chart="new-connections">
            <div class="si-panel-head">
              <div class="si-panel-head-left">
                <h3 class="si-panel-title">连接新建</h3>
                <span class="si-panel-current">[<span id="siNewConnCurrent">&mdash;</span>]</span>
                <span class="si-panel-stats"></span>
              </div>
              <div class="si-range-tabs" role="tablist" aria-label="时间范围">
                <button type="button" class="si-range-tab active" data-range="day" aria-selected="true">日</button>
                <button type="button" class="si-range-tab" data-range="week" aria-selected="false">周</button>
                <button type="button" class="si-range-tab" data-range="month" aria-selected="false">月</button>
              </div>
            </div>
            <div class="si-dual-legend" aria-hidden="true"></div>
            <div class="si-panel-chart">
              <span class="si-yunit">Session/s</span>
              <div class="to-chart-plot to-chart-plot-tall si-chart-plot">
                <div class="to-chart-ylabels" aria-hidden="true"></div>
                <svg class="to-chart-svg" aria-hidden="true"></svg>
                <div class="to-chart-xlabels"></div>
              </div>
            </div>
          </div>

          <!-- 网络PPS -->
          <div class="si-chart-panel" data-chart="network-pps">
            <div class="si-panel-head">
              <div class="si-panel-head-left">
                <h3 class="si-panel-title">网络PPS</h3>
                <span class="si-panel-current">[<span id="siNetworkPpsCurrent">&mdash;</span>]</span>
                <span class="si-panel-stats"></span>
              </div>
              <div class="si-range-tabs" role="tablist" aria-label="时间范围">
                <button type="button" class="si-range-tab active" data-range="day" aria-selected="true">日</button>
                <button type="button" class="si-range-tab" data-range="week" aria-selected="false">周</button>
                <button type="button" class="si-range-tab" data-range="month" aria-selected="false">月</button>
              </div>
            </div>
            <div class="si-panel-chart">
              <span class="si-yunit">PPS</span>
              <div class="to-chart-plot to-chart-plot-tall si-chart-plot">
                <div class="to-chart-ylabels" aria-hidden="true"></div>
                <svg class="to-chart-svg" aria-hidden="true"></svg>
                <div class="to-chart-xlabels"></div>
              </div>
            </div>
          </div>

          <!-- SYN PPS -->
          <div class="si-chart-panel" data-chart="syn-pps">
            <div class="si-panel-head">
              <div class="si-panel-head-left">
                <h3 class="si-panel-title">SYN PPS</h3>
                <span class="si-panel-current">[<span id="siSynPpsCurrent">&mdash;</span>]</span>
                <span class="si-panel-stats"></span>
              </div>
              <div class="si-range-tabs" role="tablist" aria-label="时间范围">
                <button type="button" class="si-range-tab active" data-range="day" aria-selected="true">日</button>
                <button type="button" class="si-range-tab" data-range="week" aria-selected="false">周</button>
                <button type="button" class="si-range-tab" data-range="month" aria-selected="false">月</button>
              </div>
            </div>
            <div class="si-panel-chart">
              <span class="si-yunit">PPS</span>
              <div class="to-chart-plot to-chart-plot-tall si-chart-plot">
                <div class="to-chart-ylabels" aria-hidden="true"></div>
                <svg class="to-chart-svg" aria-hidden="true"></svg>
                <div class="to-chart-xlabels"></div>
              </div>
            </div>
          </div>

          <!-- SYNACK PPS -->
          <div class="si-chart-panel" data-chart="syn-ack-pps">
            <div class="si-panel-head">
              <div class="si-panel-head-left">
                <h3 class="si-panel-title">SYNACK PPS</h3>
                <span class="si-panel-current">[<span id="siSynAckPpsCurrent">&mdash;</span>]</span>
                <span class="si-panel-stats"></span>
              </div>
              <div class="si-range-tabs" role="tablist" aria-label="时间范围">
                <button type="button" class="si-range-tab active" data-range="day" aria-selected="true">日</button>
                <button type="button" class="si-range-tab" data-range="week" aria-selected="false">周</button>
                <button type="button" class="si-range-tab" data-range="month" aria-selected="false">月</button>
              </div>
            </div>
            <div class="si-panel-chart">
              <span class="si-yunit">PPS</span>
              <div class="to-chart-plot to-chart-plot-tall si-chart-plot">
                <div class="to-chart-ylabels" aria-hidden="true"></div>
                <svg class="to-chart-svg" aria-hidden="true"></svg>
                <div class="to-chart-xlabels"></div>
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

.si-dashboard-scroll {
  flex: 1;
  min-height: 0;
  overflow-x: hidden;
  overflow-y: auto;
  overscroll-behavior: contain;
  -webkit-overflow-scrolling: touch;
  background: #f0f2f5;
}

.si-charts-stack {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 12px;
}

.si-chart-panel {
  display: flex;
  flex-direction: column;
  min-width: 0;
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.04);
}

.si-panel-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px 6px;
  flex-shrink: 0;
}

.si-panel-head-left {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 6px 10px;
  min-width: 0;
}

.si-panel-title {
  margin: 0;
  font-size: 14px;
  font-weight: 700;
  color: #303133;
  white-space: nowrap;
}

.si-panel-current {
  font-size: 14px;
  font-weight: 700;
  color: #409eff;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.si-panel-stats {
  font-size: 12px;
  color: #909399;
  font-weight: 500;
  white-space: nowrap;
}

.si-range-tabs {
  display: inline-flex;
  flex-shrink: 0;
  border: 1px solid #dcdfe6;
  border-radius: 4px;
  overflow: hidden;
  background: #fff;
}

.si-range-tab {
  min-width: 36px;
  padding: 4px 12px;
  border: none;
  background: #fff;
  color: #606266;
  font-size: 12px;
  font-weight: 600;
  line-height: 1.4;
  cursor: pointer;
}

.si-range-tab + .si-range-tab {
  border-left: 1px solid #dcdfe6;
}

.si-range-tab.active {
  background: #409eff;
  color: #fff;
}

.si-range-tab:hover:not(.active) {
  background: #f5f7fa;
}

.si-dual-legend {
  display: flex;
  justify-content: flex-end;
  gap: 14px;
  padding: 0 14px 6px;
  flex-shrink: 0;
}

.si-panel-chart {
  position: relative;
  padding: 0 10px 10px 0;
}

.si-yunit {
  position: absolute;
  left: 14px;
  top: 0;
  z-index: 2;
  font-size: 11px;
  font-weight: 600;
  color: #909399;
  pointer-events: none;
}

.si-chart-plot {
  position: relative;
  padding-top: 14px;
}

.to-chart-plot-tall {
  display: grid;
  grid-template-columns: 52px minmax(0, 1fr);
  grid-template-rows: 200px auto;
  column-gap: 10px;
  align-items: stretch;
  contain: layout style;
  padding-top: 14px;
  position: relative;
}

.to-chart-ylabels {
  grid-column: 1;
  grid-row: 1;
  position: relative;
  height: 200px;
}

.to-chart-svg {
  grid-column: 2;
  grid-row: 1;
  width: 100%;
  height: 200px;
  min-width: 0;
}

.to-chart-xlabels {
  grid-column: 2;
  grid-row: 2;
  position: relative;
  height: 28px;
  margin: 0 8px 0 0;
  border-top: 1px solid #c8ccd0;
}
</style>
