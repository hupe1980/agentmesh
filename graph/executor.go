package graph

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/internal/diagnostic"
	"github.com/hupe1980/agentmesh/internal/safego"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/pregel"
)

var errNodeAborted = errors.New("node aborted")

// checkpointRestoreResult contains restored state and pending writes from checkpoint.
type checkpointRestoreResult struct {
	saved         *checkpoint.Checkpoint
	State         map[string]any
	stateOwned    bool
	PendingWrites []checkpoint.PendingWrite // Only set if Committed=false
	ManagedValues []checkpoint.ManagedValueDescriptor
}

func (r *checkpointRestoreResult) useCheckpoint(cp *checkpoint.Checkpoint) {
	if cp == nil {
		return
	}

	r.saved = cp
	if cp.State != nil {
		r.State = cp.State
		r.stateOwned = false
	} else {
		r.State = nil
		r.stateOwned = true
	}

	if !cp.Committed && len(cp.PendingWrites) > 0 {
		r.PendingWrites = clonePendingWrites(cp.PendingWrites)
	} else {
		r.PendingWrites = nil
	}

	if len(cp.ManagedValues) > 0 {
		r.ManagedValues = cloneManagedValueDescriptors(cp.ManagedValues)
	} else {
		r.ManagedValues = nil
	}
}

func (r *checkpointRestoreResult) ensureStateOwned() {
	if r.State == nil {
		r.State = make(map[string]any)
		r.stateOwned = true
		return
	}
	if r.stateOwned {
		return
	}
	cloned := maps.Clone(r.State)
	r.State = cloned
	r.stateOwned = true
}

// reduceValue merges a new value into the existing state using the provided reducer.
// This is the unified approach - the reducer determines merge semantics (replace, append, sum, etc.)
func (r *checkpointRestoreResult) reduceValue(key string, value any, reducer ReducerFunc) {
	if key == "" || value == nil {
		return
	}

	r.ensureStateOwned()

	current, exists := r.State[key]
	if !exists || current == nil {
		r.State[key] = value
		return
	}

	// Use the reducer to merge values
	r.State[key] = reducer.ReduceFn(current, value)
}

// A configured store is authoritative. Explicit snapshots are supported
// only on graphs without a store, as checked by validateStart.
func restoreCheckpoint(ctx context.Context, cfg CheckpointConfig, run *runConfig) (*checkpointRestoreResult, error) {
	cp := run.checkpoint
	if run.resuming && cfg.Checkpointer != nil {
		saved, err := cfg.Checkpointer.Load(ctx, run.runID)
		if err != nil {
			event.Publish(ctx, event.Event{Type: event.EventCheckpointError, Data: map[string]any{eventOperation: "load"}})
			return nil, fmt.Errorf("load checkpoint: %w", err)
		}
		cp = saved
		if cp != nil {
			event.Publish(ctx, event.Event{Type: event.EventCheckpointLoad, Superstep: int(cp.Superstep)})
		}
	}
	result := &checkpointRestoreResult{}
	result.useCheckpoint(cp)
	return result, nil
}

func clonePendingWrites(writes []checkpoint.PendingWrite) []checkpoint.PendingWrite {
	if len(writes) == 0 {
		return nil
	}

	cloned := make([]checkpoint.PendingWrite, len(writes))
	copy(cloned, writes)
	return cloned
}

func cloneManagedValueDescriptors(desc []checkpoint.ManagedValueDescriptor) []checkpoint.ManagedValueDescriptor {
	if len(desc) == 0 {
		return nil
	}
	cloned := make([]checkpoint.ManagedValueDescriptor, len(desc))
	copy(cloned, desc)
	return cloned
}

func listManagedValueNames(desc []checkpoint.ManagedValueDescriptor, requiredOnly bool) []string {
	if len(desc) == 0 {
		return nil
	}
	names := make([]string, 0, len(desc))
	for _, d := range desc {
		if requiredOnly && !d.Required {
			continue
		}
		names = append(names, d.Name)
	}
	sort.Strings(names)
	return names
}

// applyInputToRestore applies input messages to the restored state.
func applyInputToRestore(
	cfg *ExecutorConfig,
	input []message.Message,
	restoreResult *checkpointRestoreResult,
) {
	keyName := MessagesKeyName
	// Only apply if the key has a registered reducer
	if reducer, ok := cfg.Execution.KeyRegistry[keyName]; ok {
		restoreResult.reduceValue(keyName, input, reducer)
	}
}

// PregelExecutor executes graphs using the Pregel BSP runtime.
type PregelExecutor struct {
	maxWorkers int
	maxSteps   int
	backend    DistributedBackend
}

// NewPregelExecutor creates a new Pregel executor with default settings.
// Uses DefaultMaxWorkers (4) and DefaultMaxSteps (100).
func NewPregelExecutor() *PregelExecutor {
	return &PregelExecutor{
		maxWorkers: DefaultMaxWorkers,
		maxSteps:   DefaultMaxSteps,
	}
}

