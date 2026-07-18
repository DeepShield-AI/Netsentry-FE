<template>
  <div class="ss-page">
    <div class="ss-card">
      <div class="ss-tabs-header">
        <div class="ss-tabs-nav">
          <button class="ss-tab active">大模型设置</button>
        </div>
      </div>

      <div class="ss-body">
        <!-- 连接配置 -->
        <section class="ss-section">
          <div class="ss-section-head">YoZu大模型</div>
          <div class="ss-form">
            <label class="ss-row">
              <span class="ss-label">服务器地址</span>
              <span class="ss-inline">
                <input class="ss-input" type="text" v-model="form.host" placeholder="IP 或域名，例: 192.168.1.100" />
                <span class="ss-port-sep">:</span>
                <input class="ss-input ss-input-port" type="number" v-model.number="form.port" placeholder="30034" min="1" max="65535" />
              </span>
            </label>
            <label class="ss-row">
              <span class="ss-label">API-KEY</span>
              <span class="ss-inline">
                <input class="ss-input" :type="showKey ? 'text' : 'password'" v-model="form.apiKey" placeholder="sk-xxxx" />
                <button class="ss-btn-secondary ss-btn-sm" @click="showKey = !showKey">{{ showKey ? '隐藏' : '显示' }}</button>
              </span>
            </label>
            <div class="ss-actions">
              <button class="ss-btn-primary" :disabled="connecting || !canSubmit" @click="doConnect">
                {{ connecting ? '正在连接…' : '连接' }}
              </button>
              <button v-if="connected" class="ss-btn-danger" :disabled="connecting" @click="doDisconnect">
                断开
              </button>
            </div>
          </div>
        </section>

        <!-- 连接状态 -->
        <section class="ss-section" v-if="statusMsg || connectResult">
          <div class="ss-section-head">连接状态</div>
          <div class="ss-status-box" :class="statusClass">
            <div class="ss-status-icon">{{ statusIcon }}</div>
            <div class="ss-status-body">
              <div class="ss-status-title">{{ statusTitle }}</div>
              <div class="ss-status-detail" v-if="statusMsg">{{ statusMsg }}</div>
            </div>
          </div>
          <div v-if="connected" class="ss-detail-grid">
            <div class="ss-detail-item">
              <span class="ss-detail-label">服务器</span>
              <span class="ss-detail-value">{{ currentConfig?.url || serverUrl }}</span>
            </div>
            <div class="ss-detail-item" v-if="heartbeatStatus">
              <span class="ss-detail-label">心跳</span>
              <span class="ss-detail-value">{{ heartbeatStatus }}</span>
            </div>
            <div class="ss-detail-item">
              <span class="ss-detail-label">连接时间</span>
              <span class="ss-detail-value">{{ connectTime }}</span>
            </div>
            <div class="ss-detail-item" v-if="currentConfig?.api_key_masked">
              <span class="ss-detail-label">API-KEY</span>
              <span class="ss-detail-value monospace">{{ currentConfig.api_key_masked }}</span>
            </div>
          </div>
        </section>

        <!-- 通信信道性能 -->
        <section class="ss-section" v-if="perfLogs.length > 0">
          <div class="ss-section-head">通信信道性能</div>
          <div class="ss-perf-list">
            <div v-for="(log, idx) in perfLogs" :key="idx" class="ss-perf-row" :class="log.ok ? 'ss-perf-ok' : 'ss-perf-fail'">
              <span class="ss-perf-time">{{ log.time }}</span>
              <span class="ss-perf-status">{{ log.ok ? '✅' : '❌' }}</span>
              <span class="ss-perf-latency">{{ log.latency }}ms</span>
              <span class="ss-perf-msg">{{ log.msg }}</span>
            </div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api } from '@/api/client'

const form = ref({ host: '127.0.0.1', port: 30034, apiKey: '' })
const showKey = ref(false)
const connecting = ref(false)
const connected = ref(false)
const connectResult = ref<{ success: boolean; error?: string; message?: string } | null>(null)
const statusMsg = ref('')
const connectTime = ref('')
const heartbeatStatus = ref('')
const currentConfig = ref<{ url: string; model: string; api_key_masked: string; configured: boolean } | null>(null)
const perfLogs = ref<Array<{ time: string; ok: boolean; latency: number; msg: string }>>([])

let heartbeatTimer: ReturnType<typeof setInterval> | null = null
const MAX_PERF_LOGS = 200

const canSubmit = computed(() => form.value.host.trim() !== '' && form.value.apiKey.trim() !== '')
const serverUrl = computed(() => {
  const h = form.value.host.trim()
  if (!h) return ''
  const p = form.value.port || 30034
  return `http://${h}:${p}`
})

