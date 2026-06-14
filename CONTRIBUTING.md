# Contributing to SiteGuard

## 前置阅读

1. `README.md` — 仓库总览
2. `docs/ARCHITECTURE.md` — 架构与 ADR
3. `docs/DEVELOPMENT.md` — 开发者指南
4. `docs/ROADMAP.md` — 里程碑节奏

## 提交流程

1. 从 `main` 切分支：`feature/<short-name>` 或 `fix/<short-name>` 或 `docs/<short-name>`
2. 本地跑：
   - `make fmt && make vet`
   - `make test`
   - 各语言 lint 通过
3. 提交：约定式 commit message（见 `docs/DEVELOPMENT.md`）
4. 提 MR，至少 1 个 reviewer + CI 通过
5. **Squash merge** 到 main，不要 rebase merge 或 merge commit

## 代码 review 关注点

- 是否引入新的全局可变状态
- hot path 上是否有锁 / 分配 / `fmt.Sprintf`
- 是否破坏现有 ADR（破坏需先讨论改 ADR）
- 测试覆盖：新功能必须带单元测试 + 至少一个集成测试用例

## ADR 流程

新增/修改架构决策：
1. 在 `docs/architecture/adr/` 下新建 `ADR-NNN-title.md`
2. 模板：背景 / 决定 / 理由 / 状态 / 影响
3. PR 同时更新 `docs/ARCHITECTURE.md` 第三节摘要

## 不接受

- 跨多个无关模块的 mega-PR
- 不带说明的二进制文件
- 把 NetVisor 代码原样拷过来不改 import 路径（参见 `scripts/bootstrap-from-netvisor.sh`）
- "我觉得这样更优雅"的纯重构（除非配评测数据）
