package graph

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// MapLimits bounds the work of one [NewMapNode] invocation.
// Both limits must be positive. Concurrent nodes have separate allowances.
type MapLimits struct {
	MaxItems    int
	Concurrency int
}

// MapError reports the zero-based input position of the first observed
// worker failure. Use errors.Unwrap to inspect a potentially sensitive cause.
type MapError struct {
	Index int
	cause error
}

func (e *MapError) Error() string { return fmt.Sprintf("graph: map item %d failed", e.Index) }
func (e *MapError) Unwrap() error { return e.cause }

// NewMapNode applies work to each item, then submits one ordered slice to
// out's reducer. Register both keys and declare next as a successor.
// Use NewKey[[]T] for replacement or NewListKey[T] to append a batch.
//
// Workers must treat inputs as immutable, support concurrent calls and
// respect cancellation. Use repeatable operations only. A retry or restart
// before the barrier can run the entire batch again.
func NewMapNode[I, O any](in Key[[]I], out Key[[]O], next string, limits MapLimits, work func(context.Context, I) (O, error)) (NodeFunc, error) {
	if limits.MaxItems < 1 || limits.Concurrency < 1 || work == nil {
		return nil, errors.New("graph: map requires a worker and positive limits")
	}
	if strings.TrimSpace(in.Name()) == "" || strings.TrimSpace(out.Name()) == "" || in.Name() == out.Name() || strings.TrimSpace(next) == "" {
		return nil, errors.New("graph: map requires distinct keys and a successor")
	}
	return func(ctx context.Context, s Scope) (*Command, error) {
		if err := ctx.Err(); err != nil {
			return Fail(err)
		}
		raw, present := s.GetValue(in.Name())
		items, ok := raw.([]I)
		if !present || !ok {
			return Fail(errors.New("graph: missing or mistyped map input"))
		}
		if len(items) > limits.MaxItems {
			return Fail(fmt.Errorf("graph: map exceeds %d items", limits.MaxItems))
		}
		results := make([]O, len(items))
		if len(items) > 0 {
			if err := mapItems(ctx, items, results, min(limits.Concurrency, len(items)), work); err != nil {
				return Fail(err)
			}
		}
		return Set(out, results).To(next)
	}, nil
}

func mapItems[I, O any](parent context.Context, items []I, out []O, width int, work func(context.Context, I) (O, error)) error {
	// A worker has no stream or shared graph scope. Hold the lock only while
	// assigning positions or closing admission, never during application work.
	ctx, cancel := context.WithCancel(WithScope(parent, nil))
	defer cancel()
	var mu sync.Mutex
	var first error
	next := 0
	worker := func() {
		for {
			mu.Lock()
			if next == len(items) || first != nil || ctx.Err() != nil {
				mu.Unlock()
				return
			}
			i := next
			next++
			mu.Unlock()
			value, err := mapItem(ctx, items[i], work)
			if err != nil {
				mu.Lock()
				if first == nil {
					first = &MapError{Index: i, cause: err}
					cancel()
				}
				mu.Unlock()
				return
			}
			out[i] = value
		}
	}
	var wg sync.WaitGroup
	for i := 1; i < width; i++ {
		wg.Go(worker)
	}
	worker()
	wg.Wait()
	if parent.Err() != nil {
		return parent.Err()
	}
	return first
}

func mapItem[I, O any](ctx context.Context, item I, work func(context.Context, I) (O, error)) (result O, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("graph: map worker panicked")
		}
	}()
	return work(ctx, item)
}
