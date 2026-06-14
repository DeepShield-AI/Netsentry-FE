# siteguard-ml

**Python 长驻 ML 推理服务**，与 `siteguard-agent` 通过 gRPC 通信。

## 职责

- 加载预训练 ONNX 模型（应用分类、异常检测）
- 接收 agent 发来的流特征向量，返回标签 + 置信度
- 模型版本由 Manager 推送，支持热更新

## 安装 & 运行

```bash
# 创建 venv
python3.11 -m venv .venv
. .venv/bin/activate
pip install -e .

# 启动（默认 :7100）
siteguard-ml
# 或
python -m siteguard_ml.main
```

测试：
```bash
curl http://localhost:7100/health
```

## 路线图

| 阶段 | 工作 |
|---|---|
| M0 | FastAPI healthcheck 骨架 ✅ |
| M2 | ONNX Runtime 加载模型 + gRPC server |
| M2 | 批推理（每批 N 个 flow） |
| M3 | 模型版本管理 + 热更新 + Triton 集成（可选） |

## 模型来源

- 训练流水线在仓库根目录的 `ml-train/` 模块
- 训练产物（`.onnx`）放在 `models/` 目录
- Manager 在 M2 阶段实现"模型仓库 → 推送到探针"流程
