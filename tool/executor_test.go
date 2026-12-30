package tool

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockTool is a test double for Tool
type mockTool struct {
	name     string
	callFunc func(ctx context.Context, input string) (any, error)
}

func (m *mockTool) Call(ctx context.Context, input string) (any, error) {
	if m.callFunc != nil {
		return m.callFunc(ctx, input)
	}
	return "mock result", nil
}

func (m *mockTool) Name() string {
	return m.name
}

func (m *mockTool) Description() string {
	return "A mock tool for testing"
}

func (m *mockTool) Definition() *Definition {
	return &Definition{
		Type: "function",
		Function: FunctionDefinition{
			Name:        m.Name(),
			Description: m.Description(),
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"input": map[string]any{"type": "string"},
				},
			},
		},
	}
}

// TestSequentialExecutor_BasicExecution tests basic sequential execution
func TestSequentialExecutor_BasicExecution(t *testing.T) {
	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result1", nil
			},
		},
		"tool2": &mockTool{name: "tool2",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result2", nil
			},
		},
	}

	executor := NewSequentialExecutor(registry)

	calls := []Call{
		{ID: "1", Name: "tool1", Arguments: `{"input":"test1"}`},
		{ID: "2", Name: "tool2", Arguments: `{"input":"test2"}`},
	}

	results, err := executor.Execute(context.Background(), calls)
	require.NoError(t, err)
	require.Len(t, results, 2)

	assert.Equal(t, "1", results[0].ToolCallID)
	assert.Equal(t, "tool1", results[0].ToolName)
	assert.Equal(t, "result1", results[0].Result)
	assert.NoError(t, results[0].Error)

	assert.Equal(t, "2", results[1].ToolCallID)
	assert.Equal(t, "tool2", results[1].ToolName)
	assert.Equal(t, "result2", results[1].Result)
	assert.NoError(t, results[1].Error)
}

// TestSequentialExecutor_ErrorHandling tests error propagation
func TestSequentialExecutor_ErrorHandling(t *testing.T) {
	expectedErr := errors.New("tool error")
	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result1", nil
			},
		},
		"tool2": &mockTool{name: "tool2",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "", expectedErr
			},
		},
		"tool3": &mockTool{name: "tool3",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result3", nil
			},
		},
	}

	executor := NewSequentialExecutor(registry)

	calls := []Call{
		{ID: "1", Name: "tool1", Arguments: `{}`},
		{ID: "2", Name: "tool2", Arguments: `{}`},
		{ID: "3", Name: "tool3", Arguments: `{}`},
	}

	results, err := executor.Execute(context.Background(), calls)
	assert.Error(t, err)
	assert.Equal(t, expectedErr, err)
	require.Len(t, results, 3)
	require.ErrorIs(t, results[2].Error, ErrSkipped)

	assert.NoError(t, results[0].Error)
	assert.Equal(t, "result1", results[0].Result)
	assert.Equal(t, expectedErr, results[1].Error)
}

// TestSequentialExecutor_ContinueOnError tests continue-on-error behavior
func TestSequentialExecutor_ContinueOnError(t *testing.T) {
	expectedErr := errors.New("tool error")
	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result1", nil
			},
		},
		"tool2": &mockTool{name: "tool2",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "", expectedErr
			},
		},
		"tool3": &mockTool{name: "tool3",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result3", nil
			},
		},
	}

	executor := NewSequentialExecutor(registry, WithContinueOnError(true))

	calls := []Call{
		{ID: "1", Name: "tool1", Arguments: `{}`},
		{ID: "2", Name: "tool2", Arguments: `{}`},
		{ID: "3", Name: "tool3", Arguments: `{}`},
	}

	results, err := executor.Execute(context.Background(), calls)
	require.NoError(t, err) // No error returned when continuing
	require.Len(t, results, 3)

	assert.NoError(t, results[0].Error)
	assert.Equal(t, "result1", results[0].Result)
	assert.Equal(t, expectedErr, results[1].Error)
	assert.Nil(t, results[1].Result)
	assert.NoError(t, results[2].Error)
	assert.Equal(t, "result3", results[2].Result)
}

