package middleware

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/hupe1980/agentmesh/tool"
)

// CircuitState represents the state of a circuit breaker.
type CircuitState int

const (
	// StateClosed allows all requests through.
	StateClosed CircuitState = iota
	// StateOpen rejects all requests.
	StateOpen
	// StateHalfOpen allows a single batch to test recovery.
	StateHalfOpen
)

// CircuitBreakerMiddleware opens after consecutive batch failures.
// After the cooldown one probe can run. A failed probe reopens the circuit.
type CircuitBreakerMiddleware struct {
	maxFailures  int
	resetTimeout time.Duration
	mu           sync.Mutex
	state        CircuitState
	generation   uint64
	failures     int
	lastFailTime time.Time
}

// NewCircuitBreakerMiddleware creates a new circuit breaker middleware.
func NewCircuitBreakerMiddleware(maxFailures int, resetTimeout time.Duration) *CircuitBreakerMiddleware {
	return &CircuitBreakerMiddleware{
		maxFailures:  maxFailures,
		resetTimeout: resetTimeout,
		state:        StateClosed,
	}
}

// Wrap wraps the tool executor with circuit breaker logic.
func (m *CircuitBreakerMiddleware) Wrap(next tool.Executor) tool.Executor {
	return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
		if err := ctx.Err(); err != nil {
			return skippedResults(calls, err), err
		}
		generation, ok := m.admit()
		if !ok {
			return skippedResults(calls, ErrCircuitBreakerOpen), ErrCircuitBreakerOpen
		}
		results, err := next.Execute(ctx, calls)
		failed := err != nil
		for _, result := range results {
			if result.Error != nil {
				failed = true
				break
			}
		}
		m.record(generation, failed)
		return results, err
	})
}

func (m *CircuitBreakerMiddleware) admit() (uint64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == StateHalfOpen || m.state == StateOpen && time.Since(m.lastFailTime) < m.resetTimeout {
		return 0, false
	}
	if m.state == StateOpen {
		m.state = StateHalfOpen
	}
	return m.generation, true
}

func (m *CircuitBreakerMiddleware) record(generation uint64, failed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// A batch admitted before opening or Reset cannot settle a later probe.
	if generation != m.generation {
		return
	}
	if !failed {
		m.state = StateClosed
		m.failures = 0
		return
	}
	m.failures++
	if m.state == StateHalfOpen || m.failures >= m.maxFailures {
		m.state = StateOpen
		m.lastFailTime = time.Now()
		m.generation++
	}
}

// State returns the current circuit state.
func (m *CircuitBreakerMiddleware) State() CircuitState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// Reset resets the circuit breaker to closed state.
func (m *CircuitBreakerMiddleware) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = StateClosed
	m.generation++
	m.failures = 0
}

// String returns a string representation of the circuit state.
func (s CircuitState) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateOpen:
		return "open"
	case StateHalfOpen:
		return "half-open"
	default:
		return fmt.Sprintf("unknown(%d)", s)
	}
}
