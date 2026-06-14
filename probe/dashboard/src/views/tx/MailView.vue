<template>
  <div class="page">
    <el-card shadow="never">
      <template #header>
        <div class="section-header">
          <el-icon><Message /></el-icon>
          <span>邮件事务</span>
        </div>
      </template>
      <el-empty description="邮件事务视图开发中">
        <template #image>
          <el-icon :size="64" color="#c0c4cc"><Message /></el-icon>
        </template>
        <div class="plan-list">
          <div class="plan-item"><el-tag size="small" type="warning">SMTP</el-tag> 发送方、接收方、主题提取</div>
          <div class="plan-item"><el-tag size="small" type="warning">IMAP/POP3</el-tag> 邮件收取会话追踪</div>
          <div class="plan-item"><el-tag size="small" type="warning">SMTPS</el-tag> 加密邮件传输识别</div>
          <div class="plan-item"><el-tag size="small" type="warning">钓鱼检测</el-tag> 可疑发件人/附件告警</div>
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
