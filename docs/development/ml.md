# ml/

机器学习模块，包含训练和推理两部分。

## 当前实现

### Agent 侧 ML 推理（已实现）

Agent 内置 ML 推理 client 和 worker（`internal/ml/`）：

- **client.go**：gRPC client，连接外部 ML 推理服务
- **worker.go**：后台 worker，从流特征队列消费 → 调用推理 → 写回结果
- 与 ClickHouse `flow_features` 表联动，自动提取特征向量送推理

### Flowfeat 流特征提取（已实现）

`probe/flowfeat`（C++ + PcapPlusPlus + FFTW3）对全流量 PCAP 段分析产出：

- Zeek conn.log 风格基础字段（conn_state、history、service）
- tcptrace 风格 TCP 统计（重传、RTT）
- 包长 / IAT / RTT 分布的统计量（均值、偏度、峰度、分位数）
- IAT 序列的 FFT top-10 频率特征
- Bulk 传输模式特征

特征存储在 ClickHouse `flow_features` 表，供 ML 消费。

## 规划

### 训练（离线）

| 任务 | 输入 | 输出 |
|------|------|------|
| 应用分类 | 流特征 (flowfeat JSON) | `app_classify.onnx` |
| 异常检测 | 流量统计 + 时间窗 | `anomaly_detect.onnx` |
| 加密代理识别 | TLS 元数据 + 时序特征 | `proxy_detect.onnx` |

### 推理服务（M2 目标）

- FastAPI + ONNX Runtime 独立服务
- 加载 ONNX 模型，接收 agent 发来的流特征向量
- 返回分类标签 + 置信度
- 支持模型热更新

## 数据来源

`probe/flowfeat` 提取的 Zeek-style JSON 流特征，存储在 ClickHouse `flow_features` 表中。
