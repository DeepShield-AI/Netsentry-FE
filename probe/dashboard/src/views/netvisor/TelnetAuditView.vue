<template><AuditPage title="Telnet审计" :tabs="tabs" /></template>
<script setup lang="ts">
import AuditPage, { type AuditTab } from './AuditPage.vue'
function fmtTs(s: string) { return s ? s.slice(0,19).replace('T',' ') : '—' }
const mapTelnet = (r: any) => [
  fmtTs(r.timestamp), '—', '—',
  `${r.five_tuple?.src_ip||'—'}:${r.five_tuple?.src_port||''}`,
  `${r.five_tuple?.dst_ip||'—'}:${r.five_tuple?.dst_port||''}`,
  r.telnet_user||'—', '—',
  r.telnet_command||'—',
  (r.telnet_output||'—').slice(0,80),
  '—',
  r.method||r.direction||'—',
  r.direction||'—', '—'
]
const tabs: AuditTab[] = [
  { key: 'realtime', label: '实时查询',
    columns: ['时间', 'MAC', '用户名称', '源IP', 'Telnet服务器', '登录账号', '协议等级', '执行命令', '响应', '会话时长', '状态', '链路', '操作'],
    api: '/recent/telnet', mapRow: mapTelnet },
  { key: 'overview', label: 'Telnet概况', type: 'overview', chartTitle: 'Telnet 会话趋势',
    api: '/recent/telnet',
    kpis: [{ label: '总会话数', value: '—' }, { label: '成功登录', value: '—' }, { label: '失败登录', value: '—' }, { label: '异常命令', value: '—' }],
    miniTables: [{ title: '登录账号', columns: ['账号', '会话数'] }, { title: 'Telnet服务器', columns: ['服务器', '会话数'] }, { title: '命令统计', columns: ['命令', '次数'] }],
    mapOverview: (d: any) => {
      const items = d.items || d || []
      const users: Record<string,number> = {}, servers: Record<string,number> = {}, cmds: Record<string,number> = {}
      for (const r of items) {
        if (r.telnet_user) users[r.telnet_user] = (users[r.telnet_user]||0)+1
        if (r.telnet_command) cmds[r.telnet_command] = (cmds[r.telnet_command]||0)+1
        const srv = r.five_tuple?.dst_ip || ''; if (srv) servers[srv] = (servers[srv]||0)+1
      }
      const top = (m: Record<string,number>) => Object.entries(m).sort((a,b)=>b[1]-a[1]).slice(0,10).map(([k,v])=>[k,String(v)])
      return {
        kpis: [{ label: '总会话数', value: items.length }, { label: '成功登录', value: '—' }, { label: '失败登录', value: '—' }, { label: '异常命令', value: '—' }],
        miniTables: [
          { title: '登录账号', columns: ['账号', '会话数'], rows: top(users) },
          { title: 'Telnet服务器', columns: ['服务器', '会话数'], rows: top(servers) },
          { title: '命令统计', columns: ['命令', '次数'], rows: top(cmds) },
        ]
      }
    }
  },
  { key: 'history', label: '历史查询',
    columns: ['时间', 'MAC', '用户名称', '源IP', 'Telnet服务器', '登录账号', '执行命令', '协议等级', '状态', '链路', '操作'],
    api: '/recent/telnet', mapRow: mapTelnet },
]
</script>
