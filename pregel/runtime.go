package pregel

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hupe1980/agentmesh/internal/diagnostic"
	"github.com/hupe1980/agentmesh/internal/safego"
	"github.com/hupe1980/agentmesh/logging"
	"github.com/hupe1980/agentmesh/metrics"
	"github.com/hupe1980/agentmesh/quota"
	"github.com/hupe1980/agentmesh/trace"
)

// FrontierInfo contains diagnostics about the active frontier in a superstep.
type FrontierInfo struct {
	// Size is the number of vertices in the frontier
	Size int
	// Nodes is the sorted list of vertex names in the frontier
	Nodes []string
}

// Runtime executes one generation of messages per superstep.
// Workers own outgoing batches until every vertex in the round succeeds.
type Runtime[S any, M any] struct {
	graph Graph[S, M]
	opts  RuntimeOptions[S, M]

	messageBus MessageBus[M] // Pluggable message storage backend

	aggMu          sync.Mutex // Protects aggregator state (see concurrency model above)
	aggregators    map[string]Aggregator
	aggregates     map[string]any // Current superstep aggregates (read-only for vertices)
	nextAggregates map[string]any // Next superstep aggregates (write-only during execution)

	// Only destinations with pending messages need a counter.
	pendingMu  sync.Mutex
	pending    map[string]int
	running    atomic.Bool
	supersteps atomic.Int64
	vertices   atomic.Int64
	messages   atomic.Int64

	// Event emission for Run execution (thread-safe channel wrapper)
	eventChanMu sync.RWMutex
	eventChan   *safeEventChan[M]

	// Resource quota management (optional)
	quotaManager *quota.Manager

	// Scheduler determines vertex execution order within each superstep
	scheduler Scheduler
}

// initializeAggregators creates and initializes aggregator maps from the provided configuration.
// Filters out nil or empty-named aggregators and initializes each with its Zero value.
// Returns nil for all maps if no valid aggregators are found.
func initializeAggregators(optsAggregators map[string]Aggregator) (
	aggregators map[string]Aggregator,
	aggregates map[string]any,
	nextAggregates map[string]any,
) {
	if len(optsAggregators) == 0 {
		return nil, nil, nil
	}

	aggregators = make(map[string]Aggregator, len(optsAggregators))
	aggregates = make(map[string]any, len(optsAggregators))
	nextAggregates = make(map[string]any, len(optsAggregators))

	for name, agg := range optsAggregators {
		if name == "" || agg == nil {
			continue
		}
		aggregators[name] = agg
		aggregates[name] = agg.Zero()
		nextAggregates[name] = agg.Zero()
	}

	// If all aggregators were filtered out, return nil
	if len(aggregators) == 0 {
		return nil, nil, nil
	}

	return aggregators, aggregates, nextAggregates
}

// NewRuntime creates a new runtime for the given graph.
// Returns an error if graph is nil or invalid.
func NewRuntime[S any, M any](graph Graph[S, M], optFns ...RuntimeOption[S, M]) (*Runtime[S, M], error) {
	if graph == nil {
		return nil, ErrGraphRequired
	}

	opts := defaultRuntimeOptions[S, M]()
	for _, fn := range optFns {
		if fn != nil {
			fn(&opts)
		}
	}
	if opts.MaxWorkers <= 0 {
		opts.MaxWorkers = defaultRuntimeOptions[S, M]().MaxWorkers
	}
	if opts.InitialSuperstep < 0 {
		return nil, errors.New("pregel: negative initial superstep")
	}

	// Initialize aggregators
	aggregators, aggregates, nextAggregates := initializeAggregators(opts.Aggregators)

	// Create message bus (use provided bus or default to in-memory)
	var messageBus MessageBus[M]
	if opts.MessageBus != nil {
		messageBus = opts.MessageBus
	} else {
		messageBus = NewInMemoryMessageBus(opts.MaxMailboxSize, opts.SendTimeout, opts.Combiner)
	}

	// Create quota manager if configured
	var quotaManager *quota.Manager
	if opts.QuotaConfig != nil {
		quotaManager = quota.New(
			quota.WithMaxMemoryBytes(opts.QuotaConfig.MaxMemoryBytes),
			quota.WithMaxGoroutines(opts.QuotaConfig.MaxGoroutines),
			quota.WithMaxExecutionTime(opts.QuotaConfig.MaxExecutionTime),
		)
	}

	// Use provided scheduler or default to TopologicalScheduler
	scheduler := opts.Scheduler
	if scheduler == nil {
		scheduler = NewTopologicalScheduler()
	}

	runtime := &Runtime[S, M]{
		graph:          graph,
		opts:           opts,
		messageBus:     messageBus,
		aggregators:    aggregators,
		aggregates:     aggregates,
		nextAggregates: nextAggregates,

		quotaManager: quotaManager,
		scheduler:    scheduler,
	}
	runtime.SetSuperstep(opts.InitialSuperstep)
	return runtime, nil
}

