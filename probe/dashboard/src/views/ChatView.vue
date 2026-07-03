<template>
  <div class="chat-view">
    <!-- Messages area -->
    <div ref="messagesContainer" class="messages-container">
      <div v-if="messages.length === 0" class="empty-state">
        <el-icon :size="48" class="empty-icon"><ChatDotRound /></el-icon>
        <h3>SiteGuard AI 分析助手</h3>
        <p class="empty-desc">使用自然语言查询网络流量、告警、协议分布等数据，AI 将调用分析工具为您解答。</p>

        <div class="suggestion-groups">
          <div v-for="group in suggestionGroups" :key="group.title" class="suggestion-group">
            <div class="group-header">
              <el-icon :size="16"><component :is="group.icon" /></el-icon>
              <span>{{ group.title }}</span>
            </div>
            <div class="group-cards">
              <div
                v-for="s in group.items"
                :key="s.text"
                class="suggestion-card"
                @click="sendSuggestion(s.text)"
              >
                <span class="card-label">{{ s.label }}</span>
                <span class="card-text">{{ s.text }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>

      <div v-for="(msg, i) in messages" :key="i" class="message" :class="msg.role">
        <div class="message-avatar">
          <el-icon v-if="msg.role === 'user'" :size="20"><User /></el-icon>
          <el-icon v-else :size="20"><Monitor /></el-icon>
        </div>
        <div class="message-body">
          <div v-if="msg.role === 'assistant'" class="markdown-body" v-html="renderMarkdown(msg.content)"></div>
          <div v-else class="user-text">{{ msg.content }}</div>
          <div v-if="msg.toolStatus" class="tool-status">{{ msg.toolStatus }}</div>
        </div>
      </div>

      <div v-if="loading && !streamStarted" class="message assistant">
        <div class="message-avatar">
          <el-icon :size="20"><Monitor /></el-icon>
        </div>
        <div class="message-body">
          <div class="thinking">
            <span class="dot"></span><span class="dot"></span><span class="dot"></span>
            正在分析...
          </div>
        </div>
      </div>
    </div>

    <!-- Input area -->
    <div class="input-area">
      <el-input
        v-model="input"
        :placeholder="loading ? '等待响应中...' : '输入分析问题，如：最近一小时有哪些告警？'"
        :disabled="loading"
        size="large"
        @keydown.enter.exact.prevent="send"
      >
        <template #append>
          <el-button :icon="Promotion" :loading="loading" @click="send" />
        </template>
      </el-input>
      <div class="input-hints">
        <span class="hint-text">支持查询：流量会话 · DNS/HTTP 历史 · 安全告警 · Top 排名 · 协议分布 · 风险流量</span>
        <el-button v-if="messages.length > 0" text size="small" @click="clearChat">清空对话</el-button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, nextTick } from 'vue'
import { ChatDotRound, User, Monitor, Promotion, Odometer, Connection, Tickets } from '@element-plus/icons-vue'
import { api, type ChatStreamEvent } from '@/api/client'

interface Message {
  role: 'user' | 'assistant'
  content: string
  toolStatus?: string
}

const messages = ref<Message[]>([])
const input = ref('')
const loading = ref(false)
const streamStarted = ref(false)
const messagesContainer = ref<HTMLElement | null>(null)

const suggestionGroups = [
  {
    title: '整体性能',
    icon: Odometer,
    items: [
      { label: '数据量', text: '当前总共收到了多少数据包和字节？丢弃了多少？IPC丢包率是多少？' },
      { label: '处理速率', text: '当前的平均处理速率(pps/bps)是多少？各worker的负载均衡情况如何？' },
      { label: '流统计', text: '当前活跃的流有多少条？过去1小时新建和结束了多少条流？' },
      { label: '告警概览', text: '当前共产生了多少告警？各级别分布如何？最近有哪些高危告警？' },
    ],
  },
  {
    title: '协议解析',
    icon: Connection,
    items: [
      { label: '网络层', text: '网络中一共出现了多少个不同的源IP和目的IP？IPv4和IPv6各占多少？' },
      { label: '传输层', text: '有多少TCP连接和UDP连接？使用最多的目的端口Top10是哪些？' },
      { label: '应用层', text: 'DNS解析了多少条？HTTP请求有多少？TLS连接有多少？各应用协议(nDPI)分布是什么样的？' },
      { label: '风险流量', text: '有多少流量被nDPI标记了风险？按风险类别统计分布' },
    ],
  },
  {
    title: '事务分析',
    icon: Tickets,
    items: [
      { label: 'DNS事务', text: 'DNS事务成功配对了多少？超时了多少？平均DNS响应延迟是多少毫秒？' },
      { label: 'HTTP事务', text: 'HTTP事务成功配对了多少？平均HTTP响应延迟是多少？状态码分布如何？' },
      { label: 'TLS握手', text: 'TLS握手延迟分布如何？有没有使用过时TLS版本或弱加密套件的连接？' },
      { label: '因果链', text: '有没有可疑的攻击链路？比如DNS查询后立即发起连接的关联行为' },
    ],
  },
]

