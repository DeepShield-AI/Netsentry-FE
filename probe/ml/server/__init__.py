"""gRPC / FastAPI server entry for siteguard-ml.

当前结构：
- ``siteguard_ml/`` 包内部的纯 Python 业务逻辑（M2 加 inference 模块）
- 这里 ``server/`` 目录承载 gRPC server bootstrap、proto 生成代码、FastAPI ASGI app
"""