// Deliver injects messages into the mailbox and schedules their targets for execution.
// Seed only between runs. Concurrent injection would bypass the delivery barrier.
func (r *Runtime[S, M]) Deliver(ctx context.Context, messages ...Message[M]) error {
	if len(messages) == 0 {
		return nil
	}

	// Early context check to fail fast if already cancelled
	if err := ctx.Err(); err != nil {
		return err
	}

	if !r.running.CompareAndSwap(false, true) {
		return errors.New("pregel: cannot seed a busy runtime")
	}
	defer r.running.Store(false)
	return r.recordDeliveries(ctx, messages)
}

// Stats snapshots the current runtime metrics.
func (r *Runtime[S, M]) Stats() RuntimeStats {
	return RuntimeStats{
		Supersteps: r.supersteps.Load(),
		Vertices:   r.vertices.Load(),
		Messages:   r.messages.Load(),
	}
}

// SetSuperstep seeds the superstep counter. Useful when resuming from a
// persisted snapshot. It overwrites any previously recorded value.
func (r *Runtime[S, M]) SetSuperstep(superstep int64) {
	if superstep < 0 {
		superstep = 0
	}
	r.supersteps.Store(superstep)
}

// CurrentSuperstep returns the superstep counter without exposing atomics.
func (r *Runtime[S, M]) CurrentSuperstep() int64 {
	return r.supersteps.Load()
}

func (r *Runtime[S, M]) snapshotAggregates() map[string]any {
	r.aggMu.Lock()
	defer r.aggMu.Unlock()
	if len(r.aggregates) == 0 {
		return nil
	}
	snapshot := make(map[string]any, len(r.aggregates))
	maps.Copy(snapshot, r.aggregates)
	return snapshot
}

// Aggregates returns a snapshot of the current aggregated values.
// This is typically called after Run() completes to retrieve final aggregates.
func (r *Runtime[S, M]) Aggregates() map[string]any {
	return r.snapshotAggregates()
}

func (r *Runtime[S, M]) recordAggregation(name string, value any) error {
	if len(r.aggregators) == 0 {
		return fmt.Errorf("%w", ErrAggregatorsNotConfigured)
	}
	r.aggMu.Lock()
	defer r.aggMu.Unlock()
	agg, ok := r.aggregators[name]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownAggregator, name)
	}
	if r.nextAggregates == nil {
		r.nextAggregates = make(map[string]any, len(r.aggregators))
	}
	current := r.nextAggregates[name]
	if current == nil {
		current = agg.Zero()
	}
	r.nextAggregates[name] = agg.Aggregate(current, value)
	return nil
}

func (r *Runtime[S, M]) finalizeAggregators() {
	if len(r.aggregators) == 0 {
		return
	}
	r.aggMu.Lock()
	defer r.aggMu.Unlock()
	if r.aggregates == nil {
		r.aggregates = make(map[string]any, len(r.aggregators))
	}
	if r.nextAggregates == nil {
		r.nextAggregates = make(map[string]any, len(r.aggregators))
	}
	for name, agg := range r.aggregators {
		next := r.nextAggregates[name]
		if next == nil {
			// No aggregation in this superstep - preserve previous value
			next = r.aggregates[name]
			if next == nil {
				next = agg.Zero()
			}
		}
		r.aggregates[name] = next
		r.nextAggregates[name] = nil // Reset for next superstep
	}
}

