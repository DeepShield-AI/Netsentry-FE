<template><AuditPage title="HTTPS审计" :tabs="tabs" /></template>
<script setup lang="ts">
import AuditPage, { type AuditTab } from './AuditPage.vue'
function fmtTs(s: string) { return s ? s.slice(0,19).replace('T',' ') : '—' }
const tabs: AuditTab[] = [
  { key: 'diagnosis', label: 'HTTPS诊断',
    columns: ['时间', 'MAC', '用户名称', '源IP', '目标IP', 'SNI域名', 'TLS版本', '密码套件', '证书主体', '证书颁发者', '有效期', '异常', '链路'],
    api: '/recent/tls',
    mapRow: (r: any) => [fmtTs(r.timestamp), '—', '—', `${r.five_tuple?.src_ip}:${r.five_tuple?.src_port}`, `${r.five_tuple?.dst_ip}:${r.five_tuple?.dst_port}`, r.sni||r.domain||'—', r.tls_version||'—', r.cipher_suite||'—', r.cert_subject||'—', r.cert_issuer||'—', '—', '—', '—'] },
  { key: 'sessions', label: 'HTTPS会话',
    columns: ['时间', 'MAC', 'MAC厂商', '用户名称', '源IP', '目标IP', 'SNI域名', 'TLS版本', '密码套件', 'ALPN', '证书指纹', 'JA3', '上行流量', '下行流量', '链路', '操作'],
    api: '/recent/tls',
    mapRow: (r: any) => [fmtTs(r.timestamp), '—', '—', '—', `${r.five_tuple?.src_ip}:${r.five_tuple?.src_port}`, `${r.five_tuple?.dst_ip}:${r.five_tuple?.dst_port}`, r.sni||r.domain||'—', r.tls_version||'—', r.cipher_suite||'—', r.alpn||'—', (r.cert_fingerprint||'—').slice(0,16), (r.ja3||'—').slice(0,16), '—', '—', '—', '—'] },
]
</script>
