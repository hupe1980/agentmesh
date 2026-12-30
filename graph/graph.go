// Package graph provides a simplified API for building executable workflows.
package graph

import (
	"context"
	"errors"
	"iter"
	"maps"
	"slices"
	"sync"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/message"
)

// END is the terminal node constant.
const END = "__end__"

// ApprovalsKey is reserved. Only Resume options can supply decisions.
const ApprovalsKey = "__approvals__"

// Sentinel errors for graph validation.
var (
	ErrIncompatibleCheckpoint = errors.New("graph: incompatible workflow")
	ErrInvalidAnswer          = errors.New("graph: answer requires the declared input key of a pending node")
	ErrInvalidContinuation    = errors.New("graph: continuation requires the current terminal step and new input")
	ErrStaleApproval          = errors.New("graph: approval does not match the current pause")
	ErrRunExists              = errors.New("graph: run ID already has a checkpoint")
	ErrApprovalRejected       = errors.New("graph: approval rejected")
	ErrCheckpointNotFound     = errors.New("graph: checkpoint not found")
	ErrNoEntryPoint           = errors.New("graph: no entry point defined")
	ErrNodeNotFound           = errors.New("graph: node not found")
	ErrDuplicateNode          = errors.New("graph: duplicate node name")
	ErrDuplicateKey           = errors.New("graph: duplicate key")
	ErrInvalidTarget          = errors.New("graph: invalid target node")
)

// node represents an internal node in the graph.
type node struct {
	name    string
	fn      NodeFunc
	targets []string
}

// interruptPoint represents a configured interrupt.
type interruptPoint struct {
	nodeName string
	before   bool // true = before, false = after
	config   *interruptConfig
}

// Builder is a fluent workflow builder.
// Create with New(), add nodes, then Build() to get an executable Graph.
// Input is []Message (conversation history), output is Message (response).
type Builder struct {
	duplicates  []string
	keys        []StateKey
	nodes       map[string]*node
	entryPoints []string
	interrupts  []interruptPoint

	// Configuration (set via With* methods)
	workflow       checkpoint.Workflow
	checkpointer   checkpoint.Checkpointer
	runID          string
	nodeMiddleware []NodeMiddleware // Node-level middleware (wraps each node)
	runMiddleware  []RunMiddleware  // Run-level middleware (wraps Run/Resume)
	executor       Executor
}

// Graph is an executable workflow with immutable structure.
// Created by calling Build() on a Builder.
type Graph struct {
	compile     sync.Once
	config      *ExecutorConfig
	keys        []StateKey
	nodes       map[string]*node
	entryPoints []string
	interrupts  []interruptPoint

	workflow       checkpoint.Workflow
	checkpointer   checkpoint.Checkpointer
	runID          string
	nodeMiddleware []NodeMiddleware // Node-level middleware (wraps each node)
	runMiddleware  []RunMiddleware  // Run-level middleware (wraps Run/Resume)
	executor       Executor
}

// New creates a graph builder with the given state keys.
// Keys are automatically registered.
// messagesKey is always included and used as the output key.
// Duplicate keys will cause Build() to fail.
//
// By default, messagesKey is included. Additional keys can be provided.
func New(keys ...StateKey) *Builder {
	// Ensure messagesKey is always included
	allKeys := append([]StateKey{messagesKey}, keys...)

	return &Builder{
		keys:  allKeys,
		nodes: make(map[string]*node),
	}
}

// Node adds a node to the graph.
// Targets are the possible next nodes (use END for terminal).
func (b *Builder) Node(name string, fn NodeFunc, targets ...string) *Builder {
	if _, ok := b.nodes[name]; ok {
		b.duplicates = append(b.duplicates, name)
	}
	b.nodes[name] = &node{name: name, fn: fn, targets: slices.Clone(targets)}
	return b
}

