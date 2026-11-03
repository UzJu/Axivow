BIN_DIR ?= bin

.PHONY: build build-agent build-backend build-worker frontend-install frontend-build test test-integration test-e2e test-vm vet fmt check check-windows

build: build-agent build-backend build-worker frontend-build

build-agent:
	mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/axivow-agent ./agent/cmd/axivow-agent

build-backend:
	mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/axivow-backend ./backend/cmd/axivow-backend

build-worker:
	mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/axivow-worker ./backend/cmd/axivow-worker

frontend-install:
	cd frontend && npm ci --no-audit --no-fund

frontend-build:
	cd frontend && npm run build

test:
	go test ./...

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
