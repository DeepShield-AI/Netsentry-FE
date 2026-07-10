<template><AuditPage title="用户认证" :tabs="tabs" /></template>
<script setup lang="ts">
import AuditPage, { type AuditTab } from './AuditPage.vue'
function fmtTs(s: string) { return s ? s.slice(0,19).replace('T',' ') : '—' }
const mapAuth = (r: any) => [
  `${r.five_tuple?.src_ip||'—'}:${r.five_tuple?.src_port||''}`,
  '—', '—',
  r.auth_user||'—',
  r.auth_proto||r.type||'—',
  r.method||'—',
  r.auth_result||'—',
  r.direction||'—',
  fmtTs(r.timestamp)
]
const tabs: AuditTab[] = [
  { key: 'overview', label: '实时概况', type: 'overview', chartTitle: '用户认证趋势',
    api: '/recent/auth',
    kpis: [{ label: '在线用户', value: '—' }, { label: '登录成功', value: '—' }, { label: '登录失败', value: '—' }, { label: '认证方式数', value: '—' }],
    miniTables: [{ title: 'Top 用户', columns: ['用户名称', '登录次数'] }, { title: '登录来源IP', columns: ['用户IP', '登录次数'] }, { title: '日志类型分布', columns: ['日志类型', '次数'] }],
    mapOverview: (d: any) => {
      const items = d.items || d || []
      const users: Record<string,number> = {}, ips: Record<string,number> = {}, protos: Record<string,number> = {}
      for (const r of items) {
        if (r.auth_user) users[r.auth_user] = (users[r.auth_user]||0)+1
        const ip = r.five_tuple?.src_ip || ''; if (ip) ips[ip] = (ips[ip]||0)+1
        const p = r.auth_proto || r.type || ''; if (p) protos[p] = (protos[p]||0)+1
      }
      const top = (m: Record<string,number>) => Object.entries(m).sort((a,b)=>b[1]-a[1]).slice(0,10).map(([k,v])=>[k,String(v)])
      return {
        kpis: [{ label: '在线用户', value: Object.keys(users).length }, { label: '登录成功', value: '—' }, { label: '登录失败', value: '—' }, { label: '认证方式数', value: Object.keys(protos).length }],
        miniTables: [
          { title: 'Top 用户', columns: ['用户名称', '登录次数'], rows: top(users) },
          { title: '登录来源IP', columns: ['用户IP', '登录次数'], rows: top(ips) },
          { title: '日志类型分布', columns: ['日志类型', '次数'], rows: top(protos) },
        ]
      }
    }
  },
  { key: 'logs', label: '认证日志',
    columns: ['用户地址', 'MAC', 'MAC厂商', '用户名称', '日志类型', '认证方式', '结果', '链路', '操作时间'],
    filters: [{ label: '账号' }, { label: 'MAC' }, { label: '日志类型', kind: 'select' }, { label: '用户IP' }, { label: '链路', kind: 'select' }],
    api: '/recent/auth', mapRow: mapAuth },
]
</script>
