<script setup lang="ts">
import { ref, onMounted } from "vue";

const managerStatus = ref<"unknown" | "ok" | "fail">("unknown");
const agentStatus = ref<"unknown" | "ok" | "fail">("unknown");

async function ping(url: string): Promise<boolean> {
  try {
    const r = await fetch(url);
    return r.ok;
  } catch {
    return false;
  }
}

onMounted(async () => {
  managerStatus.value = (await ping("/api/health")) ? "ok" : "fail";
  // 直连 agent 端口（开发态）
  agentStatus.value = (await ping("http://127.0.0.1:7080/health")) ? "ok" : "fail";
});
</script>

<template>
  <div class="home">
    <h2>SiteGuard 控制台 · M0 骨架</h2>
    <p class="subtitle">完整功能将在 M1+ 阶段逐步上线</p>

    <section class="status">
      <h3>组件健康</h3>
      <ul>
        <li>
          Manager (/api/health):
          <span :class="['badge', managerStatus]">{{ managerStatus }}</span>
        </li>
        <li>
          Probe Agent (:7080/health):
          <span :class="['badge', agentStatus]">{{ agentStatus }}</span>
        </li>
      </ul>
    </section>

    <section class="roadmap">
      <h3>下一步</h3>
      <ol>
        <li>M0: 验证三个进程能起来（manager / agent / console），健康检查通</li>
        <li>M1: 从 NetVisor 迁移协议解析、Vue 组件、告警 schema</li>
        <li>M2: capture sidecar + ClickHouse + ML 推理服务</li>
        <li>M3: 10G GA</li>
      </ol>
    </section>
  </div>
</template>

<style scoped>
.home {
  max-width: 800px;
}
.subtitle {
  color: #6b7280;
  margin-top: 4px;
}
.status,
.roadmap {
  margin-top: 24px;
  padding: 16px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05);
}
.status h3,
.roadmap h3 {
  margin: 0 0 12px 0;
  font-size: 16px;
}
.status ul {
  list-style: none;
  padding: 0;
  margin: 0;
}
.status li {
  padding: 6px 0;
}
.badge {
  display: inline-block;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 500;
  margin-left: 6px;
}
.badge.unknown { background: #f3f4f6; color: #6b7280; }
.badge.ok { background: #d1fae5; color: #065f46; }
.badge.fail { background: #fee2e2; color: #991b1b; }
.roadmap ol {
  margin: 0;
  padding-left: 20px;
  color: #374151;
}
.roadmap li {
  padding: 4px 0;
}
</style>