// WithMaxWorkers sets the maximum number of parallel workers.
func (e *PregelExecutor) WithMaxWorkers(n int) *PregelExecutor {
	if n > 0 {
		e.maxWorkers = n
	}
	return e
}

// WithMaxSteps caps supersteps per turn across all pauses and resumes.
func (e *PregelExecutor) WithMaxSteps(maxSteps int) *PregelExecutor {
	if maxSteps > 0 {
		e.maxSteps = maxSteps
	}
	return e
}

// WithBackend sets a custom distributed backend for multi-node execution.
// The backend abstracts the underlying message-passing mechanism, allowing
// the graph to run across multiple machines without exposing Pregel concepts.
//
// Use NewPregelBackend() to adapt existing Pregel MessageBus implementations.
func (e *PregelExecutor) WithBackend(backend DistributedBackend) *PregelExecutor {
	e.backend = backend
	return e
}

// resultItem is a container for yielded outputs.
type resultItem struct {
	output message.Message
	err    error
}

const (
	// DefaultMaxWorkers is the default number of parallel workers for executing
	// graph nodes in the Pregel runtime. This controls concurrency of node execution
	// within each superstep.
	//
	// Why 4? Matches typical CPU core count for development machines. Production
	// deployments should tune this based on workload characteristics:
	//   - CPU-bound tasks: set to runtime.NumCPU()
	//   - I/O-bound tasks (API calls): can be 10-100x higher
	//   - Memory-constrained: reduce based on per-node memory footprint
	DefaultMaxWorkers = 4

	// DefaultMaxSteps is the default maximum number of supersteps before the
	// graph execution terminates. This prevents infinite loops in cyclic graphs
	// or runaway agent behavior.
	//
	// Why 100? Sufficient for most agent workflows:
	//   - Simple ReAct agents: 5-20 steps typical
	//   - Complex multi-agent: 20-50 steps typical
	//   - Research/exploration: may need 100+ (use WithMaxSteps to override)
	// If exceeded, execution stops with ErrMaxIterationsExceeded.
	DefaultMaxSteps = 100

	// DefaultCheckpointInterval is the default interval for saving checkpoints
	// during graph execution. Value of 1 means checkpoint after every superstep.
	//
	// Why 1? Ensures maximum recoverability at the cost of checkpoint overhead.
	// For long-running graphs with expensive checkpointing, increase via
	// graph.WithCheckpointInterval() to reduce I/O overhead.
	DefaultCheckpointInterval = 1

	// DefaultResultChanSize buffers outputs to prevent backpressure when the yield
	// consumer is slower than the producer. This provides smoother execution flow
	// without blocking nodes. Typical agents produce <10 results/superstep.
	//
	// Why 100? Sized for ~10 supersteps worth of buffering (10 results/step * 10 steps).
	// Large enough to prevent blocking during brief consumer slowdowns, small enough
	// to avoid excessive memory usage (~8KB for typical output types).
	DefaultResultChanSize = 100
)

// buildRuntimeOptions constructs the Pregel runtime options with event callbacks.
func buildRuntimeOptions(
	e *PregelExecutor,
	runCfg *runConfig,
	adapter *pregelGraphAdapter,
) []pregel.RuntimeOption[*ExecutorConfig, Updates] {
	maxWorkers := e.maxWorkers
	if runCfg.maxConcurrency > 0 {
		maxWorkers = runCfg.maxConcurrency
	}

	maxSteps := runCfg.remaining(runCfg.initialStep)

	opts := []pregel.RuntimeOption[*ExecutorConfig, Updates]{
		pregel.WithMaxWorkers[*ExecutorConfig, Updates](maxWorkers),
		pregel.WithInitialSuperstep[*ExecutorConfig, Updates](runCfg.initialStep),
		pregel.WithMaxIterations[*ExecutorConfig, Updates](maxSteps),
		pregel.WithOnSuperstepStart[*ExecutorConfig, Updates](
			func(ctx context.Context, superstep int64, frontier pregel.FrontierInfo) error {
				// Track current superstep for interrupt checkpoints
				if err := adapter.begin(ctx, superstep, frontier.Nodes); err != nil {
					return err
				}
				event.Publish(ctx, event.Event{
					Type:      event.EventSuperstepStart,
					Superstep: int(superstep),
					Timestamp: time.Now(),
					Data: map[string]any{
						"frontier_size":  frontier.Size,
						"frontier_nodes": frontier.Nodes,
					},
				})
				return nil
			},
		),
		pregel.WithOnSuperstepComplete[*ExecutorConfig, Updates](
			func(ctx context.Context, superstep int64) error {
				if err := adapter.commit(ctx, superstep); err != nil {
					return err
				}
				event.Publish(ctx, event.Event{
					Type:      event.EventSuperstepComplete,
					Superstep: int(superstep),
					Timestamp: time.Now(),
					Data:      map[string]any{},
				})
				return nil
			},
		),
	}

	// Convert graph-layer backend to Pregel MessageBus internally
	if e.backend != nil {
		bus := &backendToMessageBusAdapter{backend: e.backend}
		opts = append(opts, pregel.WithMessageBus[*ExecutorConfig](bus))
	}

	return opts
}