const statusClass = computed(() => {
  if (!connectResult.value) return ''
  return connectResult.value.success ? 'ss-status-ok' : 'ss-status-err'
})
const statusIcon = computed(() => {
  if (connecting.value) return '\u23F3'
  if (!connectResult.value) return '\u2139\uFE0F'
  return connectResult.value.success ? '\u2705' : '\u274C'
})
const statusTitle = computed(() => {
  if (connecting.value) return '正在连接…'
  if (!connectResult.value) return ''
  return connectResult.value.success ? '已连接' : '连接失败'
})

async function loadCurrentConfig() {
  try {
    currentConfig.value = await api.llmGetConfig()
    if (currentConfig.value?.configured && currentConfig.value?.url) {
      try {
        const u = new URL(currentConfig.value.url)
        form.value.host = u.hostname
        if (u.port) form.value.port = parseInt(u.port, 10)
      } catch { /* ignore */ }
      // If already connected (uplink active), auto-show connected state
      if ((currentConfig.value as any).uplink_connected) {
        connected.value = true
        connectResult.value = { success: true, message: '已连接' }
        statusMsg.value = 'YoZu 大模型服务已就绪'
        connectTime.value = '（启动时已连接）'
        startHeartbeat()
      }
    }
  } catch { /* endpoint not ready */ }
}

async function doConnect() {
  if (!canSubmit.value) return
  connecting.value = true
  connectResult.value = null
  statusMsg.value = ''
  connected.value = false
  stopHeartbeat()

  try {
    const result = await api.llmTestConnection({ url: serverUrl.value, api_key: form.value.apiKey })
    connectResult.value = result
    if (result.success) {
      // Save config automatically on success — pass base URL only
      await api.llmSaveConfig({ url: serverUrl.value, api_key: form.value.apiKey })
      connected.value = true
      connectTime.value = new Date().toLocaleString()
      statusMsg.value = result.message || '连接成功，配置已保存'
      await loadCurrentConfig()
      startHeartbeat()
    } else {
      statusMsg.value = result.error || '连接失败，请检查地址和密钥'
    }
  } catch (err: any) {
    connectResult.value = { success: false, error: err?.message || '请求异常' }
    statusMsg.value = err?.message || '网络异常'
  } finally {
    connecting.value = false
  }
}

async function doDisconnect() {
  stopHeartbeat()
  connected.value = false
  connectResult.value = null
  statusMsg.value = '已断开连接'
  heartbeatStatus.value = ''
}

function startHeartbeat() {
  stopHeartbeat()
  heartbeatStatus.value = '正常'
  perfLogs.value = []
  doHeartbeatOnce()
  heartbeatTimer = setInterval(doHeartbeatOnce, 5000)
}

async function doHeartbeatOnce() {
  const t0 = performance.now()
  try {
    // Use GET /api/llm/config to check uplink status — avoids needing the real API key
    const cfg = await api.llmGetConfig()
    const latency = Math.round(performance.now() - t0)
    const now = new Date().toLocaleTimeString()
    if (cfg && (cfg as any).uplink_connected) {
      heartbeatStatus.value = '在线 (' + now + ')'
      perfLogs.value.unshift({ time: now, ok: true, latency, msg: '服务器响应正常' })
    } else {
      heartbeatStatus.value = '离线 (' + now + ')'
      perfLogs.value.unshift({ time: now, ok: false, latency, msg: '上行链路未连接' })
    }
  } catch (e: any) {
    const latency = Math.round(performance.now() - t0)
    const now = new Date().toLocaleTimeString()
    heartbeatStatus.value = '探活失败 (' + now + ')'
    perfLogs.value.unshift({ time: now, ok: false, latency, msg: e?.message || '网络异常' })
  }
  if (perfLogs.value.length > MAX_PERF_LOGS) {
    perfLogs.value.length = MAX_PERF_LOGS
  }
}

function stopHeartbeat() {
  if (heartbeatTimer) {
    clearInterval(heartbeatTimer)
    heartbeatTimer = null
  }
}

onMounted(() => { void loadCurrentConfig() })
onUnmounted(() => { stopHeartbeat() })
</script>

