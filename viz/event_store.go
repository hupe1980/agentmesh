package viz

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// EventType represents the type of execution event
type EventType string

// Event type constants
const (
	// EventNodeStart indicates a node has started execution
	EventNodeStart EventType = "node_start"
	// EventNodeComplete indicates a node completed successfully
	EventNodeComplete EventType = "node_complete"
	// EventNodeError indicates a node execution failed
	EventNodeError EventType = "node_error"
	// EventStepStart indicates a step has started
	EventStepStart EventType = "step_start"
	// EventStepEnd indicates a step has ended
	EventStepEnd EventType = "step_end"
	// EventStateUpdate indicates state was updated
	EventStateUpdate EventType = "state_update"
	// EventCheckpoint indicates a checkpoint was saved
	EventCheckpoint EventType = "checkpoint"
	// EventInterrupt indicates execution was interrupted
	EventInterrupt EventType = "interrupt"
)

// ReviewStatus is the bounded, non-sensitive projection of an interrupt.
type ReviewStatus struct {
	Durable bool `json:"durable"`
}

// RunEvents is an insertion-ordered snapshot of a run's retained events.
type RunEvents struct {
	Review    *ReviewStatus    `json:"review,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
	RunID     string           `json:"id"`
	Events    []ExecutionEvent `json:"events,omitempty"`
	StartTime time.Time        `json:"start_time"`
	EndTime   *time.Time       `json:"end_time,omitempty"`
	Status    RunStatus        `json:"status"`

	GraphID string `json:"graph_id,omitempty"`
}

// Only internal records use wrapped storage. Reads return a contiguous copy.
type eventRing struct {
	RunEvents
	head          int
	latestAttempt uint64
}

func (r *eventRing) snapshot(includeEvents bool) *RunEvents {
	out := r.RunEvents
	if r.Review != nil {
		review := *r.Review
		out.Review = &review
	}
	out.Events = nil
	if includeEvents {
		out.Events = make([]ExecutionEvent, len(r.Events))
		n := copy(out.Events, r.Events[r.head:])
		copy(out.Events[n:], r.Events[:r.head])
	}
	if r.EndTime != nil {
		end := *r.EndTime
		out.EndTime = &end
	}
	return &out
}

// EventStore stores execution events in memory with a circular buffer
type EventStore struct {
	mu      sync.RWMutex
	runs    map[string]*eventRing
	maxSize int
}

// NewEventStore creates a new event store
func NewEventStore(maxSize int) *EventStore {
	return &EventStore{
		runs:    make(map[string]*eventRing),
		maxSize: maxSize,
	}
}

// InitRun associates graph metadata with a run before the first event.
func (es *EventStore) InitRun(runID, graphID string) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.ensureRun(runID, graphID)
}

func (es *EventStore) ensureRun(id, graph string) *eventRing {
	run := es.runs[id]
	if run == nil {
		run = &eventRing{RunEvents: RunEvents{RunID: id, GraphID: graph, Status: StatusRunning}}
		es.runs[id] = run
	}
	return run
}

// Append retains the newest events and keeps status even with zero capacity.
func (es *EventStore) Append(event ExecutionEvent) error {
	es.appendEvent(event)
	return nil
}

// appendEvent reports whether the event belongs to the current attempt.
func (es *EventStore) appendEvent(event ExecutionEvent) bool {
	es.mu.Lock()
	defer es.mu.Unlock()
	run := es.ensureRun(event.RunID, "")
	if event.Attempt > 0 && event.Attempt < run.latestAttempt {
		return false
	}
	switch event.Type {
	case EventGraphStart, EventResume, EventInterrupt, EventReviewDenied, EventReconciliationRequired, EventReviewClosed:
		run.latestAttempt = max(run.latestAttempt, event.Attempt)
	}
	if len(run.Events) >= es.maxSize {
		run.Truncated = true
	}
	if run.StartTime.IsZero() {
		run.StartTime = event.Timestamp
	}
	switch {
	case len(run.Events) < es.maxSize:
		run.Events = append(run.Events, event)
	case es.maxSize > 0:
		run.Events[run.head] = event
		run.head = (run.head + 1) % es.maxSize
	}

	run.transition(event)
	return true
}

func (r *eventRing) transition(event ExecutionEvent) {
	// Generic errors and completion callbacks can follow a review outcome.
	// Only explicit closure can settle an unresolved case.
	closing := r.Status == StatusReconciliationRequired && event.Type == EventReviewClosed
	if r.Status.reviewStopped() && !closing {
		return
	}
	switch event.Type {
	case EventGraphStart, EventResume:
		r.Status = StatusRunning
		r.EndTime = nil
	case EventInterrupt:
		durable, _ := event.Payload.Metadata["durable"].(bool)
		r.Review = &ReviewStatus{Durable: durable}
		r.Status = StatusPaused
		r.EndTime = nil
	case EventReviewDenied, EventReviewClosed:
		r.Status = StatusDenied
		if event.Type == EventReviewClosed {
			r.Status = StatusClosed
		}
		at := event.Timestamp
		r.EndTime = &at
	case EventReconciliationRequired:
		r.Status = StatusReconciliationRequired
		r.EndTime = nil
	case EventNodeComplete:
		if event.Payload.Error != "" {
			r.Status = StatusFailed
			now := time.Now()
			r.EndTime = &now
		}
	case EventNodeError, EventGraphError:
		r.Status = StatusFailed
		now := time.Now()
		r.EndTime = &now
	case EventGraphComplete:
		r.Status = StatusCompleted
		now := time.Now()
		r.EndTime = &now
	}

	if r.Status != StatusPaused {
		r.Review = nil
	}
}

// GetEvents retrieves events for a specific run starting from a superstep
func (es *EventStore) GetEvents(runID string, fromStep int64) ([]ExecutionEvent, error) {
	es.mu.RLock()
	defer es.mu.RUnlock()

	run, exists := es.runs[runID]
	if !exists {
		return nil, fmt.Errorf("run not found: %s", runID)
	}

	filtered := make([]ExecutionEvent, 0, len(run.Events))
	for i := range run.Events {
		event := run.Events[(run.head+i)%len(run.Events)]
		if int64(event.Superstep) >= fromStep {
			filtered = append(filtered, event)
		}
	}
	return filtered, nil
}

// Query returns a page of matching retained events in stable timestamp order.
func (es *EventStore) Query(runID string, filter EventFilter) ([]ExecutionEvent, error) {
	events, _, err := es.page(runID, filter)
	return events, err
}

func (es *EventStore) page(runID string, filter EventFilter) ([]ExecutionEvent, int, error) {
	if filter.Offset < 0 || filter.Limit < 0 {
		return nil, 0, fmt.Errorf("negative event pagination")
	}
	run, err := es.GetRun(runID)
	if err != nil {
		return nil, 0, err
	}
	term := strings.ToLower(filter.SearchText)
	filtered := slices.DeleteFunc(run.Events, func(e ExecutionEvent) bool {
		return !filter.matches(e, term)
	})
	// Sort by timestamp
	sort.SliceStable(filtered, func(i, j int) bool {
		return filtered[i].Timestamp.Before(filtered[j].Timestamp)
	})

	total := len(filtered)
	filtered = filtered[min(total, filter.Offset):]
	if filter.Limit > 0 && filter.Limit < len(filtered) {
		filtered = filtered[:filter.Limit]
	}
	return filtered, total, nil
}

func (f EventFilter) matches(e ExecutionEvent, term string) bool {
	if len(f.Types) > 0 && !slices.Contains(f.Types, e.Type) || len(f.Nodes) > 0 && !slices.Contains(f.Nodes, e.Node) {
		return false
	}
	if f.StartTime != nil && e.Timestamp.Before(*f.StartTime) || f.EndTime != nil && e.Timestamp.After(*f.EndTime) {
		return false
	}
	return term == "" || strings.Contains(strings.ToLower(e.Node), term) ||
		strings.Contains(strings.ToLower(string(e.Type)), term) || strings.Contains(strings.ToLower(e.Payload.Error), term)
}

// GetRun retrieves run metadata
func (es *EventStore) GetRun(runID string) (*RunEvents, error) {
	es.mu.RLock()
	defer es.mu.RUnlock()

	run, exists := es.runs[runID]
	if !exists {
		return nil, fmt.Errorf("run not found: %s", runID)
	}

	return run.snapshot(true), nil
}

// GetRuns retrieves all runs
func (es *EventStore) GetRuns() []*RunEvents {
	return es.runsSnapshot(true)
}

func (es *EventStore) runsSnapshot(includeEvents bool) []*RunEvents {
	es.mu.RLock()
	defer es.mu.RUnlock()

	runs := make([]*RunEvents, 0, len(es.runs))
	for _, run := range es.runs {
		runs = append(runs, run.snapshot(includeEvents))
	}

	return runs
}

// UpdateRunStatus updates the status of a run
func (es *EventStore) UpdateRunStatus(runID string, status RunStatus) error {
	es.mu.Lock()
	defer es.mu.Unlock()

	run, exists := es.runs[runID]
	if !exists {
		return fmt.Errorf("run not found: %s", runID)
	}

	if run.Status.reviewStopped() {
		return nil
	}
	run.Status = status
	if status != StatusPaused {
		run.Review = nil
	}
	run.EndTime = nil
	if status == StatusCanceled || status == StatusCompleted || status == StatusFailed || status == StatusDenied || status == StatusClosed {
		now := time.Now()
		run.EndTime = &now
	}

	return nil
}

// Clear removes all events for a run
func (es *EventStore) Clear(runID string) error {
	es.mu.Lock()
	defer es.mu.Unlock()

	delete(es.runs, runID)
	return nil
}
