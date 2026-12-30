package tool

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/hupe1980/agentmesh/internal/safego"
	"time"

	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/logging"
	"github.com/hupe1980/agentmesh/metrics"
	"github.com/hupe1980/agentmesh/trace"
)

const (
	toolField   = "tool"
	toolIDField = "tool_id"
)

// Call represents a single tool invocation request.
//
// The Arguments field is a JSON string (not a map) to avoid wasteful
// marshal/unmarshal cycles. This design keeps arguments as JSON throughout
// the pipeline from LLM generation to tool execution.
//
// Example:
//
//	call := tool.Call{
//	    ID:        "call_123",
//	    Name:      "get_weather",
//	    Arguments: `{"location":"Berlin","unit":"celsius"}`,
//	}
type Call struct {
	ID        string // Unique identifier for this call
	Name      string // Tool name to execute
	Arguments string // Tool arguments as JSON string (not map[string]any)
}

// ExecutionResult contains the outcome of a tool execution.
type ExecutionResult struct {
	ToolCallID string        // ID of the tool call
	ToolName   string        // Name of the tool executed
	Result     any           // Tool result (nil if error)
	Error      error         // Execution error (nil if success)
	Duration   time.Duration // Execution time
}

// Executor handles the complete lifecycle of tool executions.
//
// This interface allows users to provide custom executor implementations
// for specialized behavior (e.g., rate limiting, caching, custom parallelism).
//
// Example custom implementations:
//   - RateLimitedExecutor: Wraps with rate limiting
//   - CachedExecutor: Caches deterministic tool results
//   - CircuitBreakerExecutor: Implements circuit breaker pattern
//   - BatchedExecutor: Batches multiple calls for efficiency
type Executor interface {
	// Execute runs one or more tool calls with full lifecycle.
	// Returns execution results for each tool call in the same order.
	// The executor handles observability and error recovery.
	Execute(ctx context.Context, calls []Call) ([]ExecutionResult, error)
}

// executorConfig holds common configuration shared by all executor implementations.
// This struct is embedded in concrete executor types to avoid code duplication
// and provide consistent configuration options across executor variants.
type executorConfig struct {
	registry        map[string]Tool
	continueOnError bool
	errorPrefix     string
}

// defaultExecutorConfig returns an executorConfig with sensible defaults.
func defaultExecutorConfig(registry map[string]Tool) executorConfig {
	return executorConfig{
		registry:        registry,
		continueOnError: false,
		errorPrefix:     "tool executor",
	}
}

// SequentialExecutor executes tools one by one in order.
// This is the safest option when tools have dependencies or side effects.
type SequentialExecutor struct {
	executorConfig
}

// ParallelExecutor executes tools concurrently using goroutines.
// This provides better performance when tools are independent.
type ParallelExecutor struct {
	executorConfig
	maxConcurrency int // 0 = unlimited
}

// ExecutorOption configures an executor.
//
// This interface-based design (rather than function types) provides:
//   - Full compile-time type safety for both SequentialExecutor and ParallelExecutor
//   - Shared options that work with multiple executor types via sharedExecutorOption
//   - No runtime type switches or silent failures from invalid option types
//
// Options work with executorConfig to provide consistent behavior across executor variants.
type ExecutorOption interface {
	applyExecutor(*executorConfig)
}

// SharedExecutorOption implements both ExecutorOption and ParallelExecutorOption interfaces.
//
// This allows common options (like WithContinueOnError, WithErrorPrefix) to work with
// both sequential and parallel executors without code duplication or type prefixes.
//
// The pattern uses embedded executorConfig to achieve this:
//   - Both SequentialExecutor and ParallelExecutor embed executorConfig
//   - SharedExecutorOption modifies the embedded executorConfig fields
//   - Interface methods delegate to the embedded struct
//
// Example usage:
//
//	// Same option works for both executor types
//	seq := tool.NewSequentialExecutor(registry, tool.WithErrorPrefix("agent"))
//	par := tool.NewParallelExecutor(registry, tool.WithErrorPrefix("agent"))
type SharedExecutorOption func(*executorConfig)

// Implement ExecutorOption interface
func (s SharedExecutorOption) applyExecutor(cfg *executorConfig) {
	s(cfg)
}

