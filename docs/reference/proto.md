# proto/

gRPC Protocol Buffers 定义目录（预留）。

## 状态

**当前仓库无 `.proto` 文件**，也未生成 `*.pb.go`。单探针形态下组件间不使用 gRPC，实际通信方式如下：

| 链路 | 协议 | 说明 |
|------|------|------|
| capture ↔ agent | **SHM SPSC ring + Wire v5 二进制帧** | 零拷贝共享内存，帧类型 Packet/FlowSnapshot/Heartbeat/ColumnBatch，见 [抓包引擎](../architecture/capture.md) |
| agent ↔ netsentry-ml | **HTTP/JSON REST**（`POST /v1/infer`） | ML 推理为可选旁置服务（FastAPI + ONNX），默认 `ml.enabled: false`，**非 gRPC** |
| agent ↔ DeepShield-Server | **HTTPS + JSON**（Uplink / 心跳 / 配置同步 / LLM 代理 / 反向拉取） | 见 [Server 集成](../design/server-integration.md) |
| agent ↔ NetVisor controller | **HTTP 反向代理**（`/api/nv/*`） | agent 转发到本地 NetVisor 后端 |
| agent ↔ 浏览器 | **HTTP/SSE**（REST + `/api/chat` SSE 流） | dashboard 与 API |

> `config.yaml` 的 `manager.endpoint`、`ml.endpoint` 使用 `grpc://` 前缀只是占位写法；Manager 控制面（gRPC）为 **M2 目标态**，尚未实现。

## 规划用途（M2 集中管控）

后续多探针集中管控落地时，可在此目录定义 gRPC 服务：

- 探针注册 / 心跳 / 配置下发（agent ↔ manager）
- 告警事件上报
- 流量统计查询 / 模型分发

## 编译

```bash
# 待 .proto 文件落地后
protoc --go_out=. --go-grpc_out=. proto/**/*.proto
```
