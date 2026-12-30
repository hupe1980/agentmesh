+++
title = "Testing"
description = "Test graph execution, checkpoint recovery and tool dispatch locally. Use Docker to compare storage backends."
weight = 200
[extra]
group = "Operations"
example = "quickstart"
+++

## Run offline

```sh
go test ./examples/quickstart ./examples/reviewed_tools
go test ./graph -run 'TestParallelGuardHistory|TestLiveCommitMatchesReplay'
go test ./integration_test -run 'Test(DurableContinuation|TurnLimitAfterRestart|StorageContract|ProcessRecovery|Shipment|ReviewedShipment|ReviewClosure)'
go test -race ./agent -run 'TestAnswerWithSources'
```

The quickstart test compares the executable example with both published copies.
The graph tests count actions and compare live reduction with recovery.
The restart tests use temporary SQLite databases and need cgo. `TestReviewedShipment`
exits a worker between approval, dispatch and persistence. It compares attempts
and receiver receipts after reopening. The source tests check passage order,
cache isolation and cancellation.

## Compare checkpoint stores

```sh
just test-storage
```

With Docker running, this target adds disposable PostgreSQL 17, MySQL 8.4
and DynamoDB Local instances to the memory and SQLite tests. It checks case
sensitivity, step replacement, encrypted review ordering, deletion and recovery
of an attachment and an integer above 2⁵³. The DynamoDB fixture also forces
pagination. No cloud account is used. Hosted capacity, latency and permissions
need separate checks in your deployment.

## Verify the repository

Use `just check` for the full local release checks. The individual commands are useful when diagnosing a failure.

```sh
RYUK_RECONNECTION_TIMEOUT=2m go test -tags=storage -race -count=1 -timeout=8m ./...
go vet -tags=storage ./...
golangci-lint run --build-tags=storage ./...
go test -run '^$' -bench '^BenchmarkGraph_' -benchmem ./benchmark_test
go test -run '^$' -bench BenchmarkParallelDraining -benchtime=1x ./pregel
```

Use a running Docker daemon for integration tests. Run
`bash tool/wasm/testdata/build.sh` with Cargo and rustup installed to build the
WebAssembly fixtures before testing. The associated tests skip absent fixtures
in a local checkout. CI builds the fixtures before the suite. Provider doubles exercise
adapter behavior locally. Separate live-service validation requires your own
environment. The mailbox benchmark injects simulated delay in one variant.

## Preview the site

Use Zola 0.23.6 and Python 3.11 or later. From the repository root, `just site-serve` previews the
site with live reload. `just site-check` validates internal links and renders
the production build under `site/public/`. Use Ctrl+K or ⌘K to search locally.