// WithContinueOnError configures error handling behavior.
// If true, execution continues even when individual tools fail.
// Errors are still returned in ExecutionResult.Error for each failed tool.
//
// Works with both SequentialExecutor and ParallelExecutor.
//
// Example:
//
//	executor := tool.NewSequentialExecutor(registry,
//	    tool.WithContinueOnError(true))
func WithContinueOnError(continueOnError bool) SharedExecutorOption {
	return func(cfg *executorConfig) {
		cfg.continueOnError = continueOnError
	}
}

// WithErrorPrefix sets the error message prefix.
// This prefix is added to all error messages from the executor.
//
// Works with both SequentialExecutor and ParallelExecutor.
//
// Example:
//
//	executor := tool.NewSequentialExecutor(registry,
//	    tool.WithErrorPrefix("my-agent"))
func WithErrorPrefix(prefix string) SharedExecutorOption {
	return func(cfg *executorConfig) {
		cfg.errorPrefix = prefix
	}
}

// ParallelExecutorOption configures a ParallelExecutor.
// These options are specific to parallel execution and don't apply to sequential executors.
type ParallelExecutorOption interface {
	applyParallelExecutor(*ParallelExecutor)
}

// parallelExecutorOptionFunc wraps a function to implement ParallelExecutorOption.
type parallelExecutorOptionFunc func(*ParallelExecutor)

func (f parallelExecutorOptionFunc) applyParallelExecutor(e *ParallelExecutor) {
	f(e)
}

// Implement ParallelExecutorOption interface for SharedExecutorOption
func (s SharedExecutorOption) applyParallelExecutor(e *ParallelExecutor) {
	s(&e.executorConfig)
}

// WithMaxConcurrency limits concurrent tool executions.
// A value of 0 means unlimited concurrency (default).
//
// Example:
//
//	executor := tool.NewParallelExecutor(registry,
//	    tool.WithMaxConcurrency(5)) // Max 5 concurrent tools
func WithMaxConcurrency(maxConcurrency int) ParallelExecutorOption {
	return parallelExecutorOptionFunc(func(e *ParallelExecutor) {
		e.maxConcurrency = maxConcurrency
	})
}

// NewSequentialExecutor creates a sequential tool executor.
// Tools are executed one by one in the order provided.
//
// Use this when:
//   - Tools have dependencies on each other
//   - Tools have side effects that must be ordered
//   - You want deterministic execution order
//
// Example:
//
//	executor := tool.NewSequentialExecutor(registry,
//	    tool.WithContinueOnError(false),
//	    tool.WithErrorPrefix("react-agent"))
func NewSequentialExecutor(registry map[string]Tool, opts ...ExecutorOption) Executor {
	cfg := defaultExecutorConfig(registry)
	for _, opt := range opts {
		opt.applyExecutor(&cfg)
	}

	return &SequentialExecutor{
		executorConfig: cfg,
	}
}

// NewParallelExecutor creates a parallel tool executor.
// Tools are executed concurrently using goroutines.
//
// Use this when:
//   - Tools are independent of each other
//   - You want maximum performance
//   - Tools can safely run concurrently
//
// Example:
//
//	executor := tool.NewParallelExecutor(registry,
//	    tool.WithContinueOnError(true),
//	    tool.WithMaxConcurrency(10))
func NewParallelExecutor(registry map[string]Tool, opts ...ParallelExecutorOption) *ParallelExecutor {
	cfg := defaultExecutorConfig(registry)

	e := &ParallelExecutor{
		executorConfig: cfg,
		maxConcurrency: 0, // unlimited
	}

	for _, opt := range opts {
		opt.applyParallelExecutor(e)
	}

	return e
}

// WithParallelOptions applies ParallelExecutor-specific options.
// This method is provided for compatibility but is not required -
// ParallelExecutorOption can be passed directly to NewParallelExecutor.
//
// Example:
//
//	executor := tool.NewParallelExecutor(registry,
//	    tool.WithMaxConcurrency(5))
func (e *ParallelExecutor) WithParallelOptions(opts ...ParallelExecutorOption) *ParallelExecutor {
	for _, opt := range opts {
		opt.applyParallelExecutor(e)
	}
	return e
}

// NewExecutor creates a tool executor with the recommended default (sequential).
// For parallel execution, use NewParallelExecutor explicitly.
//
// Example:
//
//	executor := tool.NewExecutor(registry,
//	    tool.WithErrorPrefix("my-agent"))
func NewExecutor(registry map[string]Tool, opts ...ExecutorOption) Executor {
	return NewSequentialExecutor(registry, opts...)
}