// TestSequentialExecutor_ToolNotFound tests missing tool handling
func TestSequentialExecutor_ToolNotFound(t *testing.T) {
	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1"},
	}

	executor := NewSequentialExecutor(registry, WithErrorPrefix("test-agent"))

	calls := []Call{
		{ID: "1", Name: "nonexistent", Arguments: `{}`},
	}

	results, err := executor.Execute(context.Background(), calls)
	assert.Error(t, err)
	assert.Empty(t, results)
	assert.ErrorContains(t, err, "test-agent")
	assert.ErrorContains(t, err, "nonexistent")
	assert.ErrorContains(t, err, "not registered")
}

// TestParallelExecutor_BasicExecution tests basic parallel execution
func TestParallelExecutor_BasicExecution(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		executionOrder := []string{}

		registry := map[string]Tool{
			"tool1": &mockTool{name: "tool1",
				callFunc: func(ctx context.Context, input string) (any, error) {
					time.Sleep(10 * time.Millisecond)
					mu.Lock()
					executionOrder = append(executionOrder, "tool1")
					mu.Unlock()
					return "result1", nil
				},
			},
			"tool2": &mockTool{name: "tool2",
				callFunc: func(ctx context.Context, input string) (any, error) {
					time.Sleep(5 * time.Millisecond)
					mu.Lock()
					executionOrder = append(executionOrder, "tool2")
					mu.Unlock()
					return "result2", nil
				},
			},
			"tool3": &mockTool{name: "tool3",
				callFunc: func(ctx context.Context, input string) (any, error) {
					mu.Lock()
					executionOrder = append(executionOrder, "tool3")
					mu.Unlock()
					return "result3", nil
				},
			},
		}

		executor := NewParallelExecutor(registry)

		calls := []Call{
			{ID: "1", Name: "tool1", Arguments: `{}`},
			{ID: "2", Name: "tool2", Arguments: `{}`},
			{ID: "3", Name: "tool3", Arguments: `{}`},
		}

		start := time.Now()
		results, err := executor.Execute(context.Background(), calls)
		duration := time.Since(start)

		require.NoError(t, err)
		require.Len(t, results, 3)

		// Verify results are in the same order as calls (not execution order)
		assert.Equal(t, "1", results[0].ToolCallID)
		assert.Equal(t, "result1", results[0].Result)
		assert.Equal(t, "2", results[1].ToolCallID)
		assert.Equal(t, "result2", results[1].Result)
		assert.Equal(t, "3", results[2].ToolCallID)
		assert.Equal(t, "result3", results[2].Result)

		assert.Equal(t, 10*time.Millisecond, duration)
		assert.Equal(t, []string{"tool3", "tool2", "tool1"}, executionOrder)
	})
}

// TestParallelExecutor_MaxConcurrency tests concurrency limiting
func TestParallelExecutor_MaxConcurrency(t *testing.T) {
	var mu sync.Mutex
	var maxConcurrent int
	var currentConcurrent int

	registry := map[string]Tool{
		"tool": &mockTool{name: "tool",
			callFunc: func(ctx context.Context, input string) (any, error) {
				mu.Lock()
				currentConcurrent++
				if currentConcurrent > maxConcurrent {
					maxConcurrent = currentConcurrent
				}
				mu.Unlock()

				time.Sleep(10 * time.Millisecond)

				mu.Lock()
				currentConcurrent--
				mu.Unlock()

				return "result", nil
			},
		},
	}

	executor := NewParallelExecutor(registry, WithMaxConcurrency(2))

	calls := []Call{
		{ID: "1", Name: "tool", Arguments: `{}`},
		{ID: "2", Name: "tool", Arguments: `{}`},
		{ID: "3", Name: "tool", Arguments: `{}`},
		{ID: "4", Name: "tool", Arguments: `{}`},
		{ID: "5", Name: "tool", Arguments: `{}`},
	}

	results, err := executor.Execute(context.Background(), calls)
	require.NoError(t, err)
	require.Len(t, results, 5)

	// Verify max concurrency was respected
	assert.LessOrEqual(t, maxConcurrent, 2, "Should not exceed max concurrency of 2")
	assert.Greater(t, maxConcurrent, 0, "Should have some concurrency")
}

