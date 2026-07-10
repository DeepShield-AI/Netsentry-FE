<template><AuditPage title="邮件审计" :tabs="tabs" /></template>
<script setup lang="ts">
import AuditPage, { type AuditTab } from './AuditPage.vue'
function fmtTs(s: string) { return s ? s.slice(0,19).replace('T',' ') : '—' }
const mapSmtp = (r: any) => [
  fmtTs(r.timestamp), '—', '—',
  `${r.five_tuple?.src_ip||'—'}:${r.five_tuple?.src_port||''}`,
  `${r.five_tuple?.dst_ip||'—'}:${r.five_tuple?.dst_port||''}`,
  r.type||'SMTP',
  r.smtp_command||r.smtp_status_code||'—',
  r.mail_from||'—', r.mail_to||'—',
  r.mail_subject||'—',
  `${r.payload_size||0}B`,
  r.smtp_status_text||r.smtp_args||'—',
  r.direction||'—', '—'
]
const tabs: AuditTab[] = [
  { key: 'realtime', label: '实时查询',
    columns: ['时间', 'MAC', '用户名称', '源IP', '邮件服务器', '协议', '命令/状态码', '发件人', '收件人', '主题', '大小', '详情', '链路', '操作'],
    api: '/recent/smtp', mapRow: mapSmtp },
  { key: 'overview', label: '邮件概况', type: 'overview', chartTitle: '邮件收发趋势',
    api: '/recent/smtp',
    kpis: [{ label: '总邮件数', value: '—' }, { label: '发件数', value: '—' }, { label: '收件数', value: '—' }, { label: '带附件邮件', value: '—' }],
    miniTables: [{ title: '发件人', columns: ['发件人', '邮件数'] }, { title: '收件人', columns: ['收件人', '邮件数'] }, { title: '邮件服务器', columns: ['服务器', '邮件数'] }],
    mapOverview: (d: any) => {
      const items = d.items || d || []
      const froms: Record<string,number> = {}, tos: Record<string,number> = {}, servers: Record<string,number> = {}
      let sent = 0, recv = 0
      for (const r of items) {
        if (r.mail_from) { froms[r.mail_from] = (froms[r.mail_from]||0)+1; sent++ }
        if (r.mail_to) { tos[r.mail_to] = (tos[r.mail_to]||0)+1; recv++ }
        const srv = r.five_tuple?.dst_ip || ''; if (srv) servers[srv] = (servers[srv]||0)+1
      }
      const top = (m: Record<string,number>) => Object.entries(m).sort((a,b)=>b[1]-a[1]).slice(0,10).map(([k,v])=>[k,String(v)])
      return {
        kpis: [{ label: '总邮件数', value: items.length }, { label: '发件数', value: sent }, { label: '收件数', value: recv }, { label: '带附件邮件', value: '—' }],
        miniTables: [
          { title: '发件人', columns: ['发件人', '邮件数'], rows: top(froms) },
          { title: '收件人', columns: ['收件人', '邮件数'], rows: top(tos) },
          { title: '邮件服务器', columns: ['服务器', '邮件数'], rows: top(servers) },
        ]
      }
    }
  },
  { key: 'history', label: '历史查询',
    columns: ['时间', 'MAC', '用户名称', '源IP', '邮件服务器', '协议', '命令/状态码', '发件人', '收件人', '主题', '大小', '详情', '链路', '操作'],
    api: '/recent/smtp', mapRow: mapSmtp },
]
</script>
