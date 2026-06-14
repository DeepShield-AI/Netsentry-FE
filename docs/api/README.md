# docs/api/

API 规范。

## 计划文档（M1+）

| 文档 | 内容 | 阶段 |
|---|---|---|
| `grpc-probe-manager.md`     | probe agent ↔ Manager 接口（register/heartbeat/config/alert push） | M1 |
| `grpc-agent-ml.md`          | probe agent → ml server 推理接口 | M2 |
| `http-console-manager.md`   | 浏览器 Console → Manager 的 REST API | M1 |
| `webhook-soar.md`           | SOAR 联动 webhook 规范 | M4 |

## proto 源文件位置

```
/proto/                    顶层 .proto 集中
├── common/                共享类型 (FiveTuple, FlowMetric, etc.)
├── probe/                 probe ↔ manager
├── ml/                    agent ↔ ml
└── console/               console ↔ manager (HTTP gateway 自动转 REST)
```

build：`make proto` 同时生成 Go / Python / TS 代码（M1 起）。

## OpenAPI 规范

HTTP API 用 protoc-gen-openapiv2 自动生成 `openapi.yaml`，挂在 Manager `/swagger` 端点。
