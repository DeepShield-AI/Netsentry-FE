# ml-train/notebooks/

**探索性 Jupyter notebooks**。

约定：
- 命名 `NN-topic.ipynb`，NN 是顺序号（`01-data-overview.ipynb`、`02-feature-eda.ipynb` ...）
- 数据集**不入仓库**（用相对路径指 `../data/`，gitignored）
- 上线流程：notebook 验证可行后 → 重写为 `pipelines/*` 的生产脚本 → 删除 notebook 或归档到 `archive/`

## 起步（M2）

待新建：
- `01-pcap-feature-eda.ipynb`         流量特征探索（包间隔、字节熵、FFT bin）
- `02-app-classify-baseline.ipynb`    RandomForest baseline（继承 NetVisor）
- `03-app-classify-xgboost.ipynb`     XGBoost 对比
- `04-app-classify-onnx-export.ipynb` ONNX 导出验证
