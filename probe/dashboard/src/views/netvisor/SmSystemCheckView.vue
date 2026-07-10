<template>
  <div class="sc-page">
    <div class="sc-card">
      <div class="sc-tabs-header">
        <div class="sc-tabs-nav">
          <button :class="['sc-tab', { active: tab === 'basic' }]" @click="tab = 'basic'">基础检测</button>
          <button :class="['sc-tab', { active: tab === 'ping' }]" @click="tab = 'ping'">Ping监测</button>
        </div>
      </div>

      <!-- 基础检测 -->
      <div v-show="tab === 'basic'" class="sc-body">
        <div class="sc-intro">
          <span>集中检查系统硬件和软件信息</span>
          <button class="sc-btn-primary" @click="runCheck" :disabled="checking">{{ checking ? '检测中...' : '开始检测' }}</button>
        </div>
        <div v-if="data" class="sc-check-result">
          <div class="sc-summary-bar">
            <span class="sc-summary-item">总计 <strong>{{ data.summary.total }}</strong></span>
            <span class="sc-summary-item sc-pass">通过 <strong>{{ data.summary.passed }}</strong></span>
            <span class="sc-summary-item sc-warn">警告 <strong>{{ data.summary.warning }}</strong></span>
            <span class="sc-summary-item sc-fail">失败 <strong>{{ data.summary.failed }}</strong></span>
          </div>

          <h3 class="sc-section-title">硬件检测</h3>
          <table class="sc-table">
            <thead><tr><th>检测项</th><th>值</th><th>状态</th><th>详情</th></tr></thead>
            <tbody>
              <tr v-for="item in data.hardware" :key="item.name">
                <td><strong>{{ item.name }}</strong></td>
                <td>{{ item.value }}</td>
                <td><span :class="['sc-tag', 'sc-tag-' + item.status]">{{ statusLabel(item.status) }}</span></td>
                <td class="sc-detail">{{ item.detail || '—' }}</td>
              </tr>
            </tbody>
          </table>

          <h3 class="sc-section-title">软件检测</h3>
          <table class="sc-table">
            <thead><tr><th>检测项</th><th>值</th><th>状态</th><th>详情</th></tr></thead>
            <tbody>
              <tr v-for="item in data.software" :key="item.name">
                <td><strong>{{ item.name }}</strong></td>
                <td>{{ item.value }}</td>
                <td><span :class="['sc-tag', 'sc-tag-' + item.status]">{{ statusLabel(item.status) }}</span></td>
                <td class="sc-detail">{{ item.detail || '—' }}</td>
              </tr>
            </tbody>
          </table>

          <h3 class="sc-section-title">网络检测</h3>
          <table class="sc-table">
            <thead><tr><th>检测项</th><th>值</th><th>状态</th><th>详情</th></tr></thead>
            <tbody>
              <tr v-for="item in data.network" :key="item.name">
                <td><strong>{{ item.name }}</strong></td>
                <td>{{ item.value }}</td>
                <td><span :class="['sc-tag', 'sc-tag-' + item.status]">{{ statusLabel(item.status) }}</span></td>
                <td class="sc-detail">{{ item.detail || '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Ping监测 -->
      <div v-show="tab === 'ping'" class="sc-body">
        <div class="sc-toolbar">
          <label class="sc-filter"><span class="sc-filter-label">自动刷新</span><select class="sc-select" disabled><option selected>5秒</option></select></label>
          <input class="sc-search" type="search" placeholder="备注名称搜索" disabled />
          <button class="sc-search-btn" disabled>搜索</button>
          <span class="sc-ping-status">状态：未启动</span>
          <div class="sc-toolbar-right">
            <button class="sc-link-btn" disabled>⚙ 设置</button>
            <button class="sc-link-btn" disabled>+ 添加</button>
          </div>
        </div>
        <table class="sc-table">
          <thead>
            <tr>
              <th style="width:40px"><input type="checkbox" disabled /></th>
              <th style="width:60px">序号</th>
              <th>Ping对象</th><th>Ping接口</th><th>下一跳</th><th>告警</th><th>对象备注</th>
              <th>当前时延</th><th>平均时延</th><th>最大时延</th><th>最小时延</th>
              <th>丢包次数</th><th>丢包率</th><th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr><td colspan="14" class="sc-empty">暂无Ping监测任务</td></tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { api } from '@/api/client'

const tab = ref<'basic' | 'ping'>('basic')
const data = ref<any>(null)
const checking = ref(false)

function statusLabel(s: string): string {
  const m: Record<string, string> = { pass: '正常', warning: '警告', fail: '异常' }
  return m[s] || s
}

async function runCheck() {
  checking.value = true
  try {
    data.value = await api.systemCheck()
  } catch { /* silent */ }
  checking.value = false
}
</script>

<style scoped>
.sc-page { padding: 0 4px; }
.sc-card {
  background: #fff; border-radius: 6px; border: 1px solid #e8e8e8;
  box-shadow: 0 1px 4px rgba(0,0,0,0.06); overflow: hidden;
}
.sc-tabs-header { display: flex; align-items: center; padding: 0 20px; border-bottom: 1px solid #f0f0f0; }
.sc-tabs-nav { display: flex; }
.sc-tab {
  padding: 12px 20px; border: none; background: none; font-size: 14px; font-weight: 500;
  color: #606266; cursor: pointer; border-bottom: 2px solid transparent;
}
.sc-tab.active { color: #1890ff; border-bottom-color: #1890ff; }
.sc-tab:hover:not(.active) { color: #303133; }

.sc-body { padding: 20px; }

.sc-intro { display: flex; align-items: center; gap: 16px; font-size: 14px; color: #606266; }
.sc-btn-primary {
  padding: 7px 20px; background: #1890ff; color: #fff;
  border: none; border-radius: 4px; font-size: 13px; cursor: pointer;
}
.sc-btn-primary:disabled { opacity: 0.6; cursor: not-allowed; }

.sc-check-result { margin-top: 16px; }
.sc-summary-bar { display: flex; gap: 24px; padding: 12px 16px; background: #f5f7fa; border-radius: 4px; margin-bottom: 16px; font-size: 14px; }
.sc-summary-item { color: #606266; }
.sc-summary-item strong { font-size: 16px; margin-left: 4px; }
.sc-pass strong { color: #52c41a; }
.sc-warn strong { color: #e6a23c; }
.sc-fail strong { color: #f5222d; }

.sc-section-title { font-size: 14px; font-weight: 600; color: #303133; margin: 16px 0 8px; }

.sc-tag { display: inline-block; padding: 2px 8px; border-radius: 4px; font-size: 12px; font-weight: 500; }
.sc-tag-pass { background: #f6ffed; color: #52c41a; border: 1px solid #b7eb8f; }
.sc-tag-warning { background: #fffbe6; color: #e6a23c; border: 1px solid #ffe58f; }
.sc-tag-fail { background: #fff2f0; color: #f5222d; border: 1px solid #ffccc7; }

.sc-detail { font-size: 12px; color: #909399; }

.sc-toolbar {
  display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 12px;
}
.sc-filter { display: flex; align-items: center; gap: 4px; }
.sc-filter-label { font-size: 13px; color: #606266; }
.sc-select { height: 30px; padding: 0 8px; border: 1px solid #d9d9d9; border-radius: 4px; font-size: 13px; background: #fafafa; }
.sc-search { height: 30px; padding: 0 10px; border: 1px solid #d9d9d9; border-radius: 4px; font-size: 13px; width: 180px; }
.sc-search-btn { height: 30px; padding: 0 12px; background: #1890ff; color: #fff; border: none; border-radius: 4px; font-size: 13px; cursor: not-allowed; opacity: 0.6; }
.sc-ping-status { font-size: 13px; color: #909399; }
.sc-toolbar-right { margin-left: auto; display: flex; gap: 10px; }
.sc-link-btn { background: none; border: none; color: #409eff; font-size: 13px; cursor: not-allowed; opacity: 0.6; }

.sc-table { width: 100%; border-collapse: collapse; font-size: 13px; }
.sc-table th {
  text-align: left; padding: 10px 12px; background: #fafafa;
  color: #606266; font-weight: 600; border-bottom: 1px solid #ebeef5; white-space: nowrap;
}
.sc-table td { padding: 9px 12px; border-bottom: 1px solid #f0f0f0; color: #303133; }
.sc-empty { text-align: center; color: #909399; padding: 40px 0 !important; }

.sc-pagination {
  display: flex; align-items: center; justify-content: flex-end; gap: 8px; padding: 12px 0; border-top: 1px solid #f0f0f0;
}
.sc-page-total { font-size: 13px; color: #909399; margin-right: 8px; }
.sc-page-btn {
  width: 28px; height: 28px; border: 1px solid #d9d9d9; border-radius: 4px;
  background: #fff; font-size: 13px; color: #c0c4cc; cursor: not-allowed;
}
</style>
