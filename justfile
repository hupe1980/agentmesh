# AgentMesh Development Tasks
# Run with: just <target>
# Install just: https://github.com/casey/just

# Default recipe - show available commands
default:
    @just --list

# Run all tests with race detection (default)
test:
    go test -race -count=1 ./...

# Run tests without race detection (faster, for quick iterations)
test-fast:
    go test ./...

# Run tests with race detection (explicit alias for CI)
test-race:
    go test -race -count=1 ./...

# Exercise memory, SQLite and disposable PostgreSQL, MySQL and DynamoDB Local stores
test-storage:
    go test -tags=storage -race -count=1 -timeout=5m -run '^TestStorage' ./integration_test

# Run linter (same policy as CI)
lint:
    golangci-lint run --build-tags=storage ./... --config .golangci.yml --timeout=2m

# Generate test coverage report
cover:
    go test ./... -coverprofile=coverage.out
    go tool cover -html=coverage.out -o coverage.html
    @echo "Coverage report generated: coverage.html"

# Verify the release inputs, including the Docker adapters and guest modules
check:
    bash tool/wasm/testdata/build.sh
    RYUK_RECONNECTION_TIMEOUT=2m go test -tags=storage -race -count=1 -timeout=8m ./...
    go vet -tags=storage ./...
    just lint
    go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
    just site-check

# Clean generated files
clean:
    rm -f coverage.out coverage.html

# Install development dependencies
install-deps:
    go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

# Quick development cycle - test and lint with race detector
dev: test lint
    @echo "Development checks completed"

# Fast development cycle - skip race detector for speed
dev-fast: test-fast lint
    @echo "Fast development checks completed"

# Run tests with verbose output
test-verbose:
    go test ./... -v

# Run specific package tests (usage: just test-pkg agent)
test-pkg package:
    go test ./{{package}}/... -v

# Show test coverage by package
cover-summary:
    go test ./... -coverprofile=coverage.out
    go tool cover -func=coverage.out | grep -E "(total|\.go:)"

# Preview the Zola site with live reload
site-serve:
    zola --root site serve

# Check internal links and render production HTML
site-check:
    zola --root site check --skip-external-links
    zola --root site build
    python3 scripts/check-site.py
