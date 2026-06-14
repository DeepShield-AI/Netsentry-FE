"""SiteGuard ML 推理服务（M0 骨架）。

当前实现：仅 FastAPI healthcheck，不加载模型。
路线图：
    M2 - 加载 ONNX 模型（应用分类、异常检测）
    M2 - gRPC server 接收 probe-agent 发来的特征向量
    M3 - 批推理 + 模型热更新
"""
from __future__ import annotations

import time

from fastapi import FastAPI

from . import __version__

APP_NAME = "siteguard-ml"
STARTED_AT = time.time()

app = FastAPI(title=APP_NAME, version=__version__)


@app.get("/health")
def health() -> dict[str, str]:
    return {
        "service": APP_NAME,
        "version": __version__,
        "status": "ok",
        "uptime_seconds": f"{time.time() - STARTED_AT:.1f}",
    }


@app.get("/version")
def version() -> dict[str, str]:
    return {"service": APP_NAME, "version": __version__}


def main() -> None:
    import uvicorn

    uvicorn.run("siteguard_ml.main:app", host="0.0.0.0", port=7100, reload=False)


if __name__ == "__main__":
    main()
