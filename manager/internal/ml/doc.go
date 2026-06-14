// Package ml 管理模型仓库与推送。
//
// 职责：
//   - 接收 ml-train 流水线产出的 ONNX 模型
//   - 版本化存储（MinIO / S3 / 本地 PV）
//   - 推送到指定探针节点的 ml server
//   - 灰度发布（按租户 / 按探针标签）
//
// 实现节点：M2 阶段。
package ml
