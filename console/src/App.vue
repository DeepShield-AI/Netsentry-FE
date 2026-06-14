<script setup lang="ts">
import { ref } from "vue";

const appName = "SiteGuard Console";
const version = ref("0.0.1-skeleton");
</script>

<template>
  <div class="app">
    <header class="header">
      <h1>{{ appName }}</h1>
      <span class="version">v{{ version }}</span>
    </header>
    <main class="main">
      <router-view />
    </main>
  </div>
</template>

<style scoped>
.app {
  font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  min-height: 100vh;
  background: #f5f7fa;
}
.header {
  display: flex;
  align-items: baseline;
  gap: 12px;
  padding: 16px 24px;
  background: #1f2937;
  color: #fff;
}
.header h1 {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
}
.version {
  font-size: 12px;
  opacity: 0.6;
}
.main {
  padding: 24px;
}
</style>
