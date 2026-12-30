# Benchmarks

Run from the module root. The SQLite fixture requires cgo.

```sh
go test -run '^$' -bench '^BenchmarkGraph_(Build|PrebuiltExecution|ParallelNodes)$' -benchmem -count=5 ./benchmark_test
go test -run '^$' -bench '^BenchmarkApprovalQueue$' -benchmem -benchtime=3x ./benchmark_test
```

Graph benchmarks separate construction from repeated execution. The queue
benchmark returns ten reviews from 1,000 or 100,000 runs in an in-memory SQLite
database. Setup is outside the timed loop. These measurements exclude provider
and network latency. Compare runs on the same host and Go toolchain.

[Compare Vecgo search methods](hybrid/README.md) on the same eligible rows, including queries with misleading product codes.
