package checkpoint

import (
	"context"
	"time"
)

// PendingWrite represents a state update that has been produced by a node
// but not yet applied to the graph state. This enables two-phase commit semantics
// for checkpointing: save pending writes before applying them, allowing for
// fine-grained interrupts and human review before state changes take effect.
//
// Use cases:
//   - Interrupt after node execution, before state application
//   - Human review of pending changes before committing
//   - Transactional semantics (all-or-nothing updates)
//   - Audit trail of what was written vs what was applied
type PendingWrite struct {
	// NodeName is the node that produced this write
	NodeName string `json:"nodeName"`

	// Channel is the state channel being updated
	Channel string `json:"channel"`

	// Value is the update value to be applied
	Value any `json:"value"`

	// Timestamp when this write was created
	Timestamp time.Time `json:"timestamp"`
}

// ManagedValueDescriptor captures metadata about managed values that must be
// rehydrated before a checkpoint can be resumed. These descriptors allow the
// graph runtime to verify that required managed values are provided again
// during restore and to detect mismatched factories/configurations.
type ManagedValueDescriptor struct {
	// Name is the unique identifier for the managed value.
	Name string `json:"name"`

	// Required indicates whether the managed value must be provided when resuming
	// from the checkpoint. Optional managed values can be omitted during resume.
	Required bool `json:"required,omitempty"`
}

// Workflow identifies compatible application code and state. A revision is
// independent of the checkpoint format and the run's current step.
type Workflow struct {
	Name     string `json:"name"`
	Revision uint64 `json:"revision"`
}

// Turn records the step immediately before entry and the maximum number
// of completed groups allowed in this turn. A pause consumes no extra step.
type Turn struct {
	StartStep int64 `json:"startStep"`
	Limit     int   `json:"limit"`
}

// Checkpoint represents a snapshot of graph execution state at a specific point in time.
// It captures all information needed to resume execution from that point.
type Checkpoint struct {
	Workflow Workflow `json:"workflow"`
	Turn     Turn     `json:"turn"`

	// AnsweredNodes records input already supplied to a frontier awaiting review.
	AnsweredNodes []string `json:"answeredNodes,omitempty"`
	// PendingDecision indexes encrypted snapshots without exposing node names.
	PendingDecision bool `json:"pendingDecision,omitempty"`
	// RunID uniquely identifies the execution run
	RunID string `json:"runID"`

	// Superstep is the BSP superstep number when this checkpoint was created
	Superstep int64 `json:"superstep"`

	// Version records the graph round. Replacement writes at one step share a version.
	Version uint64 `json:"version"`

	// Timestamp when the checkpoint was created
	Timestamp time.Time `json:"timestamp"`

	// Signature is an HMAC-SHA256 signature of the checkpoint data for integrity verification.
	// When signing is enabled, this field is populated during Save() and verified during Load().
	// An empty signature indicates the checkpoint was saved without signing enabled.
	Signature []byte `json:"signature,omitempty"`

	// State contains all channel values including message history (via MessagesKey),
	// conversation state, and any custom state registered with the state manager.
	// Message history is stored in state, not as a separate Messages field.
	State map[string]any `json:"state"`

	// NextNodes is the complete, deduplicated frontier for the next round.
	NextNodes []string `json:"nextNodes,omitempty"`
	// Finished distinguishes a terminal snapshot from an initial state.
	Finished bool `json:"finished,omitempty"`
	// PauseAfter indicates the paused actions have already completed.
	PauseAfter bool `json:"pauseAfter,omitempty"`

	// CompletedNodes records the vertices that produced this snapshot.
	CompletedNodes []string `json:"completedNodes"`

	// PauseID identifies one review of the entire paused group.
	PauseID string `json:"pauseID,omitempty"`

	// PausedNodes tracks which nodes are paused (e.g., waiting for human input).
	// Critical for human-in-the-loop workflows: resume from the exact pause point.
	PausedNodes []string `json:"pausedNodes,omitempty"`

	// PendingWrites are state updates produced by nodes but not yet applied.
	// Used for two-phase commit: checkpoint after node execution but before
	// state application. Enables fine-grained interrupts and human review.
	// When resuming, these writes are applied first before continuing execution.
	PendingWrites []PendingWrite `json:"pendingWrites,omitempty"`

	// Committed indicates whether PendingWrites have been applied to state.
	// Two-phase commit protocol:
	//   1. Save checkpoint with PendingWrites (Committed=false)
	//   2. Apply PendingWrites to state
	//   3. Update checkpoint (Committed=true)
	// On resume: only apply PendingWrites if Committed=false to prevent double-application.
	Committed bool `json:"committed"`

	// Metadata for custom checkpoint annotations
	Metadata map[string]any `json:"metadata,omitempty"`

	// ApprovalMetadata tracks approval workflow state for human-in-the-loop workflows.
	// This field enables:
	//   - Tracking which nodes are awaiting approval
	//   - Recording approval decision history for audit/compliance
	//   - Querying checkpoints by approval status
	//   - Implementing approval timeouts and SLAs
	ApprovalMetadata *ApprovalMetadata `json:"approvalMetadata,omitempty"`

	// ManagedValues captures the managed value descriptors that were registered
	// when the checkpoint was taken. These descriptors allow the runtime to
	// verify that all required managed values are reattached and rehydrated before
	// resuming execution.
	ManagedValues []ManagedValueDescriptor `json:"managedValues,omitempty"`
}

