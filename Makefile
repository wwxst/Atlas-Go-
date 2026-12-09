GO ?= go
GOOSE ?= goose
GOLANGCI_LINT ?= golangci-lint

GOOSE_VERSION ?= v3.30.2
GOLANGCI_LINT_VERSION ?= v2.15.0

.PHONY: run build fmt fmt-check test test-race vet lint tools deps tidy migrate-create migrate-status migrate-up verify clean

run:
	$(GO) run ./cmd/api

build:
	mkdir -p bin
	$(GO) build -trimpath -o bin/atlas-api ./cmd/api

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './vendor/*')

fmt-check:
	@files="$$(gofmt -l $$(find . -name '*.go' -not -path './vendor/*'))"; \
	if [ -n "$$files" ]; then echo "请先运行 make fmt："; echo "$$files"; exit 1; fi

deps:
	$(GO) mod download

test:
	$(GO) test ./...

test-race:
	$(GO) test -race -count=1 ./...

vet:
	$(GO) vet ./...

lint:
	$(GOLANGCI_LINT) run

tidy:
	$(GO) mod tidy

tools:
	$(GO) install github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION)
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

migrate-create:
	@test -n "$(name)" || (echo "用法：make migrate-create name=create_user_table" && exit 1)
	$(GOOSE) -dir migrations -s create "$(name)" sql

# 与服务使用同一连接目标，DATABASE_URL 仅作为未设置 ATLAS_DATABASE_URL 时的兼容回退。
migrate-status migrate-up: export GOOSE_DBSTRING = $(or $(ATLAS_DATABASE_URL),$(DATABASE_URL))

migrate-status:
	@test -n "$$GOOSE_DBSTRING" || (echo "请设置 DATABASE_URL 或 ATLAS_DATABASE_URL" && exit 1)
	GOOSE_DRIVER=postgres $(GOOSE) -env=none -dir migrations -table public.goose_db_version status

migrate-up:
	@test -n "$$GOOSE_DBSTRING" || (echo "请设置 DATABASE_URL 或 ATLAS_DATABASE_URL" && exit 1)
	GOOSE_DRIVER=postgres $(GOOSE) -env=none -dir migrations -table public.goose_db_version up

verify: fmt-check vet test-race build lint

clean:
	rm -rf bin coverage.out
