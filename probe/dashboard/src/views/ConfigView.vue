<template>
  <div class="page">
    <el-card shadow="never">
      <template #header>
        <div class="hdr">
          <span>系统配置</span>
          <el-tag v-if="saved" type="success" size="small" style="margin-left: 12px">已保存</el-tag>
        </div>
      </template>

      <el-alert
        v-if="loadError"
        :title="loadError"
        type="error"
        show-icon
        :closable="false"
        style="margin-bottom: 16px"
      />

      <el-form
        v-if="cfg"
        ref="formRef"
        :model="cfg"
        label-width="180px"
        label-position="right"
        size="default"
        :disabled="applying"
      >
        <!-- ── 抓包配置 ────────────────────────────────────────────── -->
        <div class="sec-title">抓包配置（Capture）</div>

        <el-form-item label="网卡" prop="iface" :rules="[{ required: true, message: '请输入网卡名' }]">
          <el-select v-model="cfg.iface" filterable allow-create placeholder="选择网卡">
            <el-option v-for="n in ifaces" :key="n" :label="n" :value="n" />
          </el-select>
          <span class="tip">抓包监听的网络接口（如 eth0, ens33）</span>
        </el-form-item>

        <el-form-item label="Snaplen（截断长度）">
          <el-input-number v-model="cfg.snaplen" :min="64" :max="65535" :step="256" />
          <span class="tip">每包最大截取字节数，常规 1500</span>
        </el-form-item>

        <el-form-item label="Workers">
          <el-input v-model="cfg.workers" placeholder="auto" style="width: 200px" />
          <span class="tip">"auto" 使用全部 CPU；或 JSON 数组如 [0,1,2,3]</span>
        </el-form-item>

        <el-form-item label="Block 大小（字节）">
          <el-input-number v-model="cfg.block_size" :min="4096" :step="1048576" />
          <span class="tip">每个 ring block 大小，必须 4KB 对齐，默认 1MB</span>
        </el-form-item>

        <el-form-item label="Block 数量">
          <el-input-number v-model="cfg.block_count" :min="4" :max="1024" />
          <span class="tip">每 worker ring 的 block 数，默认 64</span>
        </el-form-item>

        <el-form-item label="Frame 大小">
          <el-input-number v-model="cfg.frame_size" :min="256" :max="65536" :step="256" />
          <span class="tip">每帧槽位字节数，默认 2048</span>
        </el-form-item>

        <el-form-item label="Block 超时（ms）">
          <el-input-number v-model="cfg.block_timeout_ms" :min="1" :max="1000" />
          <span class="tip">内核交付部分填充 block 的最大延迟</span>
        </el-form-item>

        <!-- ── 流表配置 ────────────────────────────────────────────── -->
        <div class="sec-title">流表配置（Flow Table）</div>

        <el-form-item label="每核流表容量">
          <el-input-number v-model="cfg.flow_table_size" :min="1024" :step="8192" />
          <span class="tip">超过则触发惰性淘汰，默认 65536</span>
        </el-form-item>

        <el-form-item label="流过期时间（秒）">
          <el-input-number v-model="cfg.flow_expire_seconds" :min="5" :max="3600" />
          <span class="tip">未活跃超过此时间自动清除</span>
        </el-form-item>

        <el-form-item label="快照推送间隔（ms）">
          <el-input-number v-model="cfg.snapshot_interval_ms" :min="10" :max="10000" />
          <span class="tip">流统计快照推送到 agent 的间隔</span>
        </el-form-item>

        <!-- ── Agent 配置 ──────────────────────────────────────────── -->
        <div class="sec-title">Agent 配置</div>

        <el-form-item label="HTTP 监听地址">
          <el-input v-model="cfg.listen" placeholder=":7080" style="width: 200px" />
          <span class="tip">Agent HTTP 服务监听地址</span>
        </el-form-item>

        <el-form-item label="SHM 目录">
          <el-input v-model="cfg.shm_dir" placeholder="/dev/shm/siteguard" style="width: 300px" />
          <span class="tip">Capture SHM ring 文件目录</span>
        </el-form-item>

        <el-form-item label="ClickHouse DSN">
          <el-input v-model="cfg.clickhouse_dsn" placeholder="clickhouse://default:@127.0.0.1:9000/siteguard" style="width: 450px" />
          <span class="tip">留空则不持久化，使用 Noop store</span>
        </el-form-item>

        <el-form-item label="租户 ID">
          <el-input v-model="cfg.tenant_id" placeholder="default" style="width: 200px" />
        </el-form-item>

        <el-form-item label="探针 ID">
          <el-input v-model="cfg.probe_id" placeholder="probe-1" style="width: 200px" />
        </el-form-item>

        <el-form-item label="告警抑制 TTL（秒）">
          <el-input-number v-model="cfg.alert_ttl_seconds" :min="1" :max="3600" />
          <span class="tip">相同 (flow, rule) 告警在此窗口内不重复</span>
        </el-form-item>

        <!-- ── IPC 配置 ───────────────────────────────────────────── -->
        <div class="sec-title">IPC 配置</div>

        <el-form-item label="Ring 槽位数">
          <el-input-number v-model="cfg.ring_capacity" :min="256" :step="1024" />
          <span class="tip">必须是 2 的幂，默认 4096</span>
        </el-form-item>

        <el-form-item label="Ring 槽位大小">
          <el-input-number v-model="cfg.ring_slot_size" :min="512" :step="512" />
          <span class="tip">每槽字节数，默认 2048</span>
        </el-form-item>

        <!-- ── 全流量存储 ─────────────────────────────────────────── -->
        <div class="sec-title">全流量存储（Full-Traffic Storage）</div>

        <el-form-item label="开启全流量存储">
          <el-switch v-model="cfg.storage_enabled" />
          <span class="tip">将每个完整数据包写入磁盘 PCAP（关闭时无落盘开销）</span>
        </el-form-item>

        <template v-if="cfg.storage_enabled">
          <el-form-item label="存储目录">
            <el-input v-model="cfg.storage_dir" placeholder="/var/lib/siteguard/pcap" style="width: 320px" />
            <span class="tip">务必用持久磁盘（不要用 /dev/shm tmpfs）</span>
          </el-form-item>

          <el-form-item label="磁盘缓冲区上限（MB）">
            <el-input-number v-model="cfg.storage_max_disk_mb" :min="64" :step="512" />
            <span class="tip">总大小超过即按最旧优先删除（FIFO 环形缓冲）</span>
          </el-form-item>

          <el-form-item label="保留时长（秒）">
            <el-input-number v-model="cfg.storage_retention_seconds" :min="0" :step="3600" />
            <span class="tip">早于此年龄的段被清除；0 = 不按时间清，仅靠容量</span>
          </el-form-item>

          <el-form-item label="单段大小（MB）">
            <el-input-number v-model="cfg.storage_segment_mb" :min="1" :max="cfg.storage_max_disk_mb" :step="64" />
            <span class="tip">达到即轮转开新段；不得超过磁盘缓冲区上限</span>
          </el-form-item>

          <el-form-item label="单段时长（秒）">
            <el-input-number v-model="cfg.storage_segment_seconds" :min="1" :step="60" />
            <span class="tip">达到即轮转（与单段大小取先到者）</span>
          </el-form-item>

          <el-form-item label="存储 Snaplen">
            <el-input-number v-model="cfg.storage_snaplen" :min="64" :max="262144" :step="1024" />
            <span class="tip">PCAP 全局头 snaplen；实际落盘字节受 Frame 大小限制</span>
          </el-form-item>
        </template>

        <!-- ── 操作按钮 ───────────────────────────────────────────── -->
        <el-divider />

        <el-form-item>
          <el-button type="primary" :loading="applying" @click="applyConfig">
            {{ applying ? '正在下发…' : '配置下发' }}
          </el-button>
          <el-button @click="resetToDefault">恢复默认</el-button>
          <el-button @click="reload">重新加载</el-button>
        </el-form-item>
      </el-form>

      <div v-else-if="loading" v-loading="true" style="height: 200px" />
    </el-card>

    <!-- 重启提示 -->
    <el-dialog v-model="restartDialog" title="配置已下发" width="440" :close-on-click-modal="false" :show-close="false">
      <el-result
        :icon="restartFailed ? 'warning' : 'success'"
        title="配置已保存"
        :sub-title="restartSubtitle"
      >
        <template #extra>
          <p class="muted">
            系统正在重建并重启（编译 capture/agent），用时通常数秒至一分钟。
            页面会在后端恢复后自动刷新，请勿关闭。
          </p>
          <p class="muted">已等待 <b>{{ waited }}</b> 秒…</p>
          <el-progress
            :percentage="restartFailed ? 100 : Math.min(99, Math.round(waited / restartTimeout * 100))"
            :status="restartFailed ? 'warning' : undefined"
            :indeterminate="!restartFailed"
            :show-text="false"
          />
          <div v-if="restartFailed" style="margin-top: 16px">
            <el-button type="primary" @click="reloadNow">立即刷新</el-button>
          </div>
        </template>
      </el-result>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api } from '@/api/client'
