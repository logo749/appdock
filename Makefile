GO ?= go
BIN := bin/appdock

.PHONY: build vet test e2e fmt clean

build:
	$(GO) build -trimpath -o $(BIN) ./cmd/appdock

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

e2e:
	GO=$(GO) bash scripts/e2e.sh

fmt:
	$(GO) fmt ./...

clean:
	rm -rf bin
