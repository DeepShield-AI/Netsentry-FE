# probe/ml/server/

gRPC / FastAPI server bootstrap。

## 当前

`siteguard_ml/main.py` 里的 FastAPI app 就是 M0 形态。M2 阶段会拆出独立的：

- `grpc_server.py` — gRPC streaming 服务（agent 通过 gRPC 投递特征）
- `http_server.py` — FastAPI（healthcheck、prometheus metrics、调试 API）
- `proto/` — 生成的 `*_pb2.py` / `*_pb2_grpc.py`

## 生成 protobuf 代码（M1+）

```bash
python -m grpc_tools.protoc \
    --python_out=server/proto \
    --grpc_python_out=server/proto \
    --proto_path=../../proto \
    inference.proto
```
