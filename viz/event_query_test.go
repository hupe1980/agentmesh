package viz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventStore_Query_ByType(t *testing.T) {
	store := NewEventStore(100)
	runID := "test-run-1"

	// Add events of different types
	events := []ExecutionEvent{
		{ID: "e1", RunID: runID, Type: EventNodeStart, Node: "node1", Timestamp: time.Now()},
		{ID: "e2", RunID: runID, Type: EventNodeComplete, Node: "node1", Timestamp: time.Now()},
		{ID: "e3", RunID: runID, Type: EventNodeStart, Node: "node2", Timestamp: time.Now()},
		{ID: "e4", RunID: runID, Type: EventStateUpdate, Node: "node1", Timestamp: time.Now()},
	}

	for _, event := range events {
		err := store.Append(event)
		require.NoError(t, err)
	}

	// Query by type
	filter := EventFilter{
		Types: []EventType{EventNodeStart},
	}
	results, err := store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 2)

	// Verify correct events returned
	for _, event := range results {
		assert.Equal(t, EventNodeStart, event.Type)
	}
}

type failingDenialStore struct {
	checkpoint.Checkpointer
	err error
}

func (s *failingDenialStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if s.err != nil {
		return s.err
	}
	return s.Checkpointer.Save(ctx, cp)
}

func TestDeniedEvent(t *testing.T) {
	for _, capacity := range []int{0, 16} {
		t.Run(fmt.Sprint(capacity), func(t *testing.T) {
			const id, reviewer = "job", "private-reviewer"
			s, err := NewServer(Config{})
			require.NoError(t, err)
			s.eventStore = NewEventStore(capacity)
			ctx := NewGraphEventHandler(s, id).SubscribeToGraph(t.Context())
			var confirmations []event.Event
			event.BusFromContext(ctx).Subscribe(event.HandlerFunc(func(_ context.Context, e event.Event) error {
				confirmations = append(confirmations, e)
				return nil
			}), event.EventReviewDenied, event.EventGraphComplete)
			store := &failingDenialStore{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
			effects := 0
			g, err := graph.New().Node("ship", func(context.Context, graph.Scope) (*graph.Command, error) {
				effects++
				return graph.To(graph.END)
			}, graph.END).Start("ship").InterruptAfter("ship").WithWorkflow("denial", 1).WithCheckpointer(store, id).Build()
			require.NoError(t, err)
			_, err = graph.Collect(g.Run(ctx, nil))
			var pause *graph.InterruptError
			require.ErrorAs(t, err, &pause)
			store.err = errors.New("write failed")
			require.ErrorIs(t, g.Reject(ctx, id, pause.PauseID, reviewer), store.err)
			require.Empty(t, confirmations)
			run, err := s.eventStore.GetRun(id)
			require.NoError(t, err)
			require.Equal(t, StatusPaused, run.Status)
			store.err = nil
			require.NoError(t, g.Reject(ctx, id, pause.PauseID, reviewer))
			require.ErrorIs(t, g.Reject(ctx, id, pause.PauseID, reviewer), graph.ErrStaleApproval)
			require.Equal(t, 1, effects)
			require.Len(t, confirmations, 1)
			result := confirmations[0]
			require.Equal(t, event.EventReviewDenied, result.Type)
			require.Equal(t, id, result.RunID)
			require.Equal(t, map[string]any{"phase": "after", "count": 1}, result.Data)
			require.Empty(t, result.Node)
			require.Empty(t, result.Error)
			run, err = s.eventStore.GetRun(id)
			require.NoError(t, err)
			require.Equal(t, StatusDenied, run.Status)
			require.Nil(t, run.Review)
			require.NotNil(t, run.EndTime)
			require.NotContains(t, fmt.Sprint(run), reviewer)
			require.NotContains(t, fmt.Sprint(run), pause.PauseID)
			if capacity == 0 {
				require.True(t, run.Truncated)
				require.Empty(t, run.Events)
			} else {
				denials, err := s.eventStore.Query(id, EventFilter{Types: []EventType{EventReviewDenied}})
				require.NoError(t, err)
				require.Len(t, denials, 1)
			}
		})
	}
}

func TestReviewEventFields(t *testing.T) {
	for _, typ := range []event.Type{event.EventReviewDenied, event.EventReconciliationRequired, event.EventReviewClosed} {
		e := event.Event{Type: typ, Node: "private-node", Error: "private-error", Data: map[string]any{
			"phase": "before", "count": 2, "user": "private-user", "case": "private-case", "tool_result": "private-receipt",
		}}
		got := ConvertGraphEvent(e, "job")
		require.Equal(t, map[string]any{"phase": "before", "count": 2}, got.Payload.Metadata)
		require.NotContains(t, fmt.Sprint(got), "private")
	}
}

func TestReviewRunSummary(t *testing.T) {
	s, err := NewServer(Config{})
	require.NoError(t, err)
	require.NoError(t, s.eventStore.Append(ExecutionEvent{RunID: "job", Type: EventToolStart,
		Payload: EventPayload{ToolArgs: map[string]any{"arg": "private-argument"}}}))
	require.NoError(t, s.eventStore.Append(ExecutionEvent{RunID: "job", Type: EventReviewDenied}))
	get := func(path string) string {
		t.Helper()
		out := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, out.Code)
		return out.Body.String()
	}
	summary := get("/api/runs")
	require.Contains(t, summary, "denied")
	require.NotContains(t, summary, "private-argument")
	require.Contains(t, get("/api/runs/job"), "private-argument")
}

