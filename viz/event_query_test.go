package viz

import (
	"fmt"
	"testing"
	"time"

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
