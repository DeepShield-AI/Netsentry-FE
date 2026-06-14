# SiteGuard top-level Makefile
# 入口：make build / make run-dev / make test

.PHONY: all build clean test run-dev \
        probe-agent probe-capture probe-ml \
        manager console \
        proto fmt vet

BIN_DIR := bin
GO      := go
CARGO   := cargo
PNPM    := pnpm
PYTHON  := python3

# ─── 顶层 ────────────────────────────────────────────────────────────────
all: build

build: probe-agent manager console
	@echo "[siteguard] build done"

clean:
	rm -rf $(BIN_DIR) probe/agent/$(BIN_DIR) manager/$(BIN_DIR) console/dist console/node_modules
	cd probe/capture && $(CARGO) clean || true

test:
	cd probe/agent && $(GO) test ./...
	cd manager && $(GO) test ./...

fmt:
	cd probe/agent && $(GO) fmt ./...
	cd manager && $(GO) fmt ./...

vet:
	cd probe/agent && $(GO) vet ./...
	cd manager && $(GO) vet ./...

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

# ─── Manager (Go) ────────────────────────────────────────────────────────
manager:
	@mkdir -p $(BIN_DIR)
	cd manager && $(GO) build -o ../$(BIN_DIR)/siteguard-manager ./cmd/manager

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
	./$(BIN_DIR)/siteguard-manager --config manager/configs/manager.yaml &
	./$(BIN_DIR)/siteguard-agent --config probe/agent/configs/agent.yaml &
	@echo "Console: cd console && pnpm dev"
