# proto/

**所有 .proto 集中目录**。protoc 编译产物分发到各语言模块。

## 布局

```
proto/
├── common/             共享类型
│   └── types.proto       FiveTuple / Timestamp / TenantContext
│
├── probe/              probe ↔ manager
│   ├── probe.proto       Register / Heartbeat / ConfigStream
│   └── alert.proto       AlertEvent push
│
├── ml/                 probe agent ↔ ml server
│   └── inference.proto   Predict (batch + streaming)
│
├── console/            console ↔ manager
│   ├── query.proto       会话/告警/统计查询
│   └── admin.proto       用户/租户/规则管理
│
└── buf.yaml            buf.build 配置（lint + breaking detection）
```

## 编译

```bash
make proto      # 一次性编出 Go / Python / TS
```

输出位置：
- Go:  `probe/agent/internal/api/pb/`、`manager/internal/api/pb/`
- Py:  `probe/ml/server/proto/`
- TS:  `console/src/proto/`

## 工具

- **buf** (https://buf.build/) — lint + breaking change detection
- **protoc-gen-go** + **protoc-gen-go-grpc** — Go 代码
- **grpc_tools.protoc** — Python 代码
- **ts-proto** 或 **bufbuild/protobuf-es** — TS 代码

## 实施节点：M1

M0 阶段 main.go 是 HTTP healthcheck 不需要 proto。M1 起所有跨进程接口走 gRPC。