// A review is a control transition. The interrupt was already published
// after its checkpoint was saved.
func publishCompletionEvent(ctx context.Context, err error) {
	switch {
	case err == nil:
		event.Publish(ctx, event.Event{Type: event.EventGraphComplete})
	case !errors.As(err, new(*InterruptError)) && !errors.As(err, new(*WaitError)):
		event.Publish(ctx, event.Event{Type: event.EventGraphError, Error: "graph execution failed"})
	}
}

// initializeBSPState creates and configures the BSP state manager from restore result.
// Handles managed values rehydration, state validation, pending writes recovery,
// and state updates from Continue (applied via reducers for proper merging).
func initializeBSPState(
	ctx context.Context,
	restoreResult *checkpointRestoreResult,
	runCfg *runConfig,
	keyRegistry KeyRegistry,
) (*BSPState, error) {
	// Security: Validate checkpoint state contains only declared keys
	// This prevents state injection attacks via corrupted/malicious checkpoints
	validatedState, err := validateCheckpointState(restoreResult.State, keyRegistry)
	if err != nil {
		return nil, fmt.Errorf("invalid checkpoint state: %w", err)
	}

	// Create BSP-compliant state manager with reducer registry
	bspState := NewBSPState(validatedState, keyRegistry)

	// Two-phase commit recovery: apply pending writes from uncommitted checkpoint
	// Also validate pending writes against key registry
	if len(restoreResult.PendingWrites) > 0 {
		validatedWrites, err := validatePendingWrites(restoreResult.PendingWrites, keyRegistry)
		if err != nil {
			return nil, fmt.Errorf("invalid checkpoint pending writes: %w", err)
		}
		bspState.ApplyPendingWrites(validatedWrites)
	}

	// Apply input and continuation updates using reducers for proper merging
	// This enables human-in-the-loop workflows where new input is merged with checkpoint state
	if len(runCfg.stateUpdates) > 0 {
		if err := validateUpdates(keyRegistry, runCfg.stateUpdates); err != nil {
			return nil, err
		}
		bspState.Write("__resume__", Updates(runCfg.stateUpdates))
		bspState.CommitBarrier() // Make updates visible immediately
	}

	// Do not initialize external resources for invalid or cancelled resumes.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := rehydrateManagedValues(ctx, restoreResult.ManagedValues, runCfg); err != nil {
		return nil, err
	}
	if runCfg.managedValues != nil {
		bspState.setManagedValues(runCfg.managedValues)
	}
	return bspState, nil
}

// CheckpointStateError indicates that a checkpoint contains invalid state.
type CheckpointStateError struct {
	UnknownKeys []string // Keys in checkpoint that are not registered in the graph
}

func (e *CheckpointStateError) Error() string {
	return fmt.Sprintf("checkpoint contains unknown state keys: %v", e.UnknownKeys)
}

// validateCheckpointState validates that all keys in the checkpoint state are
// registered in the KeyRegistry. Returns an error if unknown keys are found.
// This prevents state injection attacks via corrupted/malicious checkpoints.
func validateCheckpointState(state map[string]any, keyRegistry KeyRegistry) (map[string]any, error) {
	if state == nil {
		return nil, nil
	}

	var unknownKeys []string
	validated := make(map[string]any, len(state))
	for key, value := range state {
		reducer, ok := keyRegistry[key]
		if !ok {
			unknownKeys = append(unknownKeys, key)
			continue
		}
		if reducer.Decode != nil {
			decoded, err := reducer.Decode(value)
			if err != nil {
				return nil, fmt.Errorf("checkpoint key %q: %w", key, err)
			}
			value = decoded
		}
		validated[key] = value
	}
	if len(unknownKeys) > 0 {
		slices.Sort(unknownKeys)
		return nil, &CheckpointStateError{UnknownKeys: unknownKeys}
	}

	if len(validated) == 0 {
		return nil, nil
	}
	return validated, nil
}

// validatePendingWrites validates that all pending writes reference keys
// registered in the KeyRegistry. Returns an error if unknown keys are found.
func validatePendingWrites(writes []checkpoint.PendingWrite, keyRegistry KeyRegistry) ([]checkpoint.PendingWrite, error) {
	if len(writes) == 0 {
		return nil, nil
	}

	var unknownKeys []string
	validated := make([]checkpoint.PendingWrite, 0, len(writes))

	for _, write := range writes {
		reducer, ok := keyRegistry[write.Channel]
		if !ok {
			unknownKeys = append(unknownKeys, write.Channel)
			continue
		}
		if reducer.Decode != nil {
			decoded, err := reducer.Decode(write.Value)
			if err != nil {
				return nil, fmt.Errorf("pending key %q: %w", write.Channel, err)
			}
			write.Value = decoded
		}
		validated = append(validated, write)
	}
	if len(unknownKeys) > 0 {
		slices.Sort(unknownKeys)
		return nil, &CheckpointStateError{UnknownKeys: unknownKeys}
	}

	return validated, nil
}

