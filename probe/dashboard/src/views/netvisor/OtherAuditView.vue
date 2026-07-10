<template><AuditPage title="其他审计" :tabs="tabs" /></template>
<script setup lang="ts">
import AuditPage, { type AuditTab } from './AuditPage.vue'

function fmtTs(s: string) { return s ? s.slice(0,19).replace('T',' ') : '—' }
function ipPort(ip: string, port: number) { return `${ip||'—'}:${port||'—'}` }

const tabs: AuditTab[] = [
  // ── SSH ──
  { key: 'ssh-rt', label: 'SSH实时',
    columns: ['时间', 'MAC', '用户名称', '源IP', 'SSH服务器', '端口', '账号', '认证方式', '客户端版本', '服务端版本', '登录结果', '会话时长', '链路'],
    api: '/recent/ssh',
    mapRow: (r: any) => [fmtTs(r.timestamp), '—', '—', ipPort(r.five_tuple?.src_ip, r.five_tuple?.src_port), ipPort(r.five_tuple?.dst_ip, r.five_tuple?.dst_port), r.five_tuple?.dst_port||'22', r.auth_user||'—', r.ssh_auth_method||'—', r.ssh_client_version||'—', r.ssh_server_version||'—', r.auth_result||'—', '—', '—'] },
  { key: 'ssh-hist', label: 'SSH历史',
    columns: ['时间', 'MAC', '用户名称', '源IP', 'SSH服务器', '端口', '账号', '认证方式', '客户端版本', '服务端版本', '登录结果', '会话时长', '链路'],
    api: '/history/ssh',
    mapRow: (r: any) => [fmtTs(r.timestamp), '—', '—', ipPort(r.five_tuple?.src_ip, r.five_tuple?.src_port), ipPort(r.five_tuple?.dst_ip, r.five_tuple?.dst_port), r.five_tuple?.dst_port||'22', r.auth_user||'—', r.ssh_auth_method||'—', r.ssh_client_version||'—', r.ssh_server_version||'—', r.auth_result||'—', '—', '—'] },

  // ── Syslog ──
  { key: 'syslog-rt', label: 'Syslog实时',
    columns: ['时间', 'MAC', '用户名称', '源IP', '目标IP', '设施(Facility)', '级别(Severity)', '主机名', '标签', '消息', '链路'],
    api: '/recent/syslog',
    mapRow: (r: any) => [fmtTs(r.timestamp), '—', '—', ipPort(r.five_tuple?.src_ip, r.five_tuple?.src_port), ipPort(r.five_tuple?.dst_ip, r.five_tuple?.dst_port), r.syslog_facility||'—', r.syslog_severity||'—', r.syslog_hostname||'—', r.syslog_tag||'—', r.syslog_message||'—', '—'] },
  { key: 'syslog-hist', label: 'Syslog历史',
    columns: ['时间', 'MAC', '用户名称', '源IP', '目标IP', '设施(Facility)', '级别(Severity)', '主机名', '标签', '消息', '链路'],
    api: '/history/syslog',
    mapRow: (r: any) => [fmtTs(r.timestamp), '—', '—', ipPort(r.five_tuple?.src_ip, r.five_tuple?.src_port), ipPort(r.five_tuple?.dst_ip, r.five_tuple?.dst_port), r.syslog_facility||'—', r.syslog_severity||'—', r.syslog_hostname||'—', r.syslog_tag||'—', r.syslog_message||'—', '—'] },

  // ── NetBIOS ──
  { key: 'netbios-rt', label: 'NetBIOS实时',
    columns: ['时间', 'MAC', '用户名称', '源IP', '目标IP', '协议', 'NetBIOS名称', '服务类型', '操作(Op)', '资源', '状态', '链路'],
    api: '/recent/netbios',
    mapRow: (r: any) => [fmtTs(r.timestamp), '—', '—', ipPort(r.five_tuple?.src_ip, r.five_tuple?.src_port), ipPort(r.five_tuple?.dst_ip, r.five_tuple?.dst_port), r.five_tuple?.protocol||'—', r.nbns_name||'—', r.nbns_service||'—', r.nbns_operation||'—', r.nbns_resource||'—', r.nbns_status||'—', '—'] },
  { key: 'netbios-hist', label: 'NetBIOS历史',
    columns: ['时间', 'MAC', '用户名称', '源IP', '目标IP', '协议', 'NetBIOS名称', '服务类型', '操作(Op)', '资源', '状态', '链路'],
    api: '/history/netbios',
    mapRow: (r: any) => [fmtTs(r.timestamp), '—', '—', ipPort(r.five_tuple?.src_ip, r.five_tuple?.src_port), ipPort(r.five_tuple?.dst_ip, r.five_tuple?.dst_port), r.five_tuple?.protocol||'—', r.nbns_name||'—', r.nbns_service||'—', r.nbns_operation||'—', r.nbns_resource||'—', r.nbns_status||'—', '—'] },
]
</script>