// Subgraph creates a NodeFunc that executes a compiled subgraph.
// Use with Node() to add a subgraph while maintaining the fluent builder pattern:
//
//	child, _ := graph.New(...).Build()
//
//	parent.Node("validate", graph.Subgraph(child,
//	    func(ctx context.Context, view graph.ReadOnlyScope) ([]message.Message, error) {
//	        return view.Messages(), nil
//	    },
//	    func(ctx context.Context, out message.Message) (graph.Updates, error) {
//	        return graph.Updates{graph.MessagesKeyName: []message.Message{out}}, nil
//	    },
//	    "next",
//	), "next")
//
// The InputMapper transforms parent state into subgraph input.
// The OutputMapper transforms subgraph output into parent state updates.
func Subgraph(
	sub *Graph,
	inputMapper InputMapper,
	outputMapper OutputMapper,
	next ...string,
) NodeFunc {
	next = slices.Clone(next)
	return func(ctx context.Context, scope Scope) (*Command, error) {
		// Map parent state to subgraph input (use scope as view)
		input, err := inputMapper(ctx, scopeAsView{scope})
		if err != nil {
			return Fail(err)
		}

		// Execute subgraph (collect final output)
		var lastOutput message.Message
		for output, err := range sub.Run(ctx, input) {
			if err != nil {
				return Fail(err)
			}
			lastOutput = output
		}

		// Map subgraph output to parent state updates
		updates, err := outputMapper(ctx, lastOutput)
		if err != nil {
			return Fail(err)
		}

		return &Command{Updates: updates, Next: next}, nil
	}
}

// scopeAsView adapts a Scope to the View interface for read-only operations.
type scopeAsView struct {
	scope Scope
}

func (s scopeAsView) NodeName() string {
	return s.scope.NodeName()
}

func (s scopeAsView) GetValue(name string) (any, bool) {
	return s.scope.GetValue(name)
}

func (s scopeAsView) Messages() []message.Message {
	return s.scope.Messages()
}

func (s scopeAsView) LastMessage() message.Message {
	return s.scope.LastMessage()
}

func (s scopeAsView) ManagedValues() *ManagedValueRegistry {
	return s.scope.ManagedValues()
}

func (s scopeAsView) ToMap() map[string]any {
	return s.scope.ToMap()
}

// Start sets the entry point node(s).
// Multiple entry points run in parallel.
func (b *Builder) Start(names ...string) *Builder {
	b.entryPoints = slices.Clone(names)
	return b
}

// InterruptBefore adds an interrupt before the specified node.
// When execution reaches this node, it will pause and yield an interrupt event.
func (b *Builder) InterruptBefore(nodeName string, opts ...InterruptOption) *Builder {
	cfg := &interruptConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	b.interrupts = append(b.interrupts, interruptPoint{
		nodeName: nodeName,
		before:   true,
		config:   cfg,
	})
	return b
}

// InterruptAfter adds an interrupt after the specified node.
// When execution completes this node, it will pause and yield an interrupt event.
func (b *Builder) InterruptAfter(nodeName string, opts ...InterruptOption) *Builder {
	cfg := &interruptConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	b.interrupts = append(b.interrupts, interruptPoint{
		nodeName: nodeName,
		before:   false,
		config:   cfg,
	})
	return b
}

// WithWorkflow declares the identity required for persistent graphs and
// external snapshots. Bump revision when saved state, guards or actions
// cannot be interpreted safely by the new code.
func (b *Builder) WithWorkflow(name string, revision uint64) *Builder {
	b.workflow = checkpoint.Workflow{Name: name, Revision: revision}
	return b
}

// WithCheckpointer sets the store and default run ID. Also set [Builder.WithWorkflow].
func (b *Builder) WithCheckpointer(cp checkpoint.Checkpointer, runID string) *Builder {
	b.checkpointer = cp
	b.runID = runID
	return b
}

// WithNodeMiddleware adds node-level middleware to the builder.
// Node middleware wraps each node execution and runs for every node.
// For middleware that should wrap the entire Run/Resume operation, use WithRunMiddleware.
func (b *Builder) WithNodeMiddleware(mw ...NodeMiddleware) *Builder {
	b.nodeMiddleware = append(b.nodeMiddleware, mw...)
	return b
}

// WithRunMiddleware adds run-level middleware to the builder.
// Run middleware wraps the entire Run/Resume operation, intercepting:
//   - Input before execution starts
//   - Output after execution completes
//
// This is useful for:
//   - Input validation/guardrails (check user input once at start)
//   - Output validation/guardrails (check final output once at end)
//   - Logging/observability at the run level
//   - Request/response transformation
//
// Middleware is applied in order: first added = outermost wrapper.
func (b *Builder) WithRunMiddleware(mw ...RunMiddleware) *Builder {
	b.runMiddleware = append(b.runMiddleware, mw...)
	return b
}

// WithExecutor sets a custom executor.
func (b *Builder) WithExecutor(exec Executor) *Builder {
	b.executor = exec
	return b
}

// buildConfig holds build-time configuration.
type buildConfig struct {
	validationOpts ValidationOptions
}

// BuildOption configures a Build call.
type BuildOption func(*buildConfig)

// WithValidation sets custom validation options.
func WithValidation(opts ValidationOptions) BuildOption {
	return func(c *buildConfig) {
		c.validationOpts = opts
	}
}

