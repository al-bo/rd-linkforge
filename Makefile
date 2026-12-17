.DEFAULT_GOAL := check

.PHONY: check
check: vet lint test ## Run vet, lint and tests in both modules

.PHONY: build
build: ## Compile all packages in the workspace
	go build ./...
	cd pkg && go build ./...

.PHONY: test
test: ## Run tests with the race detector
	go test -race -p 1 ./...
	cd pkg && go test -race ./...

.PHONY: cover
cover: ## Report root module coverage
	go test -p 1 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

.PHONY: ci-cover
ci-cover: ## Run integration and race tests and check course coverage thresholds
	@: "$${LF_TEST_PG_DSN:?Set LF_TEST_PG_DSN to a disposable PostgreSQL database}"
	@: "$${LF_TEST_MONGO_URI:?Set LF_TEST_MONGO_URI to a disposable MongoDB instance}"
	mkdir -p bin/coverage
	# The daemon and store tests reset the same tables and collections.
	go test -p 1 -race -count=1 -covermode=atomic -coverprofile=bin/coverage/root.out ./...
	cd pkg && go test -race -count=1 -covermode=atomic -coverprofile=../bin/coverage/pkg.out ./...
	go tool cover -html=bin/coverage/root.out -o bin/coverage/root.html
	go tool cover -html=bin/coverage/pkg.out -o bin/coverage/pkg.html
	@status=0; awk -v module="$$(awk '/^module / {print $$2}' go.mod)" \
		-f .github/scripts/coverage.awk bin/coverage/root.out bin/coverage/pkg.out \
		> bin/coverage/summary.md || status=$$?; \
		cat bin/coverage/summary.md; exit $$status

.PHONY: bench
bench: ## Run benchmarks
	cd pkg && go test -run '^$$' -bench . -benchmem ./...

.PHONY: load-test
load-test: ## Run the isolated redirect load test with Docker Compose and k6
	python3 deploy/load/run.py

.PHONY: vet
vet: ## Run go vet
	go vet ./...
	cd pkg && go vet ./...

.PHONY: lint
lint: ## Run golangci-lint (install: brew install golangci-lint)
	golangci-lint run
	cd pkg && golangci-lint run

.PHONY: tidy
tidy: ## Tidy every module in the workspace
	go mod tidy
	cd pkg && go mod tidy
	go work sync

.PHONY: help
help: ## List targets
	@grep -hE '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | awk -F':.*?## ' '{printf "  %-8s %s\n", $$1, $$2}'