// rehydrateManagedValues validates checkpoint managed values and rehydrates them into runCfg.
func rehydrateManagedValues(ctx context.Context, managedValues []checkpoint.ManagedValueDescriptor, runCfg *runConfig) error {
	if len(managedValues) == 0 {
		return nil
	}

	if runCfg.managedValues == nil {
		required := listManagedValueNames(managedValues, true)
		if len(required) > 0 {
			return &ManagedValueError{MissingValues: required, IsRequired: false}
		}
		return nil
	}

	return runCfg.managedValues.ensureAndRehydrate(ctx, managedValues)
}

// Run owns the iterator on the caller goroutine. Only the producer writes to
// results. Returning early always cancels and joins the producer.
func (e *PregelExecutor) Run(ctx context.Context, cfg *ExecutorConfig, input []message.Message, opts ...runOption) iter.Seq2[message.Message, error] {
	return func(yield func(message.Message, error) bool) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		run := &runConfig{checkpointInterval: DefaultCheckpointInterval, runID: cfg.Checkpoint.RunID, turn: checkpoint.Turn{Limit: e.maxSteps}}
		if run.turn.Limit <= 0 {
			run.turn.Limit = DefaultMaxSteps
		}
		for _, opt := range opts {
			opt(run)
		}
		if err := run.validateStart(ctx, cfg.Checkpoint.Checkpointer); err != nil {
			yield(nil, err)
			return
		}
		ctx = event.WithAttempt(ctx, run.runID)
		restore, err := restoreCheckpoint(ctx, cfg.Checkpoint, run)
		if err != nil {
			yield(nil, err)
			return
		}
		if !run.resuming {
			applyInputToRestore(cfg, input, restore)
		}
		if err := prepareResume(run, restore.saved, cfg); err != nil {
			yield(nil, err)
			return
		}
		if cp := restore.saved; cp != nil && run.continuation == nil && cp.Committed {
			if cp.Finished {
				return
			}
			if !cp.PauseAfter && run.remaining(cp.Superstep) == 0 {
				yield(nil, pregel.ErrMaxIterationsExceeded)
				return
			}
		}
		state, err := initializeBSPState(ctx, restore, run, cfg.Execution.KeyRegistry)
		if err != nil {
			yield(nil, err)
			return
		}
		a := &pregelGraphAdapter{cfg: cfg, runCfg: run, bspState: state, nodeMiddleware: cfg.Execution.NodeMiddleware}
		a.stream(ctx, cancel, e, restore.saved, yield)
	}
}

func (a *pregelGraphAdapter) stream(ctx context.Context, cancel context.CancelFunc, e *PregelExecutor, cp *checkpoint.Checkpoint, yield func(message.Message, error) bool) {
	results := make(chan resultItem, DefaultResultChanSize)
	done := make(chan struct{})
	a.safeYield = func(m message.Message, err error) bool {
		select {
		case results <- resultItem{output: m, err: err}:
			return true
		case <-ctx.Done():
			return false
		}
	}
	go func() {
		defer close(done)
		defer close(results)
		err := safego.Run(func() error { return a.execute(ctx, e, cp) })
		if a.claimed != nil {
			publishStop(ctx, event.EventReconciliationRequired, a.claimed)
			err = errors.Join(ErrReconciliationRequired, err)
		}
		publishCompletionEvent(ctx, err)
		if err != nil {
			select {
			case results <- resultItem{err: err}:
			case <-ctx.Done():
			}
		}
	}()
	defer func() { cancel(); <-done }()
	for item := range results {
		if !yield(item.output, item.err) || item.err != nil {
			return
		}
	}
	if err := ctx.Err(); err != nil {
		yield(nil, err)
	}
}

func (run *runConfig) validateStart(ctx context.Context, store checkpoint.Checkpointer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if run.optionErr != nil || store == nil {
		return run.optionErr
	}
	if err := checkpoint.ValidateRunID(run.runID); err != nil {
		return err
	}
	if run.checkpoint != nil {
		return errors.New("graph: WithCheckpoint requires a graph without a configured store")
	}
	if run.resuming {
		return nil
	}
	saved, err := store.Load(ctx, run.runID)
	if err != nil {
		return fmt.Errorf("check run ID: %w", err)
	}
	if saved != nil {
		return fmt.Errorf("%w: %q", ErrRunExists, run.runID)
	}
	return nil
}

func validatePause(cp *checkpoint.Checkpoint) error {
	var pending map[string]*checkpoint.PendingApproval
	if cp.ApprovalMetadata != nil {
		pending = cp.ApprovalMetadata.PendingApprovals
	}
	if len(cp.PausedNodes) == 0 {
		if cp.PauseID != "" || cp.PauseAfter || len(pending) > 0 {
			return errors.New("graph: orphaned checkpoint pause")
		}
		return nil
	}
	if cp.PauseID == "" || !cp.Committed || len(cp.PendingWrites) > 0 || len(pending) != len(cp.PausedNodes) {
		return errors.New("graph: inconsistent checkpoint pause")
	}
	return validatePendingNodes(cp, pending)
}