// WithStrictValidation enables strict validation mode.
// This includes cycle detection and disconnected node detection.
func WithStrictValidation() BuildOption {
	return func(c *buildConfig) {
		c.validationOpts = StrictValidationOptions()
	}
}

// WithoutValidation disables validation (use with caution).
// Only use this for trusted graphs or when validation overhead is unacceptable.
func WithoutValidation() BuildOption {
	return func(c *buildConfig) {
		c.validationOpts = ValidationOptions{
			Level: ValidationLevelNone,
		}
	}
}

// Build compiles and validates the builder.
// Returns an executable Graph or an error.
func (b *Builder) Build(opts ...BuildOption) (*Graph, error) {
	if err := b.validateRecovery(); err != nil {
		return nil, err
	}
	// Apply build options
	cfg := &buildConfig{
		validationOpts: DefaultValidationOptions(),
	}
	for _, opt := range opts {
		opt(cfg)
	}

	if errs := b.validateTopology(cfg.validationOpts); len(errs) > 0 {
		// Return the first validation error
		return nil, errs[0]
	}

	exec := b.executor
	if exec == nil {
		exec = NewPregelExecutor()
	}
	// Freeze executor settings just as we freeze the graph definition.
	if e, ok := exec.(*PregelExecutor); ok {
		snapshot := *e
		exec = &snapshot
	}
	return &Graph{
		keys:           slices.Clone(b.keys),
		nodes:          maps.Clone(b.nodes),
		entryPoints:    slices.Clone(b.entryPoints),
		interrupts:     slices.Clone(b.interrupts),
		workflow:       b.workflow,
		checkpointer:   b.checkpointer,
		runID:          b.runID,
		nodeMiddleware: slices.Clone(b.nodeMiddleware),
		runMiddleware:  slices.Clone(b.runMiddleware),
		executor:       exec,
	}, nil
}

// applyRunMiddleware wraps a core run function with the configured run middleware.
// Middleware is applied in reverse order so first added = outermost wrapper.
func (g *Graph) applyRunMiddleware(coreRun RunFunc) RunFunc {
	wrapped := coreRun
	for i := len(g.runMiddleware) - 1; i >= 0; i-- {
		wrapped = g.runMiddleware[i](wrapped)
	}
	return wrapped
}

// executeWithOptions runs the executor with the given input and options.
// This is the shared execution logic for both Run and Resume.
func (g *Graph) executeWithOptions(ctx context.Context, input []message.Message, runOpts []runOption) iter.Seq2[message.Message, error] {
	return func(yield func(message.Message, error) bool) {
		// The index of nodes, guards and reducers is immutable across runs.
		g.compile.Do(func() { g.config = g.buildExecutorConfig() })
		// Delegate to executor
		for output, err := range g.executor.Run(ctx, g.config, input, runOpts...) {
			if !yield(output, err) {
				return
			}
		}
	}
}

// Run executes the compiled graph with input.
// For resuming from a checkpoint without providing new input, use [Resume] instead.
func (g *Graph) Run(ctx context.Context, input []message.Message, opts ...RunOption) iter.Seq2[message.Message, error] {
	// Build the core run function
	coreRun := func(ctx context.Context, input []message.Message) iter.Seq2[message.Message, error] {
		// Convert RunOptions to internal runOptions
		runOpts := make([]runOption, len(opts))
		for i, opt := range opts {
			opt := opt // Capture loop variable
			runOpts[i] = func(cfg *runConfig) { opt.applyRun(cfg) }
		}
		return g.executeWithOptions(ctx, input, runOpts)
	}

	return g.applyRunMiddleware(coreRun)(ctx, input)
}

// Resume continues from the latest checkpoint. Supply one [WithApproval] or
// [WithResumeValue] per pending node, using the PauseID shown to the reviewer.
// The host must authorize the reviewer and serialize calls for a run ID.
func (g *Graph) Resume(ctx context.Context, runID string, opts ...ResumeOption) iter.Seq2[message.Message, error] {
	// Build the core run function (Resume uses zero input)
	coreRun := func(ctx context.Context, _ []message.Message) iter.Seq2[message.Message, error] {
		runOpts := make([]runOption, 0, len(opts)+1)
		runOpts = append(runOpts, func(cfg *runConfig) { cfg.resuming = true; cfg.runID = runID })
		for _, opt := range opts {
			opt := opt // Capture loop variable
			runOpts = append(runOpts, func(cfg *runConfig) { opt.applyResume(cfg) })
		}

		return g.executeWithOptions(ctx, nil, runOpts)
	}

	// Resume always uses nil input
	return g.applyRunMiddleware(coreRun)(ctx, nil)
}

