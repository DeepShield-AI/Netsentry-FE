# ml/

机器学习模块（预留），包含训练和推理两部分。

## 规划

### 训练（离线）

| 任务 | 输入 | 输出 |
|------|------|------|
| 应用分类 | 流特征 (flowfeat JSON) | `app_classify.onnx` |
| 异常检测 | 流量统计 + 时间窗 | `anomaly_detect.onnx` |
| 加密代理识别 | TLS 元数据 + 时序特征 | `proxy_detect.onnx` |

### 推理（在线服务）

- 加载 ONNX 模型，接收 agent 发来的流特征向量
- 返回分类标签 + 置信度
- 支持模型热更新

## 数据来源

`probe/flowfeat` 提取的 Zeek-style JSON 流特征，存储在 ClickHouse `flow_features` 表中。
