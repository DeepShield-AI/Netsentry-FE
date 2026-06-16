# proto/

gRPC Protocol Buffers 定义目录（预留）。

## 状态

当前为空，尚未定义 `.proto` 文件。单探针模式下组件间通过 SHM IPC 和本地 HTTP 通信，暂不需要 gRPC。

## 规划用途

后续如需多探针集中管控或跨节点通信，可在此目录定义：

- 探针注册 / 心跳 / 配置下发
- 告警事件上报
- 流量统计查询

## 编译

```bash
# 待 .proto 文件落地后
protoc --go_out=. --go-grpc_out=. proto/**/*.proto
```
