// Package checkpoint stores graph snapshots and pending decisions.
//
// A [Checkpoint] records state, pending writes, the next nodes and the phase
// of a pause. Set a [Workflow] name and revision on the graph before saving.
// The graph checks that identity before restoring typed state.
// Recreate required managed resources on resume. A run must have one writer
// and a unique ID. [ValidateRunID] checks the portable key format.
// [Checkpointer.ListPendingApprovals] returns current groups in request order.
//
// Use [NewInMemoryCheckpointer] for process-local runs. The sql and dynamodb
// subpackages provide durable storage. [NewEncryptedCheckpointer] wraps a
// store and rejects plaintext. Protect keys and access to run metadata
// separately.
//
// The store cannot commit an external action atomically with a snapshot.
// Deduplicate side effects in the application or downstream service.
package checkpoint
