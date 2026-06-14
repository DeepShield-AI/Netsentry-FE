# SiteGuard ML Training

**离线训练流水线**，不参与生产部署。产物是 `.onnx` 模型文件，由 Manager 推送到探针 ml server。

## 任务清单（M2）

| 任务 | 输入 | 输出 |
|---|---|---|
| 应用分类 | 流量 PCAP + 应用标签 | `app_classify.onnx` |
| 异常检测 | 流量统计特征 + 时间窗 | `anomaly_detect.onnx` |
| 加密代理识别 | TLS 元数据 + 时序特征 | `proxy_detect.onnx` |

## 目录结构（待填充）

```
ml-train/
├── pyproject.toml
├── data/                  原始数据集 + 标注（gitignored）
│   ├── pcap/
│   └── labels.csv
├── notebooks/             探索性分析、模型评估
├── pipelines/             生产化训练脚本
│   ├── app_classify/
│   ├── anomaly_detect/
│   └── common/
└── models/                训练产物（gitignored，归档到对象存储）
```

## 资产继承

NetVisor 的特征工程（`sniffer/lzprobe/pcap_parser` 的 FFT 特征定义）在 M2 阶段以 Go 实现重写并对齐。

如果 NetVisor 留下了已训练的 `RF_app.pkl`，可在 M1 末做一次评估并决定：
- 直接转 ONNX 复用（短期方案）
- 重新训练 + 重设计标签体系（推荐）
