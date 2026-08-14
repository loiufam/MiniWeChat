.PHONY: run run-pprof restart build tidy vet test loadtest loadtest-unsafe cleanup

# 服务端监听端口（与 configs/config.yaml 的 http.addr 保持一致）
PORT ?= 8080
# 压测参数
USERS ?= 1000
COUNT ?= 100
# 清理指定前缀的历史压测数据（make cleanup PREFIX=lt12345）
PREFIX ?=

run:
	go run ./cmd/server

# 开启性能剖析端点（独立端口 127.0.0.1:6060，默认关闭）
run-pprof:
	MW_PPROF_ENABLED=true go run ./cmd/server

restart:
	@-lsof -ti tcp:$(PORT) -sTCP:LISTEN | xargs kill 2>/dev/null
	@sleep 1
	go run ./cmd/server

build:
	go build -o bin/server ./cmd/server

tidy:
	go mod tidy

vet:
	go vet ./...

test:
	go test -race ./...

# 红包并发压测（结束后自动清理本轮测试数据）
loadtest:
	go run ./cmd/loadtest -users $(USERS) -count $(COUNT)

# 对照实验：朴素「先查后写」实现，预期超发
loadtest-unsafe:
	go run ./cmd/loadtest -users $(USERS) -count $(COUNT) -unsafe

# 清理历史遗留的压测数据（必须显式指定前缀）
cleanup:
	@test -n "$(PREFIX)" || (echo "用法: make cleanup PREFIX=lt12345" && exit 1)
	go run ./cmd/loadtest -cleanup-only $(PREFIX)
