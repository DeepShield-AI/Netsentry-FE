# probe/ml/models/

**ONNX 模型文件存放目录**。

## 命名约定

```
models/
├── app_classify_v1.onnx           应用分类，v1
├── app_classify_v2.onnx           应用分类，v2（灰度中）
├── anomaly_detect_v1.onnx         异常检测
├── proxy_detect_v1.onnx           加密代理识别
└── manifest.json                  当前激活模型列表
```

`manifest.json`：
```json
{
  "active": {
    "app_classify":    "app_classify_v1.onnx",
    "anomaly_detect":  "anomaly_detect_v1.onnx"
  }
}
```

## 分发

生产环境模型文件**不入仓库**，由 Manager 推送到探针，落到本目录。
开发态可手动放，便于 `siteguard-ml` 启动加载。

`.gitignore` 已排除 `*.onnx`。