// TestParallelExecutor_ErrorHandling tests error handling in parallel execution
func TestParallelExecutor_ErrorHandling(t *testing.T) {
	expectedErr := errors.New("tool error")
	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result1", nil
			},
		},
		"tool2": &mockTool{name: "tool2",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "", expectedErr
			},
		},
		"tool3": &mockTool{name: "tool3",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result3", nil
			},
		},
	}

	executor := NewParallelExecutor(registry)

	calls := []Call{
		{ID: "1", Name: "tool1", Arguments: `{}`},
		{ID: "2", Name: "tool2", Arguments: `{}`},
		{ID: "3", Name: "tool3", Arguments: `{}`},
	}

	results, err := executor.Execute(context.Background(), calls)
	assert.Error(t, err)
	assert.Len(t, results, 3)

	require.ErrorIs(t, err, expectedErr)
	require.ErrorIs(t, results[1].Error, expectedErr)
}

// TestParallelExecutor_ContinueOnError tests continue-on-error with parallel execution
func TestParallelExecutor_ContinueOnError(t *testing.T) {
	expectedErr := errors.New("tool error")
	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result1", nil
			},
		},
		"tool2": &mockTool{name: "tool2",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "", expectedErr
			},
		},
		"tool3": &mockTool{name: "tool3",
			callFunc: func(ctx context.Context, input string) (any, error) {
				return "result3", nil
			},
		},
	}

	executor := NewParallelExecutor(registry, WithContinueOnError(true))

	calls := []Call{
		{ID: "1", Name: "tool1", Arguments: `{}`},
		{ID: "2", Name: "tool2", Arguments: `{}`},
		{ID: "3", Name: "tool3", Arguments: `{}`},
	}

	results, err := executor.Execute(context.Background(), calls)
	require.NoError(t, err) // Should not return error when continuing
	require.Len(t, results, 3)

	// Count successes and failures
	var successCount, errorCount int
	for _, result := range results {
		if result.Error != nil {
			errorCount++
			assert.Equal(t, expectedErr, result.Error)
		} else {
			successCount++
		}
	}
	assert.Equal(t, 2, successCount)
	assert.Equal(t, 1, errorCount)
}

// TestNewExecutor_DefaultsToSequential tests that NewExecutor creates sequential executor
func TestNewExecutor_DefaultsToSequential(t *testing.T) {
	var executionOrder []string
	var mu sync.Mutex

	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1",
			callFunc: func(ctx context.Context, input string) (any, error) {
				mu.Lock()
				executionOrder = append(executionOrder, "tool1")
				mu.Unlock()
				time.Sleep(5 * time.Millisecond)
				return "result1", nil
			},
		},
		"tool2": &mockTool{name: "tool2",
			callFunc: func(ctx context.Context, input string) (any, error) {
				mu.Lock()
				executionOrder = append(executionOrder, "tool2")
				mu.Unlock()
				return "result2", nil
			},
		},
	}

	executor := NewExecutor(registry)

	calls := []Call{
		{ID: "1", Name: "tool1", Arguments: `{}`},
		{ID: "2", Name: "tool2", Arguments: `{}`},
	}

	results, err := executor.Execute(context.Background(), calls)
	require.NoError(t, err)
	require.Len(t, results, 2)

	// Should execute in order (sequential)
	assert.Equal(t, []string{"tool1", "tool2"}, executionOrder)
}

// TestExecutor_ContextCancellation tests context cancellation handling
func TestExecutor_ContextCancellation(t *testing.T) {
	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1",
			callFunc: func(ctx context.Context, input string) (any, error) {
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(100 * time.Millisecond):
					return "result1", nil
				}
			},
		},
	}

	executor := NewSequentialExecutor(registry)

	calls := []Call{
		{ID: "1", Name: "tool1", Arguments: `{}`},
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	results, err := executor.Execute(ctx, calls)
	assert.Error(t, err)
	assert.Len(t, results, 1)
	assert.ErrorIs(t, results[0].Error, context.Canceled)
}

// TestExecutor_Duration tests that duration is tracked
func TestExecutor_Duration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		registry := map[string]Tool{
			"tool1": &mockTool{name: "tool1",
				callFunc: func(ctx context.Context, input string) (any, error) {
					time.Sleep(10 * time.Millisecond)
					return "result", nil
				},
			},
		}

		executor := NewSequentialExecutor(registry)

		calls := []Call{
			{ID: "1", Name: "tool1", Arguments: `{}`},
		}

		results, err := executor.Execute(context.Background(), calls)
		require.NoError(t, err)
		require.Len(t, results, 1)

		assert.Equal(t, 10*time.Millisecond, results[0].Duration)
	})
}

