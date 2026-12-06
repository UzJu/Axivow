BIN_DIR ?= bin

.PHONY: build build-agent build-backend build-worker build-sandbox-manager build-sandbox-worker build-egress-gateway frontend-install frontend-build test test-integration test-e2e test-vm vet fmt check check-windows
.PHONY: test-agent test-agent-race bench-agent bench-agent-baseline soak-agent-short
.PHONY: deploy-local deploy-local-agent deploy-local-down

AGENT_TEST_TIMEOUT ?= 15m
SOAK_ARGS ?=

build: build-agent build-backend build-worker build-sandbox-manager build-sandbox-worker build-egress-gateway frontend-build

# Go 构建固定使用 go.mod 锁定的工具链，避免本机更新的 Go 抬高平台最低版本。
build-agent:
	mkdir -p $(BIN_DIR)
	GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-agent ./agent/cmd/axivow-agent

build-backend:
	mkdir -p $(BIN_DIR)
	GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-backend ./backend/cmd/axivow-backend

build-worker:
	mkdir -p $(BIN_DIR)
	GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-worker ./backend/cmd/axivow-worker

build-sandbox-manager:
	mkdir -p $(BIN_DIR)
	GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-sandbox-manager ./backend/cmd/axivow-sandbox-manager

build-sandbox-worker:
	mkdir -p $(BIN_DIR)
	GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-sandbox-worker ./backend/cmd/axivow-sandbox-worker

build-egress-gateway:
	mkdir -p $(BIN_DIR)
	GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-egress-gateway ./backend/cmd/axivow-egress-gateway

frontend-install:
	cd frontend && npm ci --no-audit --no-fund

frontend-build:
	@test -d frontend/node_modules || { echo "frontend/node_modules 缺失，请先运行 make frontend-install" >&2; exit 1; }
	cd frontend && npm run build

test:
	go test ./...

# Agent 探针门禁：短模式跳过依赖真实 AI CLI/子进程的用例。
test-agent:
	go test -short -count=1 -timeout $(AGENT_TEST_TIMEOUT) ./agent/...

# 竞态门禁：包装 scripts/ci/agent-race.sh（输出 JSON 并识别 DATA RACE）。
test-agent-race:
	bash scripts/ci/agent-race.sh

# 基准门禁：固定 runner 上 -count=10；无基线时 report-only。
bench-agent:
	bash scripts/ci/agent-bench.sh

# 重取基线（仅固定 runner，人工确认绝对目标后提交）。
bench-agent-baseline:
	BENCH_WRITE_BASELINE=1 bash scripts/ci/agent-bench.sh

# 短 soak：真实入口为 test/agent/soak（实现位于 agent/test/soak，受 Go internal
# 规则约束）。可通过 SOAK_ARGS 覆盖时长，例如 `SOAK_ARGS=-soak-duration=60s`。
soak-agent-short:
	go run ./test/agent/soak -config test/agent/soak/soak-short.yaml $(SOAK_ARGS)

test-integration:
	go test -count=1 ./test/integration

test-e2e:
	go test -count=1 ./test/e2e/...

test-vm:
	go test -count=1 ./test/vm/...

vet:
	go vet ./...

fmt:
	gofmt -w $$(find agent backend api test -name '*.go' -type f)

check-windows:
	GOOS=windows GOARCH=amd64 go build ./agent/...
	GOOS=windows GOARCH=amd64 go vet ./agent/...

check: fmt test vet build check-windows

# 本地一键部署 Control Plane（Docker Compose）。
deploy-local:
	bash scripts/deploy-local.sh $(DEPLOY_ARGS)

# 一键部署并打包当前平台 Agent 制品。
deploy-local-agent:
	bash scripts/deploy-local.sh --with-agent $(DEPLOY_ARGS)

deploy-local-down:
	bash scripts/deploy-local.sh --down $(DEPLOY_ARGS)
