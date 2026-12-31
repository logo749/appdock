GO ?= go
BIN := bin/appdock

.PHONY: build vet test e2e fmt clean

build:
	$(GO) build -trimpath -o $(BIN) ./cmd/appdock

vet:
	$(GO) vet ./...

test:
	# -p 1：集成测试共享同一测试 PG（跨包并行会互相清场干扰），按包串行执行
	$(GO) test -p 1 ./...

e2e:
	GO=$(GO) bash scripts/e2e.sh

fmt:
	$(GO) fmt ./...

clean:
	rm -rf bin