// Execute implements Executor for SequentialExecutor.
func (e *SequentialExecutor) Execute(ctx context.Context, calls []Call) ([]ExecutionResult, error) {
	results := make([]ExecutionResult, 0, len(calls))

	for _, call := range calls {
		result := executeSingleTool(ctx, call, e.registry, e.errorPrefix)
		results = append(results, result)

		if result.Error != nil && !e.continueOnError {
			return results, result.Error
		}
	}

	return results, ctx.Err()
}

// Execute implements Executor for ParallelExecutor.
func (e *ParallelExecutor) Execute(ctx context.Context, calls []Call) ([]ExecutionResult, error) {
	results := make([]ExecutionResult, len(calls))
	workers := len(calls)
	if e.maxConcurrency > 0 {
		workers = min(workers, e.maxConcurrency)
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(calls) {
					return
				}
				results[i] = executeSingleTool(ctx, calls[i], e.registry, e.errorPrefix)
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return results, err
	}
	if !e.continueOnError {
		for i := range results {
			if err := results[i].Error; err != nil {
				return results, err
			}
		}
	}
	return results, nil
}

// executeSingleTool is a shared helper used by all executor implementations.
// It executes a single tool call with full lifecycle management including
// observability and error handling.
func executeSingleTool(ctx context.Context, call Call, registry map[string]Tool, errorPrefix string) ExecutionResult {
	result := ExecutionResult{
		ToolCallID: call.ID,
		ToolName:   call.Name,
	}

	if err := ctx.Err(); err != nil {
		result.Error = err
		return result
	}
	// 1. Get tool from registry
	t := registry[call.Name]
	if t == nil {
		result.Error = fmt.Errorf("%s: tool %q not registered", errorPrefix, call.Name)
		return result
	}

	// 2. Start observability
	tp := trace.FromContext(ctx)
	tracer := tp.Tracer("agentmesh.tool")
	ctx, span := tracer.Start(ctx, "tool.execute",
		trace.Attr{Key: "tool.name", Value: call.Name},
		trace.Attr{Key: "tool.id", Value: call.ID})
	var toolErr error
	defer func() {
		span.End(toolErr)
	}()

	logger := logging.FromContext(ctx)
	logger.Debug("tool execution starting", toolField, call.Name, toolIDField, call.ID)

	mp := metrics.FromContext(ctx)
	startTime := time.Now()
	counter := mp.Counter("tool.executions")
	counter.Add(ctx, 1, metrics.Attr{Key: toolField, Value: call.Name})

	// 2b. Publish tool start event
	event.Publish(ctx, event.Event{
		Type:      event.EventToolStart,
		Timestamp: startTime,
		Data: map[string]any{
			toolField:   call.Name,
			toolIDField: call.ID,
		},
	})

	// 3. Execute tool
	toolResult, err := safego.Call(func() (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return t.Call(ctx, call.Arguments)
	})
	result.Duration = time.Since(startTime)

	// 4. Record metrics
	histogram := mp.Histogram("tool.duration_ms")
	histogram.Record(ctx, float64(result.Duration.Milliseconds()),
		metrics.Attr{Key: toolField, Value: call.Name})

	if err != nil {
		toolErr = err
		// 5a. Handle error
		errorCounter := mp.Counter("tool.errors")
		errorCounter.Add(ctx, 1, metrics.Attr{Key: toolField, Value: call.Name})
		logger.Error("tool execution failed", toolField, call.Name, "error", err, "duration_ms", result.Duration.Milliseconds())

		// Publish tool error event
		event.Publish(ctx, event.Event{
			Type:      event.EventToolError,
			Timestamp: time.Now(),
			Data: map[string]any{
				toolField:     call.Name,
				toolIDField:   call.ID,
				"duration_ms": result.Duration.Milliseconds(),
			},
			Error: err.Error(),
		})

		result.Error = err
		return result
	}

	// 5b. Success
	logger.Debug("tool execution completed", toolField, call.Name, "duration_ms", result.Duration.Milliseconds())

	// Publish tool complete event
	event.Publish(ctx, event.Event{
		Type:      event.EventToolComplete,
		Timestamp: time.Now(),
		Data: map[string]any{
			toolField:     call.Name,
			toolIDField:   call.ID,
			"duration_ms": result.Duration.Milliseconds(),
		},
	})

	result.Result = toolResult
	return result
}