function renderMarkdown(text: string): string {
  if (!text) return ''
  // Simple markdown rendering: bold, code blocks, inline code, tables, headers, lists
  let html = text
    // Code blocks
    .replace(/```(\w*)\n([\s\S]*?)```/g, '<pre><code class="lang-$1">$2</code></pre>')
    // Inline code
    .replace(/`([^`]+)`/g, '<code>$1</code>')
    // Headers
    .replace(/^### (.+)$/gm, '<h4>$1</h4>')
    .replace(/^## (.+)$/gm, '<h3>$1</h3>')
    .replace(/^# (.+)$/gm, '<h2>$1</h2>')
    // Bold
    .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
    // Italic
    .replace(/\*([^*]+)\*/g, '<em>$1</em>')
    // Tables (simple)
    .replace(/^\|(.+)\|$/gm, (match) => {
      const cells = match.split('|').filter(c => c.trim() !== '')
      if (cells.every(c => /^[\s-:]+$/.test(c))) {
        return '' // separator row
      }
      const tds = cells.map(c => `<td>${c.trim()}</td>`).join('')
      return `<tr>${tds}</tr>`
    })
    // Unordered lists
    .replace(/^- (.+)$/gm, '<li>$1</li>')
    // Line breaks
    .replace(/\n\n/g, '</p><p>')
    .replace(/\n/g, '<br>')

  // Wrap table rows
  html = html.replace(/(<tr>.*?<\/tr>(\s*<br>)?)+/g, (m) => {
    const cleaned = m.replace(/<br>/g, '')
    return `<table class="md-table">${cleaned}</table>`
  })
  // Wrap list items
  html = html.replace(/(<li>.*?<\/li>(\s*<br>)?)+/g, (m) => {
    const cleaned = m.replace(/<br>/g, '')
    return `<ul>${cleaned}</ul>`
  })

  return `<p>${html}</p>`
}

function scrollToBottom() {
  nextTick(() => {
    if (messagesContainer.value) {
      messagesContainer.value.scrollTop = messagesContainer.value.scrollHeight
    }
  })
}

async function send() {
  const text = input.value.trim()
  if (!text || loading.value) return

  messages.value.push({ role: 'user', content: text })
  input.value = ''
  loading.value = true
  streamStarted.value = false
  scrollToBottom()

  // Add a placeholder assistant message for progressive rendering
  const assistantIdx = messages.value.length
  messages.value.push({ role: 'assistant', content: '', toolStatus: '' })

  try {
    const history = messages.value
      .slice(0, assistantIdx)
      .filter(m => m.role === 'user' || (m.role === 'assistant' && m.content))
      .slice(-20)

    await api.chatStream(history, (ev: ChatStreamEvent) => {
      streamStarted.value = true
      const msg = messages.value[assistantIdx]
      switch (ev.type) {
        case 'tool_start':
          msg.toolStatus = `🔧 调用 ${ev.tool}...`
          scrollToBottom()
          break
        case 'tool_done':
          msg.toolStatus = `✓ ${ev.tool} 完成`
          scrollToBottom()
          break
        case 'delta':
          msg.toolStatus = ''
          msg.content += ev.content
          scrollToBottom()
          break
        case 'done':
          msg.toolStatus = ''
          break
        case 'error':
          msg.content = `**错误**: ${ev.message}`
          msg.toolStatus = ''
          break
      }
    })

    // If still empty after stream ends
    if (!messages.value[assistantIdx].content) {
      messages.value[assistantIdx].content = '（无响应内容）'
    }
  } catch (err: any) {
    const errMsg = err?.message || String(err)
    messages.value[assistantIdx].content = `**错误**: ${errMsg}\n\n请检查 LLM 配置（config.yaml → llm 段）是否正确设置。`
    messages.value[assistantIdx].toolStatus = ''
  } finally {
    loading.value = false
    scrollToBottom()
  }
}

function sendSuggestion(text: string) {
  input.value = text
  send()
}

function clearChat() {
  messages.value = []
}
</script>

<style scoped>
.chat-view {
  display: flex;
  flex-direction: column;
  height: calc(100vh - 120px);
  max-width: 900px;
  margin: 0 auto;
  color: #333;
}

.messages-container {
  flex: 1;
  overflow-y: auto;
  padding: 20px;
  scroll-behavior: smooth;
}

.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 100%;
  color: #666;
  text-align: center;
}
.empty-icon {
  color: var(--el-color-primary);
  margin-bottom: 12px;
}
.empty-state h3 {
  margin: 0 0 8px;
  font-size: 20px;
  color: #333;
}
.empty-desc {
  max-width: 420px;
  line-height: 1.6;
  color: #888;
  margin-bottom: 20px;
}
.suggestion-groups {
  width: 100%;
  max-width: 840px;
  display: flex;
  flex-direction: column;
  gap: 16px;
  margin-top: 4px;
}
.suggestion-group {
  text-align: left;
}
.group-header {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 600;
  color: #555;
  margin-bottom: 8px;
  padding-left: 2px;
}
.group-cards {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 8px;
}
@media (max-width: 768px) {
  .group-cards {
    grid-template-columns: repeat(2, 1fr);
  }
}
.suggestion-card {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  cursor: pointer;
  transition: all 0.15s;
  background: #fff;
}
.suggestion-card:hover {
  border-color: var(--el-color-primary-light-3);
  background: var(--el-color-primary-light-9);
  box-shadow: 0 2px 8px rgba(64,158,255,0.08);
}
.card-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--el-color-primary);
}
.card-text {
  font-size: 12px;
  color: #888;
  line-height: 1.5;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.message {
  display: flex;
  gap: 12px;
  margin-bottom: 20px;
  animation: fadeIn 0.2s ease;
}
@keyframes fadeIn {
  from { opacity: 0; transform: translateY(4px); }
  to { opacity: 1; transform: translateY(0); }
}
.message-avatar {
  flex-shrink: 0;
  width: 32px;
  height: 32px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
}
.message.user .message-avatar {
  background: var(--el-color-primary-light-7);
  color: var(--el-color-primary);
}
.message.assistant .message-avatar {
  background: #e8f5e9;
  color: #43a047;
}
.message-body {
  flex: 1;
  min-width: 0;
}
.user-text {
  background: var(--el-color-primary-light-9);
  padding: 10px 14px;
  border-radius: 12px;
  border-top-left-radius: 2px;
  display: inline-block;
  max-width: 100%;
  font-size: 14px;
  line-height: 1.6;
}
.message.assistant .message-body {
  background: #f9f9f9;
  padding: 12px 16px;
  border-radius: 12px;
  border-top-left-radius: 2px;
  font-size: 14px;
  line-height: 1.7;
}

.tool-status {
  font-size: 12px;
  color: #8b5cf6;
  margin-top: 6px;
  padding: 4px 8px;
  background: #f5f3ff;
  border-radius: 4px;
  display: inline-block;
  animation: fadeIn 0.2s ease;
}
.thinking {
  display: flex;
  align-items: center;
  gap: 4px;
  color: #999;
  font-size: 13px;
}
.dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #999;
  animation: bounce 1.4s infinite ease-in-out;
}
.dot:nth-child(1) { animation-delay: 0s; }
.dot:nth-child(2) { animation-delay: 0.2s; }
.dot:nth-child(3) { animation-delay: 0.4s; }
@keyframes bounce {
  0%, 80%, 100% { transform: scale(0); }
  40% { transform: scale(1); }
}

.input-area {
  border-top: 1px solid var(--el-border-color-light);
  padding: 16px 20px;
  background: #fff;
}
.input-hints {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 6px;
}
.hint-text {
  font-size: 12px;
  color: #aaa;
}

/* Markdown body styles */
:deep(.markdown-body) {
  word-break: break-word;
}
:deep(.markdown-body h2) {
  font-size: 16px;
  margin: 12px 0 6px;
  font-weight: 600;
}
:deep(.markdown-body h3) {
  font-size: 15px;
  margin: 10px 0 4px;
  font-weight: 600;
}
:deep(.markdown-body h4) {
  font-size: 14px;
  margin: 8px 0 4px;
  font-weight: 600;
}
:deep(.markdown-body pre) {
  background: #1e1e1e;
  color: #d4d4d4;
  border-radius: 6px;
  padding: 12px;
  overflow-x: auto;
  font-size: 12px;
  margin: 8px 0;
}
:deep(.markdown-body code) {
  background: #f0f0f0;
  padding: 1px 4px;
  border-radius: 3px;
  font-size: 12px;
}
:deep(.markdown-body pre code) {
  background: none;
  padding: 0;
}
:deep(.markdown-body .md-table) {
  border-collapse: collapse;
  width: 100%;
  margin: 8px 0;
  font-size: 13px;
}
:deep(.markdown-body .md-table td) {
  border: 1px solid #e0e0e0;
  padding: 6px 10px;
}
:deep(.markdown-body .md-table tr:first-child td) {
  background: #f5f5f5;
  font-weight: 600;
}
:deep(.markdown-body ul) {
  padding-left: 20px;
  margin: 6px 0;
}
:deep(.markdown-body li) {
  margin-bottom: 3px;
}
:deep(.markdown-body strong) {
  font-weight: 600;
}
</style>
