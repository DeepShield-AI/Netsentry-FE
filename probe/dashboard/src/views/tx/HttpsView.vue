<template>
  <div class="page">
    <el-card shadow="never">
      <template #header>
        <div class="section-header">
          <el-icon><Lock /></el-icon>
          <span>HTTPS 事务</span>
        </div>
      </template>
      <el-empty description="HTTPS (TLS) 事务视图开发中">
        <template #image>
          <el-icon :size="64" color="#c0c4cc"><Lock /></el-icon>
        </template>
        <div class="plan-list">
          <div class="plan-item"><el-tag size="small" type="success">TLS 会话</el-tag> JA3 指纹、SNI、证书 SHA1（已采集）</div>
          <div class="plan-item"><el-tag size="small" type="warning">TLS 版本</el-tag> 协议版本分布统计（计划中）</div>
          <div class="plan-item"><el-tag size="small" type="warning">证书详情</el-tag> 颁发者、有效期、弱加密检测（计划中）</div>
          <div class="plan-item"><el-tag size="small" type="warning">JA3S</el-tag> 服务端指纹匹配（计划中）</div>
        </div>
      </el-empty>
    </el-card>
  </div>
</template>

<style scoped>
.section-header { display: flex; align-items: center; gap: 8px; font-weight: 600; }
.plan-list { text-align: left; margin-top: 16px; }
.plan-item { padding: 6px 0; font-size: 13px; color: var(--el-text-color-regular); display: flex; align-items: center; gap: 8px; }
</style>