import type { ProbeConfig } from '@/api/types'

const cfg = ref<ProbeConfig | null>(null)
const loading = ref(false)
const applying = ref(false)
const saved = ref(false)
const loadError = ref('')
const restartDialog = ref(false)
const waited = ref(0)
const restartFailed = ref(false)
const restartTimeout = 120 // seconds to wait for the backend to come back
const restartSubtitle = ref('系统正在重启，请稍候…')
const ifaces = ref<string[]>([])

function reloadNow() {
  window.location.reload()
}

// Single recovery ping with a hard per-attempt timeout. `fetch` has NO
// default timeout: during a restart the kernel may accept the TCP connection
// on the listen backlog before the freshly-spawned agent is actually serving,
// so a plain `await fetch('/version')` can hang indefinitely — freezing the
// recovery loop forever while the backend is already up. AbortController caps
// each attempt; `cache: no-store` + a cache-buster avoid a stale 200.
async function pingVersion(timeoutMs: number): Promise<boolean> {
  const ctrl = new AbortController()
  const t = setTimeout(() => ctrl.abort(), timeoutMs)
  try {
    const base = (import.meta.env.VITE_AGENT_BASE as string | undefined) ?? (import.meta.env.DEV ? '/api' : '')
    const res = await fetch(`${base}/version?_=${Date.now()}`, {
      cache: 'no-store',
      headers: { Accept: 'application/json' },
      signal: ctrl.signal,
    })
    return res.ok
  } catch {
    return false
  } finally {
    clearTimeout(t)
  }
}

