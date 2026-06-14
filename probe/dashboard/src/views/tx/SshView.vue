<template>
  <div class="page">
    <el-card shadow="never">
      <template #header>
        <div class="section-header">
          <el-icon><Key /></el-icon>
          <span>SSH 事务</span>
        </div>
      </template>
      <el-empty description="SSH 事务视图开发中">
        <template #image>
          <el-icon :size="64" color="#c0c4cc"><Key /></el-icon>
        </template>
        <div class="plan-list">
          <div class="plan-item"><el-tag size="small" type="warning">HASSH</el-tag> 客户端/服务端指纹（nDPI 已提取，待暴露）</div>
          <div class="plan-item"><el-tag size="small" type="warning">版本</el-tag> SSH 协议版本与软件标识</div>
          <div class="plan-item"><el-tag size="small" type="warning">弱加密</el-tag> 弱密码套件 / 过期版本检测</div>
          <div class="plan-item"><el-tag size="small" type="warning">暴力破解</el-tag> 高频连接告警关联</div>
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
