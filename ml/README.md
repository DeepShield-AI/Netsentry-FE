# ml/

机器学习训练目录（预留）。

## 规划

| 任务 | 输入 | 输出 |
|------|------|------|
| 应用分类 | 流特征 (flowfeat JSON) | `app_classify.onnx` |
| 异常检测 | 流量统计 + 时间窗 | `anomaly_detect.onnx` |
| 加密代理识别 | TLS 元数据 + 时序特征 | `proxy_detect.onnx` |

## 数据来源

`probe/flowfeat` 提取的 Zeek-style JSON 流特征，存储在 ClickHouse `flow_features` 表中。