// checkQuotas checks all resource quotas and returns an error if any are exceeded.
func (r *Runtime[S, M]) checkQuotas(ctx context.Context) error {
	if r.quotaManager == nil {
		return nil
	}
	if err := r.quotaManager.CheckMemory(ctx); err != nil {
		return fmt.Errorf("memory quota: %w", err)
	}
	if err := r.quotaManager.CheckTime(ctx); err != nil {
		return fmt.Errorf("time quota: %w", err)
	}
	return nil
}

// Run yields events until the graph is idle or a terminal error occurs.
// Only one iterator can execute on a runtime at a time. Breaking iteration
// cancels the active run and waits for cooperative workers to return.
func (r *Runtime[S, M]) Run(parent context.Context) iter.Seq2[Event[M], error] {
	return func(yield func(Event[M], error) bool) {
		if !r.running.CompareAndSwap(false, true) {
			yield(Event[M]{}, errors.New("pregel: runtime already running"))
			return
		}
		defer r.running.Store(false)
		ctx, cancel := context.WithCancel(parent)
		stream := newSafeEventChan[M](DefaultEventChanBufferSize)
		r.eventChanMu.Lock()
		r.eventChan = stream
		r.eventChanMu.Unlock()
		done := make(chan struct{})
		var terminal error
		go func() {
			terminal = safego.Run(func() error { return r.execute(ctx) })
			stream.Close()
			close(done)
		}()
		defer func() {
			cancel()
			for range stream.Chan() {
			}
			<-done
			r.eventChanMu.Lock()
			r.eventChan = nil
			r.eventChanMu.Unlock()
		}()
		for item := range stream.Chan() {
			if !yield(item.event, item.err) {
				return
			}
		}
		<-done
		if err := terminal; err != nil {
			evt := Event[M]{Superstep: r.CurrentSuperstep()}
			var panicErr *vertexPanic
			if errors.As(err, &panicErr) {
				evt.Diagnostics = panicErr.stack
				evt.Vertex = panicErr.name
			}
			yield(evt, err)
		}
	}
}

type vertexPanic struct {
	err   error
	stack []byte
	name  string
}

func (p *vertexPanic) Error() string { return p.err.Error() }
func (p *vertexPanic) Unwrap() error { return p.err }

type executionState struct {
	frontier       map[string]struct{}
	messageCounts  map[string]int
	superstep      int64
	iterationCount int64
}

// checkExecutionPreconditions validates context, quotas, and iteration limits.
// Returns an error if any precondition fails.
func (r *Runtime[S, M]) checkExecutionPreconditions(ctx context.Context, state *executionState, logger logging.Logger) error {
	if err := ctx.Err(); err != nil {
		logger.Warn("pregel runtime canceled", "superstep", state.superstep, "failure", diagnostic.Class(err))
		return err
	}

	if err := r.checkQuotas(ctx); err != nil {
		logger.Error("quota exceeded", "superstep", state.superstep, "failure", diagnostic.Class(err))
		return err
	}

	if r.opts.MaxIterations > 0 && state.iterationCount >= int64(r.opts.MaxIterations) {
		logger.Warn("max iterations exceeded",
			"max_iterations", r.opts.MaxIterations,
			"superstep", state.superstep)
		return ErrMaxIterationsExceeded
	}

	return nil
}