func TestReviewOutcomes(t *testing.T) {
	for _, capacity := range []int{0, 1, 16} {
		t.Run(fmt.Sprint(capacity), func(t *testing.T) {
			s, err := NewServer(Config{})
			require.NoError(t, err)
			s.eventStore = NewEventStore(capacity)
			s.analyticsCollector = NewAnalyticsCollector(s.eventStore)
			h := NewGraphEventHandler(s, "job")
			send := func(typ event.Type, attempt uint64) {
				t.Helper()
				e := event.Event{Type: typ, RunID: "job", Attempt: attempt, Timestamp: time.Unix(int64(attempt), 0)}
				e.Data = map[string]any{"phase": "before", "count": 2, "durable": true}
				require.NoError(t, h.HandleEvent(t.Context(), e))
			}
			check := func(status RunStatus, ended bool) {
				t.Helper()
				run, err := s.eventStore.GetRun("job")
				require.NoError(t, err)
				require.Equal(t, status, run.Status)
				require.Equal(t, ended, run.EndTime != nil)
				require.Equal(t, status == StatusPaused, run.Review != nil)
				for _, path := range []string{"state", "analytics"} {
					req := httptest.NewRequest(http.MethodGet, "/api/runs/job/"+path, nil)
					out := httptest.NewRecorder()
					s.httpServer.Handler.ServeHTTP(out, req)
					require.Equal(t, http.StatusOK, out.Code, out.Body.String())
					var body map[string]any
					require.NoError(t, json.Unmarshal(out.Body.Bytes(), &body))
					require.Equal(t, string(status), body["status"])
					if path == "state" {
						require.Equal(t, string(status), body["state"])
					}
				}
			}
			send(event.EventInterrupt, 1)
			check(StatusPaused, false)
			send(event.EventResume, 2)
			send(event.EventReconciliationRequired, 2)
			send(event.EventGraphError, 2)
			s.finishAttempt("job", StatusFailed)
			check(StatusReconciliationRequired, false)
			send(event.EventReviewClosed, 3)
			send(event.EventGraphComplete, 2)
			s.finishAttempt("job", StatusCompleted)
			check(StatusClosed, true)
		})
	}
}

func TestEventStore_Query_ByNode(t *testing.T) {
	store := NewEventStore(100)
	runID := "test-run-1"

	// Add events for different nodes
	events := []ExecutionEvent{
		{ID: "e1", RunID: runID, Type: EventNodeStart, Node: "node1", Timestamp: time.Now()},
		{ID: "e2", RunID: runID, Type: EventNodeComplete, Node: "node2", Timestamp: time.Now()},
		{ID: "e3", RunID: runID, Type: EventNodeStart, Node: "node1", Timestamp: time.Now()},
	}

	for _, event := range events {
		err := store.Append(event)
		require.NoError(t, err)
	}

	// Query by node
	filter := EventFilter{
		Nodes: []string{"node1"},
	}
	results, err := store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 2)

	// Verify correct events returned
	for _, event := range results {
		assert.Equal(t, "node1", event.Node)
	}
}

