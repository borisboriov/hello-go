GO ?= go
PROTOC ?= protoc
COMPOSE ?= docker compose
MODULES := ledger auth gateway
# source_relative writes the same wire contract into each service's own module.
LEDGER_PROTO := ledger/v1/ledger.proto
AUTH_PROTO := auth/v1/auth.proto
REPO := github.com/borisboriov/hello-go
GEN = $(shell $(GO) env GOPATH)/bin

# $(1) — каталог модуля, $(2) — контракт в proto/, $(3) — Go-пакет внутри модуля.
define protoc_gen
PATH="$$PATH:$(GEN)" $(PROTOC) -I proto \
  --go_out=$(1) --go_opt=paths=source_relative --go_opt=M$(2)=$(3) \
  --go-grpc_out=$(1) --go-grpc_opt=paths=source_relative --go-grpc_opt=M$(2)=$(3) \
  proto/$(2)
endef

.PHONY: build test cover proto migrate-up migrate-down compose-up compose-down logs
build:
	mkdir -p bin
	cd ledger && $(GO) build -o ../bin/ledger ./cmd/server
	cd auth && $(GO) build -o ../bin/auth ./cmd/server
	cd gateway && $(GO) build -o ../bin/gateway .

# TEST_FLAGS='-race -count=1 -coverprofile=cover.out' создаёт cover.out в каждом модуле.
test:
	@set -e; for module in $(MODULES); do \
	  echo "== $$module"; (cd $$module && $(GO) test $(TEST_FLAGS) ./...); \
	done

cover:
	@set -e; for module in $(MODULES); do \
	  echo "== $$module"; (cd $$module && $(GO) tool cover -func=cover.out); \
	done

proto:
	$(call protoc_gen,ledger,$(LEDGER_PROTO),$(REPO)/ledger/ledger/v1)
	$(call protoc_gen,gateway,$(LEDGER_PROTO),$(REPO)/gateway/ledger/v1)
	$(call protoc_gen,auth,$(AUTH_PROTO),$(REPO)/auth/auth/v1)
	$(call protoc_gen,gateway,$(AUTH_PROTO),$(REPO)/gateway/auth/v1)

migrate-up:
	$(COMPOSE) up -d --wait db
	$(COMPOSE) run --build --rm --no-deps migrate up
	$(COMPOSE) run --build --rm --no-deps auth-migrate up

migrate-down:
	$(COMPOSE) run --rm --no-deps migrate down

compose-up:
	-$(COMPOSE) up -d redis
	$(COMPOSE) up -d --build --wait gateway

compose-down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f gateway ledger auth db
