// Package review hands a single approved graph execution to a tool node.
// The checkpoint writer stays in graph. Only agent knows when preflight and
// receipt validation are complete.
package review

import (
	"context"
	"errors"
	"sync"

	"github.com/hupe1980/agentmesh/checkpoint"
)

type key struct{}

type gate struct {
	mu                 sync.Mutex
	begin              func(int) error
	fail               func([]checkpoint.Outcome) error
	started, completed bool
}

// WithGate scopes admission and failure recording to the lifetime of one
// approved node. Sealing also protects against late middleware callbacks.
func WithGate(ctx context.Context, begin func(int) error, fail func([]checkpoint.Outcome) error) (context.Context, func()) {
	g := &gate{begin: begin, fail: fail}
	return context.WithValue(ctx, key{}, g), func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.begin, g.fail = nil, nil
		g.started = false
	}
}

var errInactive = errors.New("review: missing or consumed dispatch permission")

// Begin consumes permission once and waits for durable confirmation.
func Begin(ctx context.Context, count int) error {
	g, _ := ctx.Value(key{}).(*gate)
	if g == nil {
		return errInactive
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.begin == nil || count <= 0 {
		return errInactive
	}
	begin := g.begin
	g.begin = nil
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := begin(count); err != nil {
		return err
	}
	g.started = true
	return nil
}

// Fail attempts one caller-bound update with local outcomes.
func Fail(ctx context.Context, statuses []checkpoint.Outcome) error {
	g, _ := ctx.Value(key{}).(*gate)
	if g == nil {
		return errInactive
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.started {
		return errInactive
	}
	g.started = false
	if err := ctx.Err(); err != nil {
		return err
	}
	return g.fail(statuses)
}

// Complete acknowledges a validated set of receipts.
func Complete(ctx context.Context) {
	g, _ := ctx.Value(key{}).(*gate)
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.completed = g.started
	g.started = false
}

// Completed distinguishes an actual checked dispatch from a synthetic
// successful command returned by node middleware.
func Completed(ctx context.Context) bool {
	g, _ := ctx.Value(key{}).(*gate)
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.completed
}
