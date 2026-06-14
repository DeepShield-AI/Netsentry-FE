// Package alert 是告警引擎。
//
// 设计原则（M2）：
//   - 启动时把规则从 Manager 拉到内存，编译成索引
//     · 精确字段匹配：hash map O(1)
//     · 字符串/正则模式：Hyperscan（Intel SIMD，多模式同时匹配）
//     · 复合条件：DAG 求值
//   - 规则更新走原子指针替换，零停机
//   - **绝对不每包查 SQL**（NetVisor 的反例）
//
// 迁移参考：/root/SiteGuard-planning/asset-migration.md §1.4
package alert