// executeSuperstepIteration runs a single superstep and updates execution state.
// Returns the next frontier or an error if the superstep fails.
func (r *Runtime[S, M]) executeSuperstepIteration(ctx context.Context, state *executionState, logger logging.Logger) error {
	if state.superstep == math.MaxInt64 {
		return ErrSuperstepExhausted
	}
	state.iterationCount++
	nextSuperstep := state.superstep + 1
	r.supersteps.Store(nextSuperstep)

	// Update state.superstep immediately so error handling uses correct value
	state.superstep = nextSuperstep

	// Observability: Record superstep start
	mp := metrics.FromContext(ctx)
	superstepCounter := mp.Counter("superstep.executions")
	superstepCounter.Add(ctx, 1)

	logger.Info("starting superstep",
		"superstep", nextSuperstep,
		"frontier_size", len(state.frontier),
		"total_messages", r.messages.Load())

	// Execute the superstep
	if err := r.runSuperstep(ctx, state.frontier, state.messageCounts, nextSuperstep); err != nil {
		return fmt.Errorf("superstep execution failed: %w", err)
	}

	// Call superstep completion callback (useful for checkpointing and applying updates)
	if r.opts.OnSuperstepComplete != nil {
		if err := r.opts.OnSuperstepComplete(ctx, state.superstep); err != nil {
			return fmt.Errorf("superstep completion callback failed: %w", err)
		}
	}

	// Get next frontier
	state.frontier, state.messageCounts = r.takeFrontier()
	logger.Debug("superstep completed",
		"superstep", state.superstep,
		"next_frontier_size", len(state.frontier))

	return nil
}

// execute runs the BSP computation loop until quiescence or error.
func (r *Runtime[S, M]) execute(ctx context.Context) error {
	logger := logging.FromContext(ctx)

	if err := ctx.Err(); err != nil {
		return err
	}
	if r.supersteps.Load() == math.MaxInt64 {
		return ErrSuperstepExhausted
	}
	// Initialize execution state
	initialFrontier, initialCounts := r.initialFrontier()
	state := &executionState{
		frontier:       initialFrontier,
		messageCounts:  initialCounts,
		superstep:      r.supersteps.Load(),
		iterationCount: 0,
	}

	// Start quota manager if configured
	if r.quotaManager != nil {
		r.quotaManager.Start()
	}

	logger.Info("pregel runtime starting",
		"initial_frontier_size", len(state.frontier),
		"initial_superstep", state.superstep,
		"max_workers", r.opts.MaxWorkers,
		"max_iterations", r.opts.MaxIterations)

	// Main execution loop
	for len(state.frontier) > 0 {
		// Check preconditions before each superstep
		if err := r.checkExecutionPreconditions(ctx, state, logger); err != nil {
			return err
		}

		// Execute one superstep iteration
		if err := r.executeSuperstepIteration(ctx, state, logger); err != nil {
			return err
		}
	}

	logger.Info("pregel runtime completed",
		"total_supersteps", state.superstep,
		"total_vertices", r.vertices.Load(),
		"total_messages", r.messages.Load())
	return nil
}

func (r *Runtime[S, M]) initialFrontier() (map[string]struct{}, map[string]int) {
	f, c := r.takeFrontier()
	for _, name := range r.graph.RootVertices() {
		f[name] = struct{}{}
	}
	return f, c
}
func (r *Runtime[S, M]) takeFrontier() (map[string]struct{}, map[string]int) {
	r.pendingMu.Lock()
	counts := r.pending
	r.pending = nil
	r.pendingMu.Unlock()
	f := make(map[string]struct{}, len(counts))
	for name := range counts {
		f[name] = struct{}{}
	}
	return f, counts
}

func (r *Runtime[S, M]) runSuperstep(ctx context.Context, frontier map[string]struct{}, counts map[string]int, superstep int64) error {
	if len(frontier) == 0 {
		return nil
	}

	// Schedule frontier nodes using configured scheduler
	frontierNodes, err := r.scheduleFrontierNodes(ctx, frontier, counts, superstep)
	if err != nil {
		return fmt.Errorf("scheduling failed: %w", err)
	}

	// Setup observability context
	ctx, cleanup := r.setupSuperstepObservability(ctx, superstep, frontierNodes)
	defer cleanup()

	// Execute superstep start callback
	if err := r.executeSuperstepStartCallback(ctx, superstep, frontierNodes); err != nil {
		return err
	}

	// Execute vertices in parallel
	if err := r.executeSuperstepVertices(ctx, frontierNodes, superstep); err != nil {
		return err
	}

	// Finalize aggregators after all vertices complete
	r.finalizeAggregators()

	return ctx.Err()
}