// Poll the agent until it responds again after a restart, then reload. Gives
// the backend up to `restartTimeout`s (full recompile) before surfacing a
// manual-refresh fallback rather than reloading into a dead server.
async function waitForRecovery() {
  // Let the old agent exit first (restart is scheduled ~1s after the POST).
  await new Promise((r) => setTimeout(r, 1500))
  const start = Date.now()
  const ticker = setInterval(() => {
    waited.value = Math.round((Date.now() - start) / 1000)
  }, 500)
  try {
    while ((Date.now() - start) / 1000 < restartTimeout) {
      // Each attempt is capped at 2s so a hung connection can't stall the loop.
      if (await pingVersion(2000)) {
        clearInterval(ticker)
        window.location.reload()
        return
      }
      // Brief pause before the next attempt (spaced ~1s apart).
      await new Promise((r) => setTimeout(r, 1000))
    }
    // Timed out — let the user retry manually rather than spin forever.
    clearInterval(ticker)
    restartFailed.value = true
    restartSubtitle.value = '后端在预期时间内未恢复，请检查 log/restart.log 后手动刷新'
  } finally {
    clearInterval(ticker)
  }
}

// Detect available interfaces from /stats or fallback
async function detectIfaces() {
  try {
    await api.version()
    // Common Linux interfaces
    ifaces.value = ['eth0', 'ens33', 'ens192', 'enp0s3', 'wlan0', 'bond0', 'br0']
  } catch {
    ifaces.value = ['eth0']
  }
}

async function reload() {
  loading.value = true
  loadError.value = ''
  saved.value = false
  try {
    cfg.value = await api.getConfig()
  } catch (err: any) {
    loadError.value = '加载配置失败: ' + (err?.message || err)
  } finally {
    loading.value = false
  }
}

function resetToDefault() {
  const hostname = location.hostname || 'localhost'
  cfg.value = {
    iface: 'eth0',
    snaplen: 1500,
    workers: 'auto',
    block_size: 1048576,
    block_count: 64,
    frame_size: 2048,
    block_timeout_ms: 10,
    flow_table_size: 65536,
    flow_expire_seconds: 60,
    snapshot_interval_ms: 100,
    listen: ':7080',
    shm_dir: '/dev/shm/siteguard',
    clickhouse_dsn: 'clickhouse://default:@127.0.0.1:9000/siteguard',
    tenant_id: 'default',
    probe_id: 'probe-' + hostname,
    alert_ttl_seconds: 60,
    ring_capacity: 4096,
    ring_slot_size: 2048,
    storage_enabled: false,
    storage_dir: '/var/lib/siteguard/pcap',
    storage_max_disk_mb: 4096,
    storage_retention_seconds: 0,
    storage_segment_mb: 256,
    storage_segment_seconds: 300,
    storage_snaplen: 65535,
  }
}

async function applyConfig() {
  if (!cfg.value) return
  applying.value = true
  saved.value = false
  try {
    await api.postConfig(cfg.value)
    saved.value = true
    // Applying a config triggers a full rebuild + restart of the probe
    // (capture/agent recompile), so the backend is briefly unreachable. A
    // blind fixed-delay reload would hit a still-down server and look like a
    // crash. Instead, poll until the agent answers again, then reload.
    restartDialog.value = true
    restartFailed.value = false
    restartSubtitle.value = '系统正在重启，请稍候…'
    waited.value = 0
    void waitForRecovery()
  } catch (err: any) {
    loadError.value = '下发配置失败: ' + (err?.message || err)
  } finally {
    applying.value = false
  }
}

onMounted(() => {
  void detectIfaces()
  void reload()
})
</script>

<style scoped>
.hdr {
  font-weight: 600;
  display: flex;
  align-items: center;
}
.sec-title {
  font-weight: 600;
  margin: 20px 0 12px;
  color: var(--el-text-color-primary);
  border-left: 3px solid var(--el-color-primary);
  padding-left: 8px;
  font-size: 15px;
}
.sec-title:first-child {
  margin-top: 0;
}
.tip {
  font-size: 12px;
  color: var(--el-text-color-placeholder);
  margin-left: 12px;
}
.muted {
  color: var(--el-text-color-secondary);
  font-size: 14px;
}
</style>