func validatePendingNodes(cp *checkpoint.Checkpoint, pending map[string]*checkpoint.PendingApproval) error {
	for _, name := range cp.PausedNodes {
		if pending[name] == nil || pending[name].NodeName != name || (!cp.PauseAfter && !slices.Contains(cp.NextNodes, name)) {
			return fmt.Errorf("graph: invalid paused node %q", name)
		}
	}
	return nil
}

func prepareResume(run *runConfig, cp *checkpoint.Checkpoint, cfg *ExecutorConfig) error {
	if !run.resuming {
		return nil
	}
	if err := validateHead(cp, run.runID, cfg); err != nil {
		return err
	}
	run.initialStep = cp.Superstep
	if run.pauseID != "" && run.pauseID != cp.PauseID {
		return ErrStaleApproval
	}
	if err := run.validateAnswers(cp, cfg); err != nil {
		return err
	}
	if cp.Stop != nil {
		return stoppedError(cp.Stop.Kind)
	}
	if err := validateDecisions(run.approvals, cp); err != nil {
		return err
	}
	if cp.Committed {
		if err := cfg.Checkpoint.wait(cp.WaitUntil); err != nil {
			return err
		}
	}
	run.restoreTurn(cp)
	run.roots = cp.NextNodes
	return nil
}

func validateDecisions(approvals map[string]*ApprovalResponse, cp *checkpoint.Checkpoint) error {
	for name, decision := range approvals {
		if !slices.Contains(cp.PausedNodes, name) || decision == nil {
			return fmt.Errorf("invalid approval for %q", name)
		}
		if decision.Decision != ApprovalApproved {
			return fmt.Errorf("unknown decision for %q", name)
		}
	}
	for _, name := range cp.PausedNodes {
		if approvals[name] == nil {
			return &InterruptError{PauseID: cp.PauseID, NodeName: name, Before: !cp.PauseAfter, Pending: slices.Clone(cp.PausedNodes)}
		}
	}
	return nil
}