// buildExecutorConfig creates the executor configuration from the compiled graph.
func (g *Graph) buildExecutorConfig() *ExecutorConfig {
	// Build nodes map - types are already correct
	nodes := make(map[string]ExecutorNode, len(g.nodes))
	for name, n := range g.nodes {
		nodes[name] = ExecutorNode{
			Name:    n.name,
			Fn:      n.fn,
			Targets: n.targets,
		}
	}

	// Build interrupt lookup maps
	interruptsBefore := make(map[string]*interruptConfig)
	interruptsAfter := make(map[string]*interruptConfig)
	for _, ip := range g.interrupts {
		if ip.before {
			interruptsBefore[ip.nodeName] = ip.config
		} else {
			interruptsAfter[ip.nodeName] = ip.config
		}
	}

	// Build key registry for reducers
	registry := NewKeyRegistry()
	for _, key := range g.keys {
		registry.Register(key.Name(), key.ReducerFunc())
	}

	return &ExecutorConfig{
		Execution: ExecutionConfig{
			Nodes:          nodes,
			EntryPoints:    g.entryPoints,
			NodeMiddleware: g.nodeMiddleware,
			KeyRegistry:    registry,
		},
		Checkpoint: CheckpointConfig{
			Workflow:     g.workflow,
			Checkpointer: g.checkpointer,
			RunID:        g.runID,
		},
		Interrupt: InterruptConfig{
			Before: interruptsBefore,
			After:  interruptsAfter,
		},
	}
}

// InterruptError signals that execution has paused for approval.
type InterruptError struct {
	// PauseID identifies the group, even when a loop revisits the same node.
	PauseID  string
	NodeName string
	Pending  []string
	Before   bool
}

func (e *InterruptError) Error() string {
	if e.Before {
		return "graph: interrupt before node " + e.NodeName
	}
	return "graph: interrupt after node " + e.NodeName
}

// runConfig holds runtime configuration.
type runConfig struct {
	checkpoint         *checkpoint.Checkpoint
	approvals          map[string]*ApprovalResponse
	pauseID            string
	optionErr          error
	continuation       *int64
	answers            map[string]string
	answered           []string
	stateUpdates       map[string]any
	managedValues      *ManagedValueRegistry
	runID              string
	maxConcurrency     int
	turn               checkpoint.Turn
	checkpointInterval int
	committedOnly      bool
	resuming           bool // true when resuming without new input
	roots              []string
	initialStep        int64
}

// runOption is the internal option type used by all option types.
type runOption func(*runConfig)

// RunOption is an option that can be passed to Run().
type RunOption interface {
	applyRun(*runConfig)
}

// ResumeOption is an option that can be passed to Resume().
type ResumeOption interface {
	applyResume(*runConfig)
}

// runOnlyOption is for options that only work with Run().
type runOnlyOption struct {
	fn runOption
}

func (o runOnlyOption) applyRun(cfg *runConfig) {
	o.fn(cfg)
}

// resumeOnlyOption is for options that only work with Resume().
type resumeOnlyOption struct {
	fn runOption
}

func (o resumeOnlyOption) applyResume(cfg *runConfig) {
	o.fn(cfg)
}

// SharedOption implements both RunOption and ResumeOption interfaces.
// This allows common options (like WithMaxConcurrency) to work with both
// Run() and Resume() without explicit conversion.
type SharedOption func(*runConfig)

// Implement RunOption interface
func (s SharedOption) applyRun(cfg *runConfig) {
	s(cfg)
}

// Implement ResumeOption interface
func (s SharedOption) applyResume(cfg *runConfig) {
	s(cfg)
}

// -----------------------------------------------------------------------------
// Resume-only options (can only be used with Resume)
// -----------------------------------------------------------------------------

// WithCheckpoint supplies a trusted snapshot to a graph without a configured
// store. The host is responsible for freshness and exclusive access.
func WithCheckpoint(cp *checkpoint.Checkpoint) ResumeOption {
	return resumeOnlyOption{fn: func(cfg *runConfig) { cfg.checkpoint = cp }}
}

