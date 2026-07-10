<template><AuditPage title="数据库审计" :tabs="tabs" /></template>
<script setup lang="ts">
import AuditPage, { type AuditTab } from './AuditPage.vue'
function fmtTs(s: string) { return s ? s.slice(0,19).replace('T',' ') : '—' }
const mapDB = (r: any) => [
  fmtTs(r.timestamp), '—', '—',
  `${r.five_tuple?.src_ip||'—'}:${r.five_tuple?.src_port||''}`,
  `${r.five_tuple?.dst_ip||'—'}`,
  String(r.five_tuple?.dst_port||''),
  r.db_type||'—',
  r.db_name||'—',
  r.db_user||'—',
  (r.db_query||'—').slice(0,80),
  '—', '—',
  r.method||'—',
  r.direction||'—', '—'
]
const tabs: AuditTab[] = [
  { key: 'realtime-sessions', label: '实时会话',
    columns: ['时间', 'MAC', '用户名称', '源IP', '数据库服务器', '端口', 'DB类型', '数据库名', '登录账号', 'SQL 语句', '影响行数', '响应时间(ms)', '状态', '链路', '操作'],
    api: '/recent/db', mapRow: mapDB },
  { key: 'realtime-overview', label: '实时概况', type: 'overview', chartTitle: 'SQL 执行趋势',
    api: '/recent/db',
    kpis: [{ label: '总 SQL 数', value: '—' }, { label: '慢 SQL', value: '—' }, { label: '错误 SQL', value: '—' }, { label: '连接数', value: '—' }],
    miniTables: [{ title: 'Top 数据库', columns: ['数据库', 'SQL 数'] }, { title: 'Top 账号', columns: ['账号', 'SQL 数'] }, { title: 'DB 类型分布', columns: ['类型', '会话数'] }],
    mapOverview: (d: any) => {
      const items = d.items || d || []
      const dbs: Record<string,number> = {}, users: Record<string,number> = {}, types: Record<string,number> = {}
      let errors = 0
      for (const r of items) {
        if (r.db_name) dbs[r.db_name] = (dbs[r.db_name]||0)+1
        if (r.db_user) users[r.db_user] = (users[r.db_user]||0)+1
        if (r.db_type) types[r.db_type] = (types[r.db_type]||0)+1
        if (r.method === 'ERROR') errors++
      }
      const top = (m: Record<string,number>) => Object.entries(m).sort((a,b)=>b[1]-a[1]).slice(0,10).map(([k,v])=>[k,String(v)])
      return {
        kpis: [{ label: '总 SQL 数', value: items.length }, { label: '慢 SQL', value: '—' }, { label: '错误 SQL', value: errors }, { label: '连接数', value: '—' }],
        miniTables: [
          { title: 'Top 数据库', columns: ['数据库', 'SQL 数'], rows: top(dbs) },
          { title: 'Top 账号', columns: ['账号', 'SQL 数'], rows: top(users) },
          { title: 'DB 类型分布', columns: ['类型', '会话数'], rows: top(types) },
        ]
      }
    }
  },
  { key: 'history-sessions', label: '历史会话',
    columns: ['时间', 'MAC', '用户名称', '源IP', '数据库服务器', 'DB类型', '数据库名', '登录账号', 'SQL 语句', '影响行数', '响应时间(ms)', '状态', '链路', '操作'],
    api: '/recent/db', mapRow: mapDB },
  { key: 'history-overview', label: '历史概况', type: 'overview', chartTitle: '历史 SQL 趋势',
    api: '/recent/db',
    kpis: [{ label: '会话总数', value: '—' }, { label: '慢 SQL', value: '—' }, { label: '错误 SQL', value: '—' }, { label: '涉及数据库', value: '—' }],
    miniTables: [{ title: 'Top 数据库', columns: ['数据库', 'SQL 数'] }, { title: 'Top 账号', columns: ['账号', 'SQL 数'] }] },
  { key: 'sql-analysis', label: 'SQL分析',
    columns: ['SQL 指纹', 'DB 类型', '数据库', '执行次数', '平均耗时(ms)', '最大耗时(ms)', '错误次数', '最近执行'] },
]
</script>