func (a *pregelGraphAdapter) execute(ctx context.Context, e *PregelExecutor, cp *checkpoint.Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	run := a.runCfg
	if cp != nil {
		if err := a.continueSnapshot(ctx, cp); err != nil {
			return err
		}
		if len(cp.NextNodes) == 0 && run.continuation == nil {
			return nil
		}
		// A prepared step or an after-review can settle at the limit.
		// Never pass zero to Pregel, where it means unlimited execution.
		if run.remaining(cp.Superstep) == 0 {
			return pregel.ErrMaxIterationsExceeded
		}
	}
	if cp == nil || run.continuation != nil {
		event.Publish(ctx, event.Event{Type: event.EventGraphStart, Superstep: int(run.initialStep), Data: map[string]any{"continuation": run.continuation != nil}})
	}
	rt, err := pregel.NewRuntime(a, buildRuntimeOptions(e, run, a)...)
	if err != nil {
		return err
	}
	for _, err := range rt.Run(ctx) {
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (a *pregelGraphAdapter) recordApprovals(cp *checkpoint.Checkpoint) {
	if cp.ApprovalMetadata != nil {
		a.lastHistory = cp.ApprovalMetadata.ApprovalHistory
		a.historyStep = cp.Superstep
	}
	for _, name := range cp.PausedNodes {
		response := a.runCfg.approvals[name]
		// An answer changes the reviewed state. Never reuse an effect approval from the same submission.
		if len(a.runCfg.answers) > 0 && a.runCfg.answers[name] == "" {
			continue
		}
		ts := response.Timestamp
		if ts.IsZero() {
			ts = time.Now().UTC()
		}
		a.history = append(a.history, checkpoint.ApprovalRecord{PauseID: cp.PauseID, NodeName: name, Decision: string(response.Decision), Timestamp: ts, Annotations: maps.Clone(response.Annotations), User: response.User, Reason: response.Reason})
	}
	if cp.Committed && !cp.PauseAfter && len(cp.NextNodes) == 1 && len(cp.PausedNodes) == 1 && len(a.history) == 1 && len(a.runCfg.answers) == 0 && a.cfg.Checkpoint.Checkpointer != nil {
		a.approved = cp
	}
}

func (a *pregelGraphAdapter) continueSnapshot(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if a.runCfg.continuation == nil {
		event.Publish(ctx, event.Event{Type: event.EventResume, Superstep: int(cp.Superstep)})
	}
	a.recordApprovals(cp)
	if !cp.Committed {
		// The host can fail while obtaining a review. Re-evaluate the guard on
		// the restored post-action state without executing the completed nodes.
		a.frontier = cp.CompletedNodes
		a.waitUntil = cp.WaitUntil
		return a.finishStep(ctx, cp.Superstep, cp.NextNodes, true)
	}
	if cp.PauseAfter {
		a.runCfg.approvals = nil
		return a.save(ctx, cp.Superstep, cp.NextNodes, nil, true)
	}
	return nil
}

// pregelGraphAdapter adapts ExecutorConfig to the pregel.Graph interface.
type pregelGraphAdapter struct {
	waitUntil         time.Time
	approved, claimed *checkpoint.Checkpoint
	reasons           map[string]string
	lastHistory       []checkpoint.ApprovalRecord
	historyStep       int64
	cfg               *ExecutorConfig
	runCfg            *runConfig
	bspState          *BSPState                         // BSP-compliant state with read snapshots and write buffering
	safeYield         func(message.Message, error) bool // Thread-safe yield via channel
	nodeMiddleware    []NodeMiddleware

	frontier []string
	slots    map[string]*Command
	history  []checkpoint.ApprovalRecord
}

// RootVertices returns the starting vertices for execution.
// When resuming from an interrupt, returns the paused nodes instead of entry points.
func (a *pregelGraphAdapter) RootVertices() []string {
	if len(a.runCfg.roots) > 0 {
		return a.runCfg.roots
	}
	return a.cfg.Execution.EntryPoints
}

// Outgoing returns the target nodes for a given node.
func (a *pregelGraphAdapter) Outgoing(vertex string) []string {
	if node, ok := a.cfg.Execution.Nodes[vertex]; ok {
		return node.Targets
	}
	return nil
}

// VertexByName returns a vertex adapter for the given node.
func (a *pregelGraphAdapter) VertexByName(name string) pregel.Vertex[*ExecutorConfig, Updates] {
	return &pregelVertexAdapter{
		name:    name,
		adapter: a,
	}
}

// State returns the executor configuration.
func (a *pregelGraphAdapter) State() *ExecutorConfig {
	return a.cfg
}

func (a *pregelGraphAdapter) managedValueDescriptors() []checkpoint.ManagedValueDescriptor {
	if a.runCfg.managedValues == nil {
		return nil
	}
	return a.runCfg.managedValues.descriptors()
}

// yieldMessages yields each message from a slice of messages.
// Lock-free: uses buffered channel for thread-safe parallel node execution.
func (a *pregelGraphAdapter) yieldMessages(messages []message.Message) {
	for _, msg := range messages {
		if !a.safeYield(msg.Clone(), nil) {
			return
		}
	}
}

// yieldUpdates yields messages from updates if the messages key is present.
func (a *pregelGraphAdapter) yieldUpdates(updates Updates) {
	val, ok := updates[MessagesKeyName]
	if !ok {
		return
	}

	if msgs, ok := val.([]message.Message); ok {
		a.yieldMessages(msgs)
	}
}

type pregelVertexAdapter struct {
	name    string
	adapter *pregelGraphAdapter
}

// Name returns the vertex name.
func (v *pregelVertexAdapter) Name() string {
	return v.name
}

// Run executes the vertex computation.
func (v *pregelVertexAdapter) Run(
	ctx context.Context,
	vctx pregel.VertexContext[*ExecutorConfig, Updates],
	incoming []pregel.Message[Updates],
) error {
	node, ok := v.adapter.cfg.Execution.Nodes[v.name]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNodeNotFound, v.name)
	}

	if v.adapter.approved != nil {
		var seal func()
		ctx, seal = v.adapter.dispatchContext(ctx)
		defer seal()
	}
	// Publish node start event
	event.Publish(ctx, event.Event{
		Type:      event.EventNodeStart,
		Node:      v.name,
		Timestamp: time.Now(),
		Data:      map[string]any{},
	})

	// Track node execution timing
	nodeStart := time.Now()
	// A panic unwinds this defer before the runtime recovers it.
	nodeErr := errNodeAborted
	defer func() {
		duration := time.Since(nodeStart)
		if nodeErr != nil {
			event.Publish(ctx, event.Event{
				Type:      event.EventNodeError,
				Node:      v.name,
				Timestamp: time.Now(),
				Duration:  duration,
				Error:     diagnostic.Class(nodeErr),
				Data:      map[string]any{},
			})
		} else {
			event.Publish(ctx, event.Event{
				Type:      event.EventNodeComplete,
				Node:      v.name,
				Timestamp: time.Now(),
				Duration:  duration,
				Data:      map[string]any{},
			})
		}
	}()

	// Note: BSP semantics - all nodes in this superstep read from the same
	// snapshot (from previous superstep). Writes are buffered and only
	// become visible after the superstep barrier commits.

	roScope := withNodeName(v.adapter.bspState.ReadView(), v.name)

	// Create scope with typed streaming capability
	// Stream function yields partial values directly to output (e.g., LLM chunks, tool progress)
	streamFn := func(value message.Message) {
		if v.adapter.runCfg.committedOnly {
			return
		}
		// Publish node stream event for observability
		event.Publish(ctx, event.Event{
			Type:      event.EventNodeStream,
			Node:      v.name,
			Timestamp: time.Now(),
			Data:      map[string]any{},
		})
		// Yield directly to output stream (no state update - BSP handles state)
		v.adapter.safeYield(value, nil)
	}
	scope := newScope(roScope, streamFn)

	// Apply node middleware
	fn := node.Fn
	for i := len(v.adapter.nodeMiddleware) - 1; i >= 0; i-- {
		fn = v.adapter.nodeMiddleware[i](fn)
	}

	// Execute node
	cmd, err := fn(WithScope(ctx, scope), scope)
	if err != nil {
		nodeErr = err
		return err
	}

	// Buffer updates for commit at superstep barrier (BSP semantics)
	// Writes are not visible to other nodes until after barrier
	if cmd == nil {
		nodeErr = fmt.Errorf("node %q returned a nil command", v.name)
		return nodeErr
	}
	if err := validateUpdates(v.adapter.cfg.Execution.KeyRegistry, cmd.Updates); err != nil {
		nodeErr = err
		return err
	}
	for _, next := range cmd.Next {
		if next == END {
			continue
		}
		if _, exists := v.adapter.cfg.Execution.Nodes[next]; !exists || (len(node.Targets) > 0 && !slices.Contains(node.Targets, next)) {
			nodeErr = fmt.Errorf("%w: %q to %q", ErrInvalidTarget, v.name, next)
			return nodeErr
		}
		vctx.Send(pregel.Message[Updates]{From: v.name, To: next, Data: cmd.Updates})
	}
	// Each active vertex owns exactly one slot. Only the barrier reads it.
	*v.adapter.slots[v.name] = *cmd
	nodeErr = nil
	return nil
}