func TestEventStore_Query_ByTimeRange(t *testing.T) {
	store := NewEventStore(100)
	runID := "test-run-1"

	now := time.Now()
	past := now.Add(-1 * time.Hour)
	future := now.Add(1 * time.Hour)

	// Add events at different times
	events := []ExecutionEvent{
		{ID: "e1", RunID: runID, Type: EventNodeStart, Node: "node1", Timestamp: past},
		{ID: "e2", RunID: runID, Type: EventNodeComplete, Node: "node1", Timestamp: now},
		{ID: "e3", RunID: runID, Type: EventNodeStart, Node: "node2", Timestamp: future},
	}

	for _, event := range events {
		err := store.Append(event)
		require.NoError(t, err)
	}

	// Query by time range
	startTime := past.Add(30 * time.Minute)
	filter := EventFilter{
		StartTime: &startTime,
	}
	results, err := store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 2) // now and future events

	// Verify correct events returned
	for _, event := range results {
		assert.True(t, event.Timestamp.After(past) || event.Timestamp.Equal(now))
	}
}

func TestEventStore_Query_BySearchText(t *testing.T) {
	store := NewEventStore(100)
	runID := "test-run-1"

	// Add events with different content
	events := []ExecutionEvent{
		{ID: "e1", RunID: runID, Type: EventNodeStart, Node: "analyzer", Timestamp: time.Now()},
		{ID: "e2", RunID: runID, Type: EventNodeComplete, Node: "processor", Timestamp: time.Now()},
		{ID: "e3", RunID: runID, Type: EventNodeError, Node: "validator", Timestamp: time.Now(),
			Payload: EventPayload{Error: "validation failed"}},
	}

	for _, event := range events {
		err := store.Append(event)
		require.NoError(t, err)
	}

	// Query by search text
	filter := EventFilter{
		SearchText: "valid",
	}
	results, err := store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 1)
	assert.Equal(t, "e3", results[0].ID)
}

func TestEventStore_Query_Pagination(t *testing.T) {
	store := NewEventStore(100)
	runID := "test-run-1"

	// Add 10 events
	for i := 0; i < 10; i++ {
		event := ExecutionEvent{
			ID:        generateEventID(),
			RunID:     runID,
			Type:      EventNodeStart,
			Node:      "node",
			Timestamp: time.Now(),
			Superstep: i,
		}
		err := store.Append(event)
		require.NoError(t, err)
	}

	// Query with limit
	filter := EventFilter{
		Limit: 5,
	}
	results, err := store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 5)

	// Query with offset
	filter = EventFilter{
		Offset: 5,
	}
	results, err = store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 5)

	// Query with limit and offset
	filter = EventFilter{
		Limit:  3,
		Offset: 2,
	}
	results, err = store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 3)
}

func TestEventStore_Query_Combined(t *testing.T) {
	store := NewEventStore(100)
	runID := "test-run-1"

	// Add various events
	events := []ExecutionEvent{
		{ID: "e1", RunID: runID, Type: EventNodeStart, Node: "node1", Timestamp: time.Now()},
		{ID: "e2", RunID: runID, Type: EventNodeStart, Node: "node2", Timestamp: time.Now()},
		{ID: "e3", RunID: runID, Type: EventNodeComplete, Node: "node1", Timestamp: time.Now()},
		{ID: "e4", RunID: runID, Type: EventNodeStart, Node: "node1", Timestamp: time.Now()},
	}

	for _, event := range events {
		err := store.Append(event)
		require.NoError(t, err)
	}

	// Query with multiple filters
	filter := EventFilter{
		Types: []EventType{EventNodeStart},
		Nodes: []string{"node1"},
	}
	results, err := store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 2) // e1 and e4

	// Verify results
	for _, event := range results {
		assert.Equal(t, EventNodeStart, event.Type)
		assert.Equal(t, "node1", event.Node)
	}
}

func TestEventStore_Query_NonExistentRun(t *testing.T) {
	store := NewEventStore(100)

	filter := EventFilter{
		Types: []EventType{EventNodeStart},
	}
	results, err := store.Query("non-existent", filter)
	assert.Error(t, err)
	assert.Nil(t, results)
	assert.Contains(t, err.Error(), "not found")
}

func TestEventStore_Query_EmptyFilter(t *testing.T) {
	store := NewEventStore(100)
	runID := "test-run-1"

	// Add events
	for i := 0; i < 5; i++ {
		event := ExecutionEvent{
			ID:        generateEventID(),
			RunID:     runID,
			Type:      EventNodeStart,
			Node:      "node",
			Timestamp: time.Now(),
		}
		err := store.Append(event)
		require.NoError(t, err)
	}

	// Query with empty filter (should return all events)
	filter := EventFilter{}
	results, err := store.Query(runID, filter)
	require.NoError(t, err)
	assert.Len(t, results, 5)
}