// WithResumeValue approves a pending input node and writes its answer.
// Declare the key with [WithInputKey]. Pass the ID displayed to the reviewer.
func WithResumeValue(pauseID, nodeName, key string, value any) ResumeOption {
	return resumeOnlyOption{fn: func(cfg *runConfig) {
		cfg.addDecision(pauseID, nodeName, &ApprovalResponse{
			Decision: ApprovalApproved,
			Reason:   "Input supplied via WithResumeValue",
		})
		if cfg.answers == nil {
			cfg.answers = make(map[string]string)
		}
		cfg.answers[nodeName] = key
		if cfg.stateUpdates == nil {
			cfg.stateUpdates = make(map[string]any)
		}
		if _, exists := cfg.stateUpdates[key]; exists {
			cfg.optionErr = errors.New("graph: duplicate resume key")
		}
		cfg.stateUpdates[key] = value
	}}
}

// WithApproval submits one decision for a node in a pending group.
// A delayed decision for a previous visit fails with [ErrStaleApproval].
func WithApproval(pauseID, nodeName string, approval *ApprovalResponse) ResumeOption {
	return resumeOnlyOption{fn: func(cfg *runConfig) {
		cfg.addDecision(pauseID, nodeName, approval)
	}}
}

func (cfg *runConfig) addDecision(id, node string, response *ApprovalResponse) {
	if id == "" || (cfg.pauseID != "" && cfg.pauseID != id) {
		cfg.optionErr = ErrStaleApproval
		return
	}
	if response == nil || cfg.approvals[node] != nil {
		cfg.optionErr = errors.New("graph: missing or duplicate approval")
		return
	}
	cfg.pauseID = id
	if cfg.approvals == nil {
		cfg.approvals = make(map[string]*ApprovalResponse)
	}
	decision := *response
	decision.Annotations = maps.Clone(response.Annotations)
	cfg.approvals[node] = &decision
}

// -----------------------------------------------------------------------------
// Run-only options (can only be used with Run)
// -----------------------------------------------------------------------------

// WithRunID sets the run ID for checkpointing when starting a new execution.
// This is a Run-only option.
//
// Example:
//
//	compiled.Run(ctx, input, graph.WithRunID("workflow-123"))
func WithRunID(id string) RunOption {
	return runOnlyOption{fn: func(cfg *runConfig) {
		cfg.runID = id
	}}
}

// WithInitialValue sets an initial state value when starting graph execution.
// This is a Run-only option.
//
// Example:
//
//	compiled.Run(ctx, messages,
//	    graph.WithInitialValue(agent.SessionIDKey, "session-123"),
//	)
func WithInitialValue[T any](key Key[T], value T) RunOption {
	return runOnlyOption{fn: func(cfg *runConfig) {
		if cfg.stateUpdates == nil {
			cfg.stateUpdates = make(map[string]any)
		}
		cfg.stateUpdates[key.Name()] = value
	}}
}

// -----------------------------------------------------------------------------
// Shared options (can be used with both Run and Resume)
// -----------------------------------------------------------------------------

// WithManagedValues attaches ephemeral runtime values to the graph execution.
// This option works with both Run and Resume.
//
// Example:
//
//	compiled.Run(ctx, input, graph.WithManagedValues(apiKeyMV))
//	compiled.Resume(ctx, runID, graph.WithManagedValues(apiKeyMV))
func WithManagedValues(values ...ManagedValue) SharedOption {
	return func(cfg *runConfig) {
		if cfg.managedValues == nil {
			cfg.managedValues = NewManagedValueRegistry()
		}
		for _, v := range values {
			cfg.managedValues.register(v)
		}
	}
}

// WithCommittedOnly omits transient Scope.Stream output from the iterator.
// Each successful step still publishes its replies. Check the final error
// before treating the whole turn as complete.
func WithCommittedOnly() SharedOption {
	return func(cfg *runConfig) { cfg.committedOnly = true }
}

// WithMaxConcurrency sets the maximum number of nodes that can execute in parallel.
// This option works with both Run and Resume.
func WithMaxConcurrency(n int) SharedOption {
	return func(cfg *runConfig) {
		cfg.maxConcurrency = n
	}
}

// WithMaxIterations lowers the turn's superstep ceiling. Resume cannot
// replenish spent steps. Use [PregelExecutor.WithMaxSteps] to set a higher
// ceiling at construction. A nonpositive value is ignored.
func WithMaxIterations(n int) SharedOption {
	return func(cfg *runConfig) {
		if n > 0 {
			cfg.turn.Limit = min(cfg.turn.Limit, n)
		}
	}
}

// WithCheckpointInterval sets the regular save interval in graph steps.
// Reviews, exhausted budgets and completed turns can force an earlier save.
func WithCheckpointInterval(interval int) SharedOption {
	return func(cfg *runConfig) {
		if interval > 0 {
			cfg.checkpointInterval = interval
		}
	}
}
