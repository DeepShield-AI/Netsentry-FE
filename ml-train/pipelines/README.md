# ml-train/pipelines/

**生产化训练流水线**，可重现、可版本化。

约定：
- 每个任务一个子包（`app_classify/` / `anomaly_detect/` / `proxy_detect/`）
- 每个子包提供：
  - `prepare_data.py`   数据集准备 + 标签校验
  - `train.py`          训练入口，配置走 YAML
  - `evaluate.py`       离线评估（confusion matrix、ROC、AUC）
  - `export_onnx.py`    导出 ONNX + 验证推理输出一致性
  - `configs/`          训练超参数
- 共用工具放 `common/`

## 流水线编排

M2 阶段决定：MLflow / DVC / Kubeflow / 纯 Makefile。
当前倾向**纯 Makefile + DVC**（不引入额外平台依赖）。

## 模型出库

训练完成的 `.onnx` 上传到 MinIO（`s3://siteguard-models/`），同时调 Manager API 注册模型版本。
