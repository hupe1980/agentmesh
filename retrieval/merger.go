package retrieval

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

// MergerRetrieverOptions holds the options for the MergerRetriever.
type MergerRetrieverOptions struct {
	// MaxParallel is the maximum number of retrievers to run in parallel.
	// If set to 0, all retrievers will run sequentially.
	MaxParallel uint

	// StopOnFirstError determines whether to stop processing on the first error.
	// If true, the first error encountered will cancel all ongoing retrievals.
	StopOnFirstError bool
}

// WithMergerMaxParallel sets the maximum number of retrievers to run in
// parallel. Use 0 to run sequentially.
func WithMergerMaxParallel(limit uint) func(o *MergerRetrieverOptions) {
	return func(o *MergerRetrieverOptions) {
		o.MaxParallel = limit
	}
}

// WithMergerStopOnFirstError controls whether the merger stops processing when
// the first retriever returns an error.
func WithMergerStopOnFirstError(stop bool) func(o *MergerRetrieverOptions) {
	return func(o *MergerRetrieverOptions) {
		o.StopOnFirstError = stop
	}
}

// MergerRetriever orchestrates multiple retrievers, running them in parallel
// (bounded by MaxParallel) and merging their results into a single slice while
// aggregating any returned errors.
type MergerRetriever struct {
	retrievers []Retriever
	opts       MergerRetrieverOptions
}

// NewMergerRetriever creates a MergerRetriever that fans a query out to the
// provided retrievers. Optional functional options allow callers to tune
// concurrency and error handling behaviour.
func NewMergerRetriever(retrievers []Retriever, optFns ...func(o *MergerRetrieverOptions)) Retriever {
	opts := MergerRetrieverOptions{
		MaxParallel:      4,
		StopOnFirstError: true,
	}

	for _, fn := range optFns {
		fn(&opts)
	}

	return &MergerRetriever{
		retrievers: retrievers,
		opts:       opts,
	}
}

// Retrieve merges successful results in retriever order. Fail-fast mode waits
// for running calls to finish and returns the error that cancelled the group.
func (r *MergerRetriever) Retrieve(ctx context.Context, query string) ([]Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	type result struct {
		docs []Document
		err  error
	}
	results := make([]result, len(r.retrievers))
	workers := min(max(r.opts.MaxParallel, 1), uint(len(results)))
	var next atomic.Uint64
	var group sync.WaitGroup
	for range workers {
		group.Go(func() {
			for ctx.Err() == nil {
				i := next.Add(1) - 1
				if i >= uint64(len(results)) {
					return
				}
				retriever := r.retrievers[i]
				if retriever == nil {
					continue
				}
				docs, err := retriever.Retrieve(ctx, query)
				if err != nil && r.opts.StopOnFirstError {
					cancel(err)
					return
				}
				results[i] = result{docs, err}
			}
		})
	}
	group.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}

	var merged []Document
	var errs []error
	for _, res := range results {
		if res.err != nil {
			errs = append(errs, res.err)
			continue
		}
		merged = append(merged, res.docs...)
	}
	return merged, errors.Join(errs...)
}

// Compile-time check to ensure MergerRetriever implements Retriever.
var _ Retriever = (*MergerRetriever)(nil)