func TestRetainedEvents(t *testing.T) {
	s := NewEventStore(2)
	s.InitRun("r", "workflow")
	first := time.Unix(1, 0)
	for i := range 10 {
		e := ExecutionEvent{RunID: "r", Type: EventNodeStart, Node: "gone", ID: "old", Superstep: i, Timestamp: first}
		if i >= 8 {
			e.Node = "current"
			e.ID = ""
		}
		require.NoError(t, s.Append(e))
	}
	run, err := s.GetRun("r")
	require.NoError(t, err)
	require.Equal(t, first, run.StartTime)
	require.Equal(t, "workflow", run.GraphID)
	order, err := s.GetEvents("r", 0)
	require.NoError(t, err)
	query, err := s.Query("r", EventFilter{Types: []EventType{EventNodeStart}})
	require.NoError(t, err)
	for _, events := range [][]ExecutionEvent{run.Events, s.GetRuns()[0].Events, order, query} {
		require.Len(t, events, 2)
		require.Equal(t, 8, events[0].Superstep)
		require.Equal(t, 9, events[1].Superstep)
	}
	gone, err := s.Query("r", EventFilter{Nodes: []string{"gone"}})
	require.NoError(t, err)
	require.Empty(t, gone)
}

func TestReviewStatus(t *testing.T) {
	store := NewEventStore(2)
	for _, typ := range []EventType{EventGraphStart, EventInterrupt, EventResume, EventInterrupt} {
		require.NoError(t, store.Append(ExecutionEvent{RunID: "review", Type: typ, Timestamp: time.Now()}))
	}
	run, err := store.GetRun("review")
	require.NoError(t, err)
	require.Equal(t, StatusPaused, run.Status)
	require.Nil(t, run.EndTime)
	analytics, err := NewAnalyticsCollector(store).CollectRunAnalytics("review")
	require.NoError(t, err)
	require.Equal(t, string(StatusPaused), analytics.Status)
}

func TestAttemptIsolation(t *testing.T) {
	store := NewEventStore(2)
	for _, x := range []ExecutionEvent{
		{RunID: "a", Attempt: 1, Type: EventGraphStart},
		{RunID: "a", Attempt: 1, Type: EventInterrupt},
		{RunID: "b", Attempt: 2, Type: EventGraphComplete},
		{RunID: "a", Attempt: 3, Type: EventResume},
		{RunID: "a", Attempt: 3, Type: EventInterrupt},
		{RunID: "a", Attempt: 1, Type: EventGraphComplete},
	} {
		require.NoError(t, store.Append(x))
	}
	first, err := store.GetRun("a")
	require.NoError(t, err)
	require.True(t, first.Truncated)
	require.Equal(t, StatusPaused, first.Status)
	second, err := store.GetRun("b")
	require.NoError(t, err)
	require.False(t, second.Truncated)
	require.Equal(t, StatusCompleted, second.Status)
	metrics, err := NewAnalyticsCollector(store).CollectRunAnalytics("a")
	require.NoError(t, err)
	require.True(t, metrics.Truncated)
	require.Equal(t, "paused", metrics.Status)
}

func TestReviewAtZeroCapacity(t *testing.T) {
	store := NewEventStore(0)
	e := ExecutionEvent{RunID: "job", Type: EventInterrupt, Attempt: 3, Payload: EventPayload{Metadata: map[string]any{"durable": true, "secret": "private-marker"}}}
	require.NoError(t, store.Append(e))
	run, err := store.GetRun("job")
	require.NoError(t, err)
	require.True(t, run.Truncated)
	require.True(t, run.Review.Durable)
	require.NotContains(t, fmt.Sprint(run), "private-marker")
	run.Review.Durable = false
	require.NoError(t, store.Append(ExecutionEvent{RunID: "job", Type: EventGraphComplete, Attempt: 1}))
	run, err = store.GetRun("job")
	require.NoError(t, err)
	require.True(t, run.Review.Durable)
	require.NoError(t, store.Append(ExecutionEvent{RunID: "job", Type: EventResume, Attempt: 4}))
	run, err = store.GetRun("job")
	require.NoError(t, err)
	require.Nil(t, run.Review)
}