// scheduleFrontierNodes uses the configured scheduler to determine vertex execution order.
// Returns an ordered slice of vertex names to execute in the current superstep.
func (r *Runtime[S, M]) scheduleFrontierNodes(ctx context.Context, frontier map[string]struct{}, counts map[string]int, superstep int64) ([]string, error) {
	if counts == nil {
		counts = make(map[string]int)
	}
	// Create scheduler info with topology provider
	info := SchedulerInfo{
		Frontier:      frontier,
		Superstep:     superstep,
		Graph:         r.graph, // Runtime.graph already implements TopologyProvider
		MessageCounts: counts,
	}

	// Ask scheduler for execution order
	batch, err := r.scheduler.NextBatch(ctx, info)
	if err != nil {
		return nil, fmt.Errorf("scheduler failed: %w", err)
	}

	if len(batch) != len(frontier) {
		return nil, fmt.Errorf("scheduler returned %d of %d active vertices", len(batch), len(frontier))
	}
	seen := make(map[string]bool, len(batch))
	for _, name := range batch {
		if _, ok := frontier[name]; !ok || seen[name] {
			return nil, fmt.Errorf("invalid scheduler entry %q", name)
		}
		seen[name] = true
	}
	return batch, nil
}

// setupSuperstepObservability initializes tracing, metrics, and logging for a superstep.
// Returns the instrumented context and a cleanup function to be called with defer.
func (r *Runtime[S, M]) setupSuperstepObservability(ctx context.Context, superstep int64, frontierNodes []string) (context.Context, func()) {
	// Observability: Create superstep-level span
	tp := trace.FromContext(ctx)
	tracer := tp.Tracer("agentmesh.pregel")

	ctx, superstepSpan := tracer.Start(ctx, "superstep.execute",
		trace.Attr{Key: "superstep", Value: superstep},
		trace.Attr{Key: "frontier.size", Value: len(frontierNodes)},
		trace.Attr{Key: "frontier.nodes", Value: strings.Join(frontierNodes, ",")})

	// Observability: Record superstep metrics
	mp := metrics.FromContext(ctx)
	superstepStart := time.Now()
	activeVerticesGauge := mp.Counter("superstep.active_vertices")
	activeVerticesGauge.Add(ctx, float64(len(frontierNodes)))

	// Diagnostic logging for frontier state
	logger := logging.FromContext(ctx)
	logger.Debug("Superstep starting",
		"superstep", superstep,
		"frontier_size", len(frontierNodes),
		"frontier_nodes", frontierNodes)

	cleanup := func() {
		duration := time.Since(superstepStart)
		superstepDuration := mp.Histogram("superstep.duration_ms")
		superstepDuration.Record(ctx, float64(duration.Milliseconds()))
		superstepSpan.End(nil)
	}

	return ctx, cleanup
}

// executeSuperstepStartCallback invokes the optional OnSuperstepStart callback if configured.
func (r *Runtime[S, M]) executeSuperstepStartCallback(ctx context.Context, superstep int64, frontierNodes []string) error {
	if r.opts.OnSuperstepStart == nil {
		return nil
	}

	frontierInfo := FrontierInfo{
		Size:  len(frontierNodes),
		Nodes: frontierNodes,
	}

	if err := r.opts.OnSuperstepStart(ctx, superstep, frontierInfo); err != nil {
		return fmt.Errorf("superstep start callback failed: %w", err)
	}

	return nil
}

// executeSuperstepVertices orchestrates parallel execution of all vertices in the superstep.
func (r *Runtime[S, M]) executeSuperstepVertices(ctx context.Context, vertexNames []string, superstep int64) error {
	// Setup execution context with cancellation
	superCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Execute vertices in parallel (draining happens inside worker loop)
	return r.executeVerticesParallel(superCtx, vertexNames, superstep, cancel)
}