// TestExecutor_InvalidJSON tests handling of invalid JSON arguments
func TestExecutor_InvalidJSON(t *testing.T) {
	registry := map[string]Tool{
		"tool1": &mockTool{name: "tool1"},
	}

	executor := NewSequentialExecutor(registry)

	// Create a call with invalid JSON arguments
	calls := []Call{
		{
			ID:        "1",
			Name:      "tool1",
			Arguments: "not valid json{",
		},
	}

	results, err := executor.Execute(context.Background(), calls)
	assert.Error(t, err)
	assert.Empty(t, results)
}

func TestCancelledDispatchPreservesIdentity(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	registry := map[string]Tool{"work": &mockTool{name: "work", callFunc: func(context.Context, string) (any, error) { t.Error("cancelled tool started"); return nil, nil }}}
	for _, exec := range []Executor{NewSequentialExecutor(registry), NewParallelExecutor(registry), NewParallelExecutor(registry, WithMaxConcurrency(1), WithContinueOnError(true))} {
		results, err := exec.Execute(ctx, []Call{{ID: "id", Name: "work"}})
		require.ErrorIs(t, err, context.Canceled)
		require.Len(t, results, 1)
		require.Equal(t, "work", results[0].ToolName)
		require.Equal(t, "id", results[0].ToolCallID)
		require.ErrorIs(t, results[0].Error, context.Canceled)
	}
}

func TestBatchPreflightNoDispatch(t *testing.T) {
	var started atomic.Int32
	write := &mockTool{name: "write", callFunc: func(context.Context, string) (any, error) {
		started.Add(1)
		return nil, nil
	}}
	type count struct {
		N int8 `json:"n"`
	}
	typed, err := NewFuncTool("count", "count", func(context.Context, count) (int, error) {
		started.Add(1)
		return 0, nil
	})
	require.NoError(t, err)
	registry := map[string]Tool{
		"write": write, "count": typed, "nil": nil, "typednil": (*mockTool)(nil),
		"invalid":     NewFuncToolFromMap("invalid", "invalid", map[string]any{"type": "bad"}, func(context.Context, count) (int, error) { return 0, nil }),
		"unsupported": NewFuncToolFromMap("unsupported", "unsupported", map[string]any{"$ref": "file:///no-load.json"}, func(context.Context, count) (int, error) { return 0, nil }),
	}
	for name, bad := range map[string]Call{
		"blank ID":           {ID: "  ", Name: "write", Arguments: "{}"},
		"duplicate ID":       {ID: "1", Name: "write", Arguments: "{}"},
		"unknown":            {ID: "2", Name: "unknown", Arguments: "{}"},
		"nil":                {ID: "2", Name: "nil", Arguments: "{}"},
		"typed nil":          {ID: "2", Name: "typednil", Arguments: "{}"},
		"non-object":         {ID: "2", Name: "write", Arguments: "[]"},
		"null":               {ID: "2", Name: "write", Arguments: "null"},
		"empty":              {ID: "2", Name: "write"},
		"duplicate nested":   {ID: "2", Name: "write", Arguments: `{"x":[{"id":1,"\u0069d":2}]}`},
		"extra token":        {ID: "2", Name: "write", Arguments: "{} true"},
		"schema mismatch":    {ID: "2", Name: "count", Arguments: `{"n":"3"}`},
		"typed overflow":     {ID: "2", Name: "count", Arguments: `{"n":999}`},
		"invalid schema":     {ID: "2", Name: "invalid", Arguments: "{}"},
		"unsupported schema": {ID: "2", Name: "unsupported", Arguments: "{}"},
	} {
		t.Run(name, func(t *testing.T) {
			batch := []Call{{ID: "1", Name: "write", Arguments: "{}"}, bad}
			for _, executor := range []Executor{NewSequentialExecutor(registry), NewParallelExecutor(registry, WithContinueOnError(true))} {
				results, err := executor.Execute(t.Context(), batch)
				require.Error(t, err)
				require.Empty(t, results)
				require.Zero(t, started.Load())
			}
		})
	}
}