// ApprovalMetadata captures approval workflow information in a checkpoint.
// This enables approval queues, audit trails, and timeout enforcement.
type ApprovalMetadata struct {
	// PendingApprovals maps node name to approval request details.
	// Nodes in this map are waiting for human approval before continuing.
	PendingApprovals map[string]*PendingApproval `json:"pendingApprovals,omitempty"`

	// ApprovalHistory contains accepted decisions saved at this step.
	// Used for audit trails and compliance reporting.
	ApprovalHistory []ApprovalRecord `json:"approvalHistory,omitempty"`

	// GuardReasons maps node name to the reason approval was required.
	// Stored separately for quick access without parsing approval details.
	GuardReasons map[string]string `json:"guardReasons,omitempty"`
}

// PendingApproval represents an active approval request for a node.
// This information is used by approval dashboards and timeout enforcement.
type PendingApproval struct {
	// NodeName is the node requiring approval
	NodeName string `json:"nodeName"`

	// Reason explains why approval is needed (from ApprovalGuard)
	Reason string `json:"reason"`

	// RequestedAt is when the approval was first requested
	RequestedAt time.Time `json:"requestedAt"`

	// TimeoutAt is when the approval request expires (nil if no timeout)
	TimeoutAt *time.Time `json:"timeoutAt,omitempty"`

	// RequiredState is a snapshot of relevant state for review.
	// This allows approval UIs to show context without loading the full checkpoint.
	RequiredState map[string]any `json:"requiredState,omitempty"`
}

// ApprovalRecord is an immutable record of an approval decision.
// These records form the audit trail for compliance and debugging.
type ApprovalRecord struct {
	// PauseID links this decision to the request the reviewer saw.
	PauseID string `json:"pauseID"`

	// NodeName is the node that was approved/rejected
	NodeName string `json:"nodeName"`

	// Decision is the approval outcome.
	Decision string `json:"decision"`

	// Reason is the human's explanation for their decision
	Reason string `json:"reason"`

	// User identifies who made the approval decision
	User string `json:"user"`

	// Timestamp when the decision was made
	Timestamp time.Time `json:"timestamp"`

	// StateEdits contains state modifications if decision was EDIT
	StateEdits map[string]any `json:"stateEdits,omitempty"`

	// Annotations contains custom metadata about the approval
	Annotations map[string]any `json:"annotations,omitempty"`
}

// Checkpointer defines the interface for checkpoint persistence.
// Implementations can use any storage backend (in-memory, SQLite, PostgreSQL, Redis, etc.)
//
// Thread-Safety Requirements:
//
// All methods MUST be safe for concurrent access from multiple goroutines.
// This is critical because:
//   - Graph execution may checkpoint from multiple parallel nodes
//   - Background checkpoint savers may run concurrently with execution
//   - Human-in-the-loop workflows may query checkpoints while execution continues
//
// Implementations MUST ensure:
//   - Save() can be called concurrently with Load(), List(), and other Save() calls
//   - Load() operations are safe during concurrent Save() operations
//   - All methods properly synchronize access to shared state (use mutexes, atomic operations, or rely on database transaction isolation)
//
// Performance Considerations:
//   - Prefer RWMutex over Mutex when possible (allow concurrent reads)
//   - Database implementations inherit thread-safety from database/sql package (sql.DB is thread-safe)
//   - Deep copy mutable data returned to callers to prevent data races
type Checkpointer interface {
	// Save persists a checkpoint for the given run ID.
	// Must be safe to call concurrently with other Checkpointer methods.
	// Returns error if save fails.
	Save(ctx context.Context, checkpoint *Checkpoint) error

	// Load retrieves the most recent checkpoint for the given run ID.
	// Must be safe to call concurrently with other Checkpointer methods.
	// Returns nil checkpoint if no checkpoint exists (first run).
	// Returns error if load fails.
	Load(ctx context.Context, runID string) (*Checkpoint, error)

	// List returns all checkpoints for a run ID, ordered by superstep (newest first).
	// Returns empty slice if no checkpoints exist.
	// Returns error if listing fails.
	List(ctx context.Context, runID string) ([]*Checkpoint, error)

	// Delete removes all checkpoints for a run ID.
	// Returns error if deletion fails or no checkpoints found.
	Delete(ctx context.Context, runID string) error

	// LoadAtSuperstep retrieves a checkpoint at a specific superstep.
	// Useful for time-travel debugging.
	// Returns nil if no checkpoint exists at that superstep.
	// Returns error if load fails.
	LoadAtSuperstep(ctx context.Context, runID string, superstep int64) (*Checkpoint, error)

	// ListPendingApprovals returns all checkpoints with pending approvals.
	// Ordered by oldest approval request first (FIFO queue).
	// Used by approval dashboards to show pending work.
	// Returns empty slice if no checkpoints have pending approvals.
	ListPendingApprovals(ctx context.Context) ([]*Checkpoint, error)

	// GetApprovalHistory returns the full approval audit trail for a run.
	// Ordered chronologically (oldest first).
	// Used for compliance reporting and debugging.
	// Returns empty slice if no approvals have been recorded.
	GetApprovalHistory(ctx context.Context, runID string) ([]ApprovalRecord, error)
}