// executeVerticesParallel executes all vertices in parallel using a worker pool.
// Each worker drains its mailbox and executes the vertex in parallel, eliminating
// the sequential draining bottleneck for distributed deployments.
func (r *Runtime[S, M]) executeVerticesParallel(
	ctx context.Context,
	names []string,
	superstep int64,
	cancel context.CancelFunc,
) error {
	// Calculate worker count (min of MaxWorkers and frontier size)
	workers := r.opts.MaxWorkers
	if workers <= 0 {
		workers = 1
	}
	if workers > len(names) {
		workers = len(names)
	}

	slots := make([][]Message[M], len(names))
	index := make(map[string]int, len(names))
	for i, name := range names {
		index[name] = i
	}
	workerFn := func(ctx context.Context, name string) error {
		incoming, err := r.drainMailbox(ctx, name)
		if err != nil {
			return fmt.Errorf("drain mailbox for %s: %w", name, err)
		}
		return r.executeVertex(ctx, name, incoming, superstep, &slots[index[name]])
	}
	// Avoid a pool for serial work. Keep quota accounting on the pooled path.
	if workers == 1 && r.quotaManager == nil {
		for _, name := range names {
			if err := workerFn(ctx, name); err != nil {
				return err
			}
		}
		return r.publish(ctx, slots)
	}
	// Create and start worker pool
	pool, err := NewWorkerPool(ctx, WorkerPoolConfig{
		WorkerCount:  workers,
		QuotaManager: r.quotaManager,
		Cancel:       cancel,
	}, workerFn)
	if err != nil {
		return fmt.Errorf("failed to create worker pool: %w", err)
	}

	// Submit all tasks
	pool.SubmitAll(ctx, names)

	// Submitted tasks have already been received by a worker.
	pool.stop()
	if err := pool.Wait(); err != nil {
		return err
	}
	return r.publish(ctx, slots)
}

func (r *Runtime[S, M]) executeVertex(ctx context.Context, name string, incoming []Message[M], superstep int64, out *[]Message[M]) (err error) {
	// Track execution timing for scheduler feedback
	startTime := time.Now()
	var messagesSent int

	// Notify scheduler on completion (success or failure)
	defer func() {
		duration := time.Since(startTime)
		r.scheduler.RecordCompletion(ctx, name, CompletionInfo{
			Duration:     duration.Nanoseconds(),
			MessagesSent: messagesSent,
			Error:        err,
		})
	}()

	vertex, err := r.validateVertex(name, superstep)
	if err != nil {
		return err
	}

	// Apply per-vertex timeout if configured
	vertexCtx, cancel := r.createVertexContext(ctx)
	if cancel != nil {
		defer cancel()
	}

	r.vertices.Add(1)

	// Prepare vertex execution context
	sent, vertexContext := r.prepareVertexExecution()

	// Execute with panic recovery
	defer func() {
		if rec := recover(); rec != nil {
			err = r.handleVertexPanic(rec, name, superstep)
		}
	}()

	// Run vertex and handle results
	r.emitEvent(Event[M]{Vertex: name, Superstep: superstep, Output: "__vertex_start__"}, nil)

	if err := r.runVertex(vertexCtx, vertex, vertexContext, incoming, name, superstep); err != nil {
		return err
	}

	// Track message count for scheduler
	messagesSent = len(*sent)

	if err := vertexCtx.Err(); err != nil {
		return err
	}
	*out = *sent
	r.emitEvent(Event[M]{Vertex: name, Superstep: superstep}, nil)
	return nil
}

// validateVertex checks if the vertex exists in the graph.
func (r *Runtime[S, M]) validateVertex(name string, superstep int64) (Vertex[S, M], error) {
	vertex := r.graph.VertexByName(name)
	if vertex == nil {
		err := fmt.Errorf("superstep %d: vertex %q: %w", superstep, name, ErrUnknownVertex)

		return nil, err
	}
	return vertex, nil
}

