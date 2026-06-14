# SiteGuard Console

**Vue 3 + TypeScript + Vite** 浏览器前端。

## 当前状态（M0 骨架）

- ✅ Vite + Vue 3 + TS + vue-router + Pinia 工程能起
- ✅ 主页展示 manager / probe-agent 健康状态
- ⏳ M1 阶段从 `/root/NetVisor/sniffer/frontend/` 迁移组件与视图

## 开发

```bash
pnpm install
pnpm dev        # 默认 :5173，/api 代理到 manager :7090
```

## 构建

```bash
pnpm build      # 产物在 dist/
```

## 路线图

| 阶段 | 工作 |
|---|---|
| M0 | 骨架 + 健康状态 ✅ |
| M1 | 从 NetVisor 迁移 DashboardView / SessionsView / AlertRules 等组件 |
| M2 | 多租户切换、RBAC 路由守卫、设置面板扩展 |
| M3 | 大流量场景性能优化（虚拟滚动、增量查询） |

## 迁移参考

`/root/SiteGuard-planning/asset-migration.md` §3 列出了 NetVisor 前端每个 .vue 文件的迁移路径。
