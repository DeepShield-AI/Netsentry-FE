# tests/e2e/

**端到端 UI 测试**——浏览器视角的功能验证。

## 工具

**Playwright**（推荐）或 Cypress。Playwright 支持多浏览器、并行、auto-wait 更智能。

## 用例分类

| 类别 | 例子 |
|---|---|
| 登录 | 正常登录、错误密码、租户切换 |
| 看板 | 流量看板加载、数据刷新、时间窗切换 |
| 规则管理 | 创建/编辑/删除规则，验证生效 |
| 告警 | 告警列表 / 确认 / 备注 |
| 探针管理 | 探针列表 / 上下线 / 配置下发 |
| 权限 | RBAC 各角色可见性 |

## 运行

```bash
# 起完整栈
make -C ../.. run-dev

# 装 playwright
pnpm i -D @playwright/test
pnpm exec playwright install

# 跑
pnpm exec playwright test
```

## 目录布局

```
e2e/
├── playwright.config.ts
├── fixtures/           种子数据 / mock 流量
├── login.spec.ts
├── dashboard.spec.ts
├── alert-rules.spec.ts
└── multi-tenant.spec.ts
```

实施节点：**M2 阶段**（M0/M1 还没有完整功能可点）。