<style scoped>
.ss-page { padding: 0 4px; }
.ss-card {
  background: #fff; border-radius: 6px; border: 1px solid #e8e8e8;
  box-shadow: 0 1px 4px rgba(0,0,0,0.06); overflow: hidden;
}
.ss-tabs-header {
  display: flex; align-items: center; padding: 0 20px; border-bottom: 1px solid #f0f0f0;
}
.ss-tabs-nav { display: flex; }
.ss-tab {
  padding: 12px 20px; border: none; background: none; font-size: 14px; font-weight: 500;
  color: #606266; cursor: pointer; border-bottom: 2px solid transparent;
}
.ss-tab.active { color: #1890ff; border-bottom-color: #1890ff; }

.ss-body { padding: 20px; }
.ss-section { margin-bottom: 28px; }
.ss-section-head {
  font-size: 14px; font-weight: 600; color: #303133;
  padding-bottom: 10px; margin-bottom: 16px; border-bottom: 1px solid #f0f0f0;
}
.ss-form { max-width: 640px; }
.ss-row {
  display: flex; align-items: center; gap: 12px; margin-bottom: 14px;
}
.ss-label { width: 140px; flex-shrink: 0; font-size: 13px; color: #606266; text-align: right; }
.ss-input {
  height: 32px; padding: 0 10px; border: 1px solid #d9d9d9; border-radius: 4px;
  font-size: 13px; color: #303133; background: #fff; width: 320px;
  transition: border-color 0.2s;
}
.ss-input:focus { border-color: #1890ff; outline: none; }
.ss-input-sm { width: 100px; }
.ss-input-port { width: 90px; }
.ss-port-sep { font-size: 16px; font-weight: 600; color: #606266; line-height: 32px; }
.ss-select {
  height: 32px; padding: 0 8px; border: 1px solid #d9d9d9; border-radius: 4px;
  font-size: 13px; color: #303133; background: #fff;
}
.ss-inline { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }

.ss-actions { display: flex; gap: 12px; margin-top: 16px; padding-left: 152px; }
.ss-btn-primary {
  padding: 8px 24px; background: #1890ff; color: #fff;
  border: none; border-radius: 4px; font-size: 13px; cursor: pointer;
  transition: background 0.2s;
}
.ss-btn-primary:hover:not(:disabled) { background: #40a9ff; }
.ss-btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }

.ss-btn-danger {
  padding: 8px 24px; background: #ff4d4f; color: #fff;
  border: none; border-radius: 4px; font-size: 13px; cursor: pointer;
  transition: background 0.2s;
}
.ss-btn-danger:hover:not(:disabled) { background: #ff7875; }
.ss-btn-danger:disabled { opacity: 0.5; cursor: not-allowed; }

.ss-btn-secondary {
  padding: 5px 12px; background: #fff; color: #303133;
  border: 1px solid #d9d9d9; border-radius: 4px; font-size: 12px; cursor: pointer;
}
.ss-btn-secondary:hover { border-color: #1890ff; color: #1890ff; }
.ss-btn-sm { height: 32px; }

/* Status box */
.ss-status-box {
  display: flex; align-items: flex-start; gap: 12px; padding: 14px 18px;
  border-radius: 6px; border: 1px solid #e8e8e8; background: #fafafa; margin-bottom: 16px;
}
.ss-status-ok { background: #f6ffed; border-color: #b7eb8f; }
.ss-status-err { background: #fff2f0; border-color: #ffccc7; }
.ss-status-icon { font-size: 20px; line-height: 1; }
.ss-status-body { flex: 1; }
.ss-status-title { font-size: 14px; font-weight: 600; color: #303133; margin-bottom: 4px; }
.ss-status-detail { font-size: 13px; color: #606266; word-break: break-all; }

/* Detail grid */
.ss-detail-grid { display: flex; flex-wrap: wrap; gap: 12px 32px; }
.ss-detail-item { display: flex; gap: 8px; font-size: 13px; }
.ss-detail-label { color: #909399; white-space: nowrap; }
.ss-detail-value { color: #303133; word-break: break-all; }
.monospace { font-family: 'Courier New', monospace; }

/* Badge */
.ss-badge {
  display: inline-block; padding: 2px 8px; border-radius: 3px;
  font-size: 12px; font-weight: 500;
}
.ss-badge-ok { background: #f6ffed; color: #52c41a; border: 1px solid #b7eb8f; }
.ss-badge-off { background: #fafafa; color: #909399; border: 1px solid #e8e8e8; }

/* Performance log */
.ss-perf-list {
  max-height: 360px; overflow-y: auto; border: 1px solid #e8e8e8;
  border-radius: 4px; background: #fafafa; font-size: 12px; font-family: 'Courier New', monospace;
}
.ss-perf-row {
  display: flex; align-items: center; gap: 12px; padding: 6px 12px;
  border-bottom: 1px solid #f0f0f0;
}
.ss-perf-row:first-child { background: #f0f9ff; }
.ss-perf-ok .ss-perf-latency { color: #52c41a; }
.ss-perf-fail .ss-perf-latency { color: #ff4d4f; }
.ss-perf-time { color: #909399; width: 80px; flex-shrink: 0; }
.ss-perf-status { width: 20px; flex-shrink: 0; }
.ss-perf-latency { width: 60px; flex-shrink: 0; font-weight: 600; text-align: right; }
.ss-perf-msg { color: #606266; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