func TestBatchExactInteger(t *testing.T) {
	const number int64 = 9007199254740993
	charge := NewFuncToolFromMap("charge", "charge", map[string]any{
		"type": "object", "properties": map[string]any{"id": map[string]any{"const": number}},
	}, func(_ context.Context, args struct {
		ID int64 `json:"id"`
	}) (int64, error) {
		return args.ID, nil
	})
	exec := NewSequentialExecutor(map[string]Tool{"charge": charge})
	calls := []Call{{ID: "one", Name: "charge", Arguments: `{"id":9007199254740993}`}}
	results, err := exec.Execute(t.Context(), calls)
	require.NoError(t, err)
	require.Equal(t, number, results[0].Result)
	calls[0].Arguments = `{"id":9007199254740992}`
	_, err = exec.Execute(t.Context(), calls)
	require.Error(t, err)
}

func TestStopQueuedCalls(t *testing.T) {
	expected := errors.New("first failure")
	var attempts atomic.Int32
	registry := map[string]Tool{"write": &mockTool{name: "write", callFunc: func(context.Context, string) (any, error) {
		attempts.Add(1)
		return nil, expected
	}}}
	calls := []Call{{ID: "first", Name: "write", Arguments: "{}"}, {ID: "second", Name: "write", Arguments: "{}"}}
	for _, exec := range []Executor{NewParallelExecutor(registry, WithMaxConcurrency(1)), NewSequentialExecutor(registry)} {
		attempts.Store(0)
		results, err := exec.Execute(t.Context(), calls)
		require.ErrorIs(t, err, expected)
		require.EqualValues(t, 1, attempts.Load())
		require.Len(t, results, 2)
		require.Equal(t, "second", results[1].ToolCallID)
		require.Equal(t, "write", results[1].ToolName)
		require.ErrorIs(t, results[1].Error, ErrSkipped)
	}
}

func TestStopJoinsAdmittedSibling(t *testing.T) {
	entered, done := make(chan struct{}), make(chan struct{})
	expected := errors.New("write failed")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	registry := map[string]Tool{
		"inflight": &mockTool{name: "inflight", callFunc: func(ctx context.Context, _ string) (any, error) {
			close(entered)
			<-ctx.Done()
			close(done)
			return nil, ctx.Err()
		}},
		"fail": &mockTool{name: "fail", callFunc: func(ctx context.Context, _ string) (any, error) {
			select {
			case <-entered:
				return nil, expected
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}},
		"queued": &mockTool{name: "queued", callFunc: func(context.Context, string) (any, error) {
			t.Error("queued call started")
			return nil, nil
		}},
	}
	calls := []Call{{ID: "1", Name: "inflight", Arguments: "{}"}, {ID: "2", Name: "fail", Arguments: "{}"}, {ID: "3", Name: "queued", Arguments: "{}"}}
	results, err := NewParallelExecutor(registry, WithMaxConcurrency(2)).Execute(ctx, calls)
	require.ErrorIs(t, err, expected)
	require.Len(t, results, 3)
	select {
	case <-done:
	default:
		t.Fatal("sibling did not finish")
	}
	for i, call := range calls {
		require.Equal(t, call.ID, results[i].ToolCallID)
		require.Equal(t, call.Name, results[i].ToolName)
	}
	require.ErrorIs(t, results[0].Error, context.Canceled)
	require.ErrorIs(t, results[0].Error, ErrOutcomeUnknown)
	require.ErrorIs(t, results[1].Error, expected)
	require.ErrorIs(t, results[2].Error, ErrSkipped)
}

func BenchmarkTypedBatch(b *testing.B) {
	type args struct {
		N int `json:"n"`
	}
	count, err := NewFuncTool("count", "count", func(_ context.Context, a args) (int, error) { return a.N, nil })
	require.NoError(b, err)
	executor := NewSequentialExecutor(map[string]Tool{"count": count})
	calls := []Call{{ID: "a", Name: "count", Arguments: `{"n":1}`}, {ID: "b", Name: "count", Arguments: `{"n":2}`}}
	for b.Loop() {
		if _, err := executor.Execute(b.Context(), calls); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRepeatedInvocationOwnsReceipt(t *testing.T) {
	attempts := 0
	work := &mockTool{name: "lookup", callFunc: func(context.Context, string) (any, error) {
		attempts++
		return map[string]int{"attempt": attempts}, nil
	}}
	exec := NewExecutor(map[string]Tool{"lookup": work})
	calls := []Call{{ID: "one", Name: "lookup", Arguments: "{}"}}
	first, err := exec.Execute(t.Context(), calls)
	require.NoError(t, err)
	first[0].Result.(map[string]int)["attempt"] = 99
	second, err := exec.Execute(t.Context(), calls)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"attempt": 2}, second[0].Result)
}
