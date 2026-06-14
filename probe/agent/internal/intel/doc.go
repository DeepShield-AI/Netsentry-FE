// Package intel 是威胁情报子系统的根。
//
// 子包：
//   - ja3/      JA3 / 证书 SHA1 黑名单（M1，从 NetVisor sslblacklist 迁）
//   - maltrail/ Maltrail UDP sensor 接收 + 情报源同步（M1，从 NetVisor 迁）
//
// 迁移参考：/root/SiteGuard-planning/asset-migration.md §1.6
package intel
