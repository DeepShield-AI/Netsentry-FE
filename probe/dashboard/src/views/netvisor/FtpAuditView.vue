<template><AuditPage title="FTP审计" :tabs="tabs" /></template>
<script setup lang="ts">
import AuditPage, { type AuditTab } from './AuditPage.vue'
function fmtTs(s: string) { return s ? s.slice(0,19).replace('T',' ') : '—' }
const mapFtp = (r: any) => [
  fmtTs(r.timestamp), '—', '—',
  `${r.five_tuple?.src_ip||'—'}:${r.five_tuple?.src_port||''}`,
  `${r.five_tuple?.dst_ip||'—'}:${r.five_tuple?.dst_port||''}`,
  r.ftp_user||'—',
  r.ftp_trans_type||'—',
  r.ftp_command||'—',
  r.ftp_args||'—',
  `${r.payload_size||0}B`,
  r.ftp_reply_code ? `${r.ftp_reply_code} ${r.ftp_reply_text||''}` : '—',
  r.direction||'—', '—'
]
const tabs: AuditTab[] = [
  { key: 'realtime', label: '实时查询',
    columns: ['时间', 'MAC', '用户名称', '源IP', 'FTP服务器', '登录账号', '传输模式', '命令', '文件路径', '大小', '状态', '链路', '操作'],
    api: '/recent/ftp', mapRow: mapFtp },
  { key: 'overview', label: 'FTP概况', type: 'overview', chartTitle: 'FTP 命令趋势',
    api: '/recent/ftp',
    kpis: [{ label: '总会话数', value: '—' }, { label: '成功登录', value: '—' }, { label: '失败登录', value: '—' }, { label: '上传/下载', value: '—' }],
    miniTables: [{ title: '登录账号', columns: ['账号', '会话数'] }, { title: 'FTP服务器', columns: ['服务器', '会话数'] }, { title: '命令统计', columns: ['命令', '次数'] }],
    mapOverview: (d: any) => {
      const items = d.items || d || []
      const users: Record<string,number> = {}, servers: Record<string,number> = {}, cmds: Record<string,number> = {}
      let ok = 0, fail = 0
      for (const r of items) {
        if (r.ftp_user) users[r.ftp_user] = (users[r.ftp_user]||0)+1
        if (r.ftp_command) cmds[r.ftp_command] = (cmds[r.ftp_command]||0)+1
        const srv = r.five_tuple?.dst_ip || ''; if (srv) servers[srv] = (servers[srv]||0)+1
        if (r.ftp_reply_code === 230) ok++
        if (r.ftp_reply_code === 530) fail++
      }
      const top = (m: Record<string,number>) => Object.entries(m).sort((a,b)=>b[1]-a[1]).slice(0,10).map(([k,v])=>[k,String(v)])
      return {
        kpis: [{ label: '总会话数', value: items.length }, { label: '成功登录', value: ok }, { label: '失败登录', value: fail }, { label: '上传/下载', value: '—' }],
        miniTables: [
          { title: '登录账号', columns: ['账号', '会话数'], rows: top(users) },
          { title: 'FTP服务器', columns: ['服务器', '会话数'], rows: top(servers) },
          { title: '命令统计', columns: ['命令', '次数'], rows: top(cmds) },
        ]
      }
    }
  },
  { key: 'history', label: '历史查询',
    columns: ['时间', 'MAC', '用户名称', '源IP', 'FTP服务器', '登录账号', '命令', '文件路径', '大小', '状态', '链路', '操作'],
    api: '/recent/ftp', mapRow: mapFtp },
]
</script>