// createVertexContext creates a context with timeout if configured.
func (r *Runtime[S, M]) createVertexContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if r.opts.VertexTimeout > 0 {
		return context.WithTimeout(ctx, r.opts.VertexTimeout)
	}
	return ctx, nil
}

// prepareVertexExecution prepares the message buffer and vertex context for execution.
func (r *Runtime[S, M]) prepareVertexExecution() (*[]Message[M], VertexContext[S, M]) {
	var sent []Message[M]
	send := func(msg Message[M]) {
		sent = append(sent, msg)
	}

	state := r.graph.State()
	aggregates := r.snapshotAggregates()
	var aggregateFn func(string, any) error
	if len(r.aggregators) > 0 {
		aggregateFn = r.recordAggregation
	}

	vertexContext := VertexContext[S, M]{
		State:      state,
		Send:       send,
		Aggregate:  aggregateFn,
		Aggregates: aggregates,
	}

	return &sent, vertexContext
}

// handleVertexPanic handles panics during vertex execution.
func (r *Runtime[S, M]) handleVertexPanic(rec any, name string, superstep int64) error {
	stack := debug.Stack()
	err := fmt.Errorf("superstep %d: vertex %q: %w: %v", superstep, name, ErrVertexPanicked, rec)
	return &vertexPanic{err: err, stack: stack, name: name}
}

// runVertex executes the vertex function and handles errors.
func (r *Runtime[S, M]) runVertex(
	ctx context.Context,
	vertex Vertex[S, M],
	vertexContext VertexContext[S, M],
	incoming []Message[M],
	name string,
	superstep int64,
) error {
	runErr := vertex.Run(ctx, vertexContext, incoming)
	if runErr != nil {
		err := fmt.Errorf("superstep %d: vertex %q failed: %w", superstep, name, runErr)

		return err
	}
	return nil
}

// publish is the message barrier. The next generation cannot be drained
// while an earlier sibling is still executing.
func (r *Runtime[S, M]) publish(ctx context.Context, slots [][]Message[M]) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var batch []Message[M]
	for _, slot := range slots {
		if len(batch) == 0 {
			batch = slot
		} else {
			batch = append(batch, slot...)
		}
	}
	if len(batch) == 0 {
		return nil
	}
	if err := r.recordDeliveries(ctx, batch); err != nil {
		return err
	}
	r.messages.Add(int64(len(batch)))
	return nil
}

func (r *Runtime[S, M]) recordDeliveries(ctx context.Context, msgs []Message[M]) error {
	counts := make(map[string]int)
	for _, msg := range msgs {
		if msg.To != "" {
			counts[msg.To]++
		}
	}
	if bus, ok := r.messageBus.(*InMemoryMessageBus[M]); ok {
		if err := bus.deliverBatch(ctx, msgs, counts); err != nil {
			return err
		}
	} else if err := r.messageBus.Send(ctx, msgs); err != nil {
		return fmt.Errorf("failed to deliver messages: %w", err)
	}
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	if r.pending == nil {
		r.pending = counts
	} else {
		for k, n := range counts {
			r.pending[k] += n
		}
	}
	return nil
}

func (r *Runtime[S, M]) drainMailbox(ctx context.Context, node string) ([]Message[M], error) {
	msgs, err := r.messageBus.Receive(ctx, node)
	if err != nil {
		err = fmt.Errorf("message bus receive failed for node %s: %w", node, err)

		return nil, fmt.Errorf("drain mailbox for %s: %w", node, err)
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	return msgs, nil
}

// emitEvent safely sends an event to the channel (if Run is active).
// Can be called concurrently from multiple worker goroutines.
// Returns true if the event was sent successfully, false if the channel is closed
// or the send timed out. Failed sends are not errors - they occur during normal
// shutdown or when the consumer is slow.
func (r *Runtime[S, M]) emitEvent(event Event[M], err error) bool {
	r.eventChanMu.RLock()
	defer r.eventChanMu.RUnlock()

	if r.eventChan == nil {
		return false
	}
	return r.eventChan.Send(event, err)
}
