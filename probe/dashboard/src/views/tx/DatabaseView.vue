<template>
  <div class="page">
    <el-card shadow="never">
      <template #header>
        <div class="section-header">
          <el-icon><Coin /></el-icon>
          <span>数据库事务</span>
        </div>
      </template>
      <el-empty description="数据库事务视图开发中">
        <template #image>
          <el-icon :size="64" color="#c0c4cc"><Coin /></el-icon>
        </template>
        <div class="plan-list">
          <div class="plan-item"><el-tag size="small" type="warning">MySQL</el-tag> 查询语句、响应时间、错误码</div>
          <div class="plan-item"><el-tag size="small" type="warning">PostgreSQL</el-tag> 协议帧解析</div>
          <div class="plan-item"><el-tag size="small" type="warning">Redis</el-tag> RESP 协议命令追踪</div>
          <div class="plan-item"><el-tag size="small" type="warning">MongoDB</el-tag> Wire Protocol 操作解析</div>
          <div class="plan-item"><el-tag size="small" type="info">nDPI</el-tag> 已识别 MySQL/PostgreSQL/MongoDB/Redis/MSSQL 等 8 种数据库协议</div>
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
