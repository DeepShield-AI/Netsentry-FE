<template><AuditPage title="HTTP审计" :tabs="tabs" /></template>
<script setup lang="ts">
import AuditPage, { type AuditTab } from './AuditPage.vue'
function fmtTs(s: string) { return s ? s.slice(0,19).replace('T',' ') : '—' }
function fmtBytes(n: number) { if(n>1048576) return (n/1048576).toFixed(1)+'MB'; if(n>1024) return (n/1024).toFixed(1)+'KB'; return n+'B' }
const tabs: AuditTab[] = [
  { key: 'diagnosis', label: 'HTTP诊断',
    columns: ['时间', 'MAC', '用户名称', '源IP', '目标IP', '域名', 'URL', '方法', '状态码', '错误类型', '响应时间(ms)', '链路'],
    api: '/recent/http_transactions',
    mapRow: (r: any) => [fmtTs(r.request_ts), '—', '—', `${r.client_ip}:${r.client_port}`, `${r.server_ip}:${r.server_port}`, r.host||'—', (r.path||'—').slice(0,60), r.method||'—', String(r.status_code||'—'), r.timeout?'超时':'—', r.latency_ms?.toFixed(1)||'0', '—'] },
  { key: 'overview', label: 'HTTP概况', type: 'overview', chartTitle: 'HTTP 请求趋势',
    api: '/recent/http_stats', historyApi: '/history/http_stats',
    kpis: [{ label: '总请求数', value: '—' }, { label: '成功率', value: '—' }, { label: '平均响应(ms)', value: '—' }, { label: '错误请求', value: '—' }],
    miniTables: [{ title: '源IP TOP', columns: ['源IP', '总请求数'] }, { title: '目标IP TOP', columns: ['目标IP', '总请求数'] }, { title: '域名 TOP', columns: ['域名', '请求数'] }, { title: '状态码分布', columns: ['状态码', '次数'] }],
    mapOverview: (d: any) => ({
      kpis: [
        { label: '总请求数', value: d.overview?.total_requests ?? 0 },
        { label: '成功率', value: d.overview?.success_rate ?? '0%' },
        { label: '平均响应(ms)', value: (d.overview?.avg_latency_ms ?? 0).toFixed(1) },
        { label: '错误请求', value: d.overview?.error_requests ?? 0 },
      ],
      miniTables: [
        { title: '源IP TOP', columns: ['源IP', '总请求数'], rows: (d.top_src_ips||[]).map((x:any)=>[x.key, String(x.count)]) },
        { title: '目标IP TOP', columns: ['目标IP', '总请求数'], rows: (d.top_dst_ips||[]).map((x:any)=>[x.key, String(x.count)]) },
        { title: '域名 TOP', columns: ['域名', '请求数'], rows: (d.top_domains||[]).map((x:any)=>[x.key, String(x.count)]) },
        { title: '状态码分布', columns: ['状态码', '次数'], rows: (d.top_status||[]).map((x:any)=>[x.code, String(x.count)]) },
      ],
    }),
  },
  { key: 'sessions', label: 'HTTP会话',
    columns: ['时间', 'MAC', 'MAC厂商', '用户名称', '源IP', '目标IP', '域名', 'URL', '方法', '状态码', '请求大小', '响应大小', '响应时间(ms)', 'User-Agent', 'Referer', '链路', '操作'],
    api: '/recent/http_transactions',
    mapRow: (r: any) => [fmtTs(r.request_ts), '—', '—', '—', `${r.client_ip}:${r.client_port}`, `${r.server_ip}:${r.server_port}`, r.host||'—', (r.path||'—').slice(0,50), r.method||'—', String(r.status_code||'—'), String(r.request_size||0), String(r.response_size||0), r.latency_ms?.toFixed(1)||'0', (r.user_agent||'—').slice(0,30), r.referer||'—', '—', '—'] },
  { key: 'url-stats', label: 'URL统计',
    columns: ['URL', '域名', '方法', '请求数', '成功数', '失败数', '总流量', '平均响应(ms)', '最近访问'],
    api: '/recent/http_stats', historyApi: '/history/http_stats',
    mapRow: (r: any) => [
      (r.url||'—').slice(0,80), r.domain||'—', r.method||'—',
      String(r.requests||0), String(r.success||0), String(r.failure||0),
      fmtBytes(r.total_bytes||0), (r.avg_latency_ms||0).toFixed(1), r.last_seen||'—'
    ],
    extractItems: (d: any) => d.url_stats || [],
  },
]
</script>
