# SiteGuard top-level Makefile
# 入口：make build / make run-dev / make test

.PHONY: all build clean test run-dev \
        probe-agent probe-capture probe-ml \
        console \
        proto fmt vet \
        docs docs-serve docs-clean

BIN_DIR := bin
GO      := go
CARGO   := cargo
PNPM    := pnpm
PYTHON  := python3

# ─── 顶层 ────────────────────────────────────────────────────────────────
all: build

build: probe-agent
	@echo "[siteguard] build done"

clean:
	rm -rf $(BIN_DIR) probe/agent/$(BIN_DIR) console/dist console/node_modules
	cd probe/capture && $(CARGO) clean || true

test:
	cd probe/agent && $(GO) test ./...

fmt:
	cd probe/agent && $(GO) fmt ./...

vet:
	cd probe/agent && $(GO) vet ./...

# ─── Probe Agent (Go) ────────────────────────────────────────────────────
probe-agent:
	@mkdir -p $(BIN_DIR)
	cd probe/agent && $(GO) build -o ../../$(BIN_DIR)/siteguard-agent ./cmd/agent

# ─── Probe Capture (Rust) ────────────────────────────────────────────────
probe-capture:
	@mkdir -p $(BIN_DIR)
	cd probe/capture && $(CARGO) build --release
	cp probe/capture/target/release/siteguard-capture $(BIN_DIR)/siteguard-capture || true

# ─── Probe ML (Python) ───────────────────────────────────────────────────
probe-ml:
	cd probe/ml && $(PYTHON) -m venv .venv && \
		.venv/bin/pip install -e .

# ─── Console (Vue 3) ─────────────────────────────────────────────────────
console:
	cd console && $(PNPM) install && $(PNPM) build

console-dev:
	cd console && $(PNPM) dev

# ─── Proto ───────────────────────────────────────────────────────────────
proto:
	@echo "TODO: 生成 protobuf"

# ─── Dev (docker compose + 3 进程) ───────────────────────────────────────
run-dev:
	docker compose -f deploy/compose/docker-compose.yml up -d
	./$(BIN_DIR)/siteguard-agent --config probe/agent/configs/agent.yaml &
	@echo "Dashboard: http://127.0.0.1:7080/ui/"

# ─── Documentation (MkDocs + Material) ─────────────────────────────────
docs:
	mkdocs build
	@echo "[docs] built → site/"

docs-serve:
	mkdocs serve -a 0.0.0.0:8000
	@echo "[docs] serving at http://localhost:8000"

docs-clean:
	rm -rf site/