func validateUpdates(keys KeyRegistry, updates Updates) error {
	for k, v := range updates {
		r, ok := keys[k]
		if !ok || k == ApprovalsKey {
			return fmt.Errorf("unregistered or reserved state key %q", k)
		}
		if r.Accept != nil && !r.Accept(v) {
			return fmt.Errorf("invalid update for %q: got %T", k, v)
		}
	}
	return nil
}

func (a *pregelGraphAdapter) begin(ctx context.Context, step int64, names []string) error {
	a.frontier = slices.Clone(names)
	slices.Sort(a.frontier)
	a.slots = make(map[string]*Command, len(names))
	for _, name := range names {
		a.slots[name] = new(Command)
	}
	approved := a.runCfg.approvals
	pending, err := a.guards(ctx, a.cfg.Interrupt.Before, approved)
	a.runCfg.approvals = nil
	if err != nil {
		return err
	}
	if len(a.runCfg.answers) > 0 {
		for name := range approved {
			if _, ok := a.runCfg.answers[name]; ok {
				a.runCfg.answered = append(a.runCfg.answered, name)
			} else {
				pending = append(pending, name)
			}
		}
		slices.Sort(pending)
		slices.Sort(a.runCfg.answered)
	}
	if len(pending) > 0 {
		return a.pause(ctx, step-1, a.frontier, pending, false)
	}
	a.runCfg.answered = nil
	a.runCfg.answers = nil
	return nil
}

func (a *pregelGraphAdapter) guards(ctx context.Context, guards map[string]*interruptConfig, approved map[string]*ApprovalResponse) ([]string, error) {
	var pending []string
	for _, name := range a.frontier {
		cfg := guards[name]
		if cfg == nil || approved[name] != nil || slices.Contains(a.runCfg.answered, name) {
			continue
		}
		if cfg.guard != nil {
			needed, reason, err := cfg.guard(ctx, withNodeName(a.bspState.ReadView(), name))
			if err != nil {
				return nil, err
			}
			if !needed {
				continue
			}
			if a.reasons == nil {
				a.reasons = make(map[string]string)
			}
			a.reasons[name] = reason
		}
		pending = append(pending, name)
	}
	return pending, nil
}

func (a *pregelGraphAdapter) pause(ctx context.Context, step int64, next, pending []string, after bool) error {
	request := &InterruptError{PauseID: uuid.NewString(), NodeName: pending[0], Before: !after, Pending: pending}
	if err := a.save(ctx, step, next, request, true); err != nil {
		return err
	}
	phase := phaseBefore
	if after {
		phase = phaseAfter
	}
	event.Publish(ctx, event.Event{Type: event.EventInterrupt, Superstep: int(step), Data: map[string]any{"phase": phase, "pending": len(pending), "durable": a.cfg.Checkpoint.Checkpointer != nil}})
	return request
}

func (a *pregelGraphAdapter) save(ctx context.Context, step int64, next []string, request *InterruptError, committed bool) error {
	store := a.cfg.Checkpoint.Checkpointer
	if store == nil {
		return nil
	}
	cp := a.snapshot(step, next, request, committed)
	if request != nil {
		if err := reserveReview(ctx, store, cp); err != nil {
			return err
		}
	}
	if err := store.Save(ctx, cp); err != nil {
		event.Publish(ctx, event.Event{Type: event.EventCheckpointError, Superstep: int(step), Data: map[string]any{eventOperation: "save"}})
		return fmt.Errorf("save step %d: %w", step, err)
	}
	event.Publish(ctx, event.Event{Type: event.EventCheckpointSave, Superstep: int(step), Data: map[string]any{"committed": committed}})
	if committed {
		a.lastHistory, a.historyStep = nil, step
		if cp.ApprovalMetadata != nil {
			a.lastHistory = cp.ApprovalMetadata.ApprovalHistory
		}
		a.history = nil
	}
	return nil
}

