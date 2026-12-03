GO ?= go
PROTOC ?= protoc
COMPOSE ?= docker compose
# source_relative writes the same wire contract into each service's own module.
PROTO := ledger/v1/ledger.proto
GEN = $(shell $(GO) env GOPATH)/bin

.PHONY: build test proto migrate-up migrate-down compose-up compose-down logs
build:
	mkdir -p bin
	cd ledger && $(GO) build -o ../bin/ledger ./cmd/server
	cd gateway && $(GO) build -o ../bin/gateway .

test:
	cd ledger && $(GO) test $(TEST_FLAGS) ./...
	cd gateway && $(GO) test $(TEST_FLAGS) ./...

proto:
	@set -e; for module in ledger gateway; do \
	  pkg=github.com/borisboriov/hello-go/$$module/ledger/v1; \
	  PATH="$$PATH:$(GEN)" $(PROTOC) -I proto \
	    --go_out=$$module --go_opt=paths=source_relative --go_opt=M$(PROTO)=$$pkg \
	    --go-grpc_out=$$module --go-grpc_opt=paths=source_relative --go-grpc_opt=M$(PROTO)=$$pkg \
	    proto/$(PROTO); \
	done

migrate-up:
	$(COMPOSE) up -d --wait db
	$(COMPOSE) run --build --rm --no-deps migrate up

migrate-down:
	$(COMPOSE) run --rm --no-deps migrate down

compose-up:
	$(COMPOSE) up -d --build --wait gateway

compose-down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f gateway ledger db
