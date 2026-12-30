package middleware

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	"github.com/hupe1980/agentmesh/model"
)

// RetryMiddleware retries failed model calls with exponential backoff.
type RetryMiddleware struct {
	maxRetries     int
	initialBackoff time.Duration
	maxBackoff     time.Duration
	multiplier     float64
}

// RetryOption configures retry behavior.
type RetryOption func(*RetryMiddleware)

// WithMaxRetries sets the maximum number of retry attempts.
func WithMaxRetries(maxRetries int) RetryOption {
	return func(m *RetryMiddleware) {
		m.maxRetries = max(0, maxRetries)
	}
}

// WithInitialBackoff sets the initial backoff duration.
func WithInitialBackoff(d time.Duration) RetryOption {
	return func(m *RetryMiddleware) {
		m.initialBackoff = d
	}
}

// WithMaxBackoff sets the maximum backoff duration.
func WithMaxBackoff(d time.Duration) RetryOption {
	return func(m *RetryMiddleware) {
		m.maxBackoff = d
	}
}

// WithBackoffMultiplier sets the backoff multiplier.
func WithBackoffMultiplier(mult float64) RetryOption {
	return func(m *RetryMiddleware) {
		m.multiplier = mult
	}
}

// NewRetryMiddleware creates a new retry middleware with exponential backoff.
func NewRetryMiddleware(opts ...RetryOption) *RetryMiddleware {
	m := &RetryMiddleware{
		maxRetries:     3,
		initialBackoff: 100 * time.Millisecond,
		maxBackoff:     10 * time.Second,
		multiplier:     2.0,
	}

	for _, opt := range opts {
		opt(m)
	}

	return m
}

// Wrap retries generation failures before the first visible preview. Schema
// rejections have a separate allowance and cancellation is always terminal.
func (m *RetryMiddleware) Wrap(next model.Executor) model.Executor {
	return model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			backoff := min(m.initialBackoff, m.maxBackoff)
			for retries := 0; ; retries++ {
				a := runAttempt(ctx, next, req, yield)
				if a.err == nil {
					if a.final != nil {
						yield(a.final, nil)
					}
					return
				}
				var validation *SchemaValidationError
				var incomplete *model.IncompleteResponseError
				if errors.As(a.err, &incomplete) || a.visible || errors.As(a.err, &validation) || errors.Is(a.err, context.Canceled) || errors.Is(a.err, context.DeadlineExceeded) {
					yield(nil, a.err)
					return
				}
				if retries >= m.maxRetries {
					yield(nil, fmt.Errorf("max retries exceeded (%d): %w", m.maxRetries, a.err))
					return
				}
				select {
				case <-ctx.Done():
					yield(nil, fmt.Errorf("retry cancelled: %w", ctx.Err()))
					return
				case <-time.After(backoff):
					backoff = time.Duration(min(float64(m.maxBackoff), float64(backoff)*m.multiplier))
				}
			}
		}
	})
}