func (a *pregelGraphAdapter) snapshot(step int64, next []string, request *InterruptError, committed bool) *checkpoint.Checkpoint {
	var pending []string
	if request != nil {
		pending = slices.Clone(request.Pending)
	}
	cp := &checkpoint.Checkpoint{
		WaitUntil:     a.waitUntil,
		Workflow:      a.cfg.Checkpoint.Workflow,
		Turn:          a.runCfg.turn,
		RunID:         a.runCfg.runID,
		Superstep:     step,
		Version:       uint64(max(step, 0)),
		State:         a.bspState.Snapshot(),
		Timestamp:     time.Now().UTC(),
		ManagedValues: a.managedValueDescriptors(),
		Committed:     committed,
		NextNodes:     next,
		PausedNodes:   pending,
		PauseAfter:    request != nil && !request.Before,
		Finished:      committed && len(pending) == 0 && len(next) == 0,
	}
	if request != nil {
		cp.PauseID = request.PauseID
		if request.Before {
			cp.AnsweredNodes = slices.Clone(a.runCfg.answered)
		} else {
			cp.CompletedNodes = slices.Clone(a.frontier)
		}
	}
	if !committed {
		cp.PendingWrites = a.bspState.PendingWrites()
		cp.CompletedNodes = slices.Clone(a.frontier)
	}
	history := slices.Clone(a.history)
	// A before-pause can replace the snapshot just committed at this same step.
	// Preserve decisions already attached to that record without duplicating them at later steps.
	if a.historyStep == step && len(a.lastHistory) > 0 {
		history = append(slices.Clone(a.lastHistory), history...)
	}
	if len(pending) > 0 || len(history) > 0 {
		meta := &checkpoint.ApprovalMetadata{ApprovalHistory: history, PendingApprovals: make(map[string]*checkpoint.PendingApproval)}
		for _, name := range pending {
			meta.PendingApprovals[name] = &checkpoint.PendingApproval{NodeName: name, RequestedAt: cp.Timestamp, Reason: a.reasons[name]}
		}
		cp.ApprovalMetadata = meta
	}
	return cp
}

func (a *pregelGraphAdapter) prepareStep(ctx context.Context, step int64, next []string) (bool, error) {
	claimed := a.claimed != nil
	// A review can fail independently of the completed work. Even a node
	// with no state writes can have performed a non-repeatable action.
	guarded := slices.ContainsFunc(a.frontier, func(name string) bool { return a.cfg.Interrupt.After[name] != nil })
	due := step%int64(a.runCfg.checkpointInterval) == 0 || a.runCfg.remaining(step) == 0
	mustPrepare := claimed || guarded || !a.waitUntil.IsZero()
	persist := a.cfg.Checkpoint.Checkpointer != nil && (mustPrepare || len(next) == 0 || len(a.history) > 0 || due)
	if !persist || (!mustPrepare && !a.bspState.HasPendingWrites()) {
		return persist, nil
	}
	// A local refusal leaves the claim authoritative. A successful save
	// supersedes it and an ambiguous write requires a fresh point read.
	err := a.save(ctx, step, next, nil, false)
	if localRefusal(err) {
		return false, err
	}
	a.claimed = nil
	if claimed && err != nil {
		return false, errors.Join(ErrReviewSave, err)
	}
	return err == nil, err
}

func (a *pregelGraphAdapter) commit(ctx context.Context, step int64) error {
	next := a.stageWrites()
	if err := a.schedule(next); err != nil {
		return err
	}
	a.approved = nil
	persist, err := a.prepareStep(ctx, step, next)
	if err != nil {
		return err
	}
	a.bspState.CommitBarrier()
	err = a.finishStep(ctx, step, next, persist)
	if err != nil && !errors.As(err, new(*InterruptError)) && !errors.As(err, new(*WaitError)) {
		return err
	}
	if event.BusFromContext(ctx) != nil {
		event.Publish(ctx, event.Event{Type: event.EventStateUpdate, Superstep: int(step), Timestamp: time.Now(), Data: map[string]any{"keys": a.bspState.committedKeys()}})
	}
	for _, name := range a.frontier {
		a.yieldUpdates(a.slots[name].Updates)
	}
	return err
}

// finishStep is shared by the live barrier and a recovered prepared step.
func (a *pregelGraphAdapter) finishStep(ctx context.Context, step int64, next []string, persist bool) error {
	pending, err := a.guards(ctx, a.cfg.Interrupt.After, nil)
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		return a.pause(ctx, step, next, pending, true)
	}
	if persist {
		if err := a.save(ctx, step, next, nil, true); err != nil {
			return err
		}
	}
	at := a.waitUntil
	a.waitUntil = time.Time{}
	return a.cfg.Checkpoint.wait(at)
}

func (a *pregelGraphAdapter) stageWrites() []string {
	var next []string
	for _, name := range a.frontier {
		cmd := a.slots[name]
		a.bspState.Write(name, cmd.Updates)
		for _, dest := range cmd.Next {
			if dest != END {
				next = append(next, dest)
			}
		}
	}
	slices.Sort(next)
	next = slices.Compact(next)
	return next
}
