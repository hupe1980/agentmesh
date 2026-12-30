# Should a product code change the ranking?

Keep exact cosine as the AgentMesh default. A keyword can rescue a code lookup or promote an unrelated mention. With 10,000 synthetic rows and 1% eligible, fusion helped 22 code lookups at rank one and hurt 22 misleading-code queries. The mean hid both effects.

## Reproduce

Run from the module root on macOS or Linux. The full run uses temporary local indexes, no model service and a new output directory.

```sh
go test -race -count=1 ./benchmark_test/hybrid
go run ./benchmark_test/hybrid -matrix -out ./agentmesh-search-results
go test -run '^$' -bench '^BenchmarkAdapter$' -benchmem -benchtime=100x -count=3 ./benchmark_test/hybrid
```

Keep `results.jsonl` and stdout together. Record `go version`, `go list -m github.com/hupe1980/vecgo` and the CPU. Each line contains size, eligible percentage, readers, build, method, input digests, costs and ordered cases. A failed worker stops the run and marks remaining work incomplete. The adapter benchmark separately measures returning ten documents from 10,000 rows.

## What the numbers mean

Each method gets a fresh process and local index per size and build. Exact dense, BM25 text and reciprocal rank fusion (constant 60) use the same metadata filter and return up to ten IDs. The 128-dimensional vectors use PCG seed 31 and the row ID. Code queries deliberately point at a neighboring vector. Misleading queries name a different product. Gold comes from product identity.

Each filter has 40 warmups and 200 scored requests. Groups 0–3 are exact code, paraphrase, misleading code and no answer. Each has 50 requests. The smallest eligible set reuses targets within each split. A negative gold ID denotes no answer. A returned row alone never establishes answerability.

Use the median of five warm p95s at one and eight readers. Each pass repeats the same 200 requests after reopen. Allocations come from a separate pass. Peak resident memory covers the child process. Disk counts committed file lengths. Timing excludes embedding and payload retrieval. The 4 GiB disk check samples between batches and phases.

A service trial requires stable in-scope ranks across both builds, at least five percentage points of macro Hit@5 gain over dense, no group loss above two points and no macro loss to BM25. Every configuration must stay within 1.5× dense p95 and 2× dense disk and peak memory. A tie at Hit@5 in the smallest scope already rules out a general switch. Use independently labeled cases to evaluate a specific application.
