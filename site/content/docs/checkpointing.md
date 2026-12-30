+++
title = "Checkpointing, human approval and recovery"
description = "Save the complete state and the next nodes. A decision after a completed node continues at its successors."
weight = 100
[extra]
group = "Data and state"
example = "human_approval"
+++

## Configure storage

Configure the builder before calling `Build`. Use a fresh run ID for each independent job. A persistent `Run` checks the store and returns `graph.ErrRunExists` if the ID already has saved progress.

```go
store := checkpoint.NewInMemoryCheckpointer()
builder.WithCheckpointer(store, "order-7").InterruptBefore("ship")
g, err := builder.Build()
if err != nil {
    return err
}
_, err = graph.Collect(g.Run(ctx, input))
var pause *graph.InterruptError
if !errors.As(err, &pause) {
    return err
}
```

An in-memory store disappears when its process exits. For a restart use
`sqlcp.NewSQLiteCheckpointer(ctx, db)` with the package
`github.com/hupe1980/agentmesh/checkpoint/sql` imported as `sqlcp`.
[The SQLite test](https://github.com/hupe1980/agentmesh/blob/v0.1.0/integration_test/durable_test.go) closes and reopens
the database, reconstructs the graph and checks message text and a large integer.

## Request human approval and resume

Read the pending request with `store.Load(ctx, "order-7")`. Authorize the reviewer
and confirm that the displayed request is still current under a single-writer
lock. Supply all decisions for a parallel pause together. This fragment assumes
one pending node called `ship` and an affirmative decision from the reviewer.

```go
decision := &graph.ApprovalResponse{
    Decision: graph.ApprovalApproved,
    User: reviewerID,
}
_, err = graph.Collect(g.Resume(ctx, "order-7", graph.WithApproval(pause.PauseID, "ship", decision)))
return err
```

| Situation | Outcome |
| --- | --- |
| Delayed decision for an old pause | `graph.ErrStaleApproval`. Reload the request for a fresh review |
| Missing decision | Another `*graph.InterruptError` listing pending nodes |
| `graph.ApprovalRejected` | `graph.ErrApprovalRejected`. The protected action does not start. The saved pause remains available for review |
| Before-pause approved | Run the saved group, including unguarded siblings |
| After-pause approved | Continue at the saved successors |
| Completed run | No work or messages on ordinary resume |
| Missing run | `graph.ErrCheckpointNotFound` |
| Store fails | A wrapped error by default. Saving a pause is mandatory |

Keep the ID from the request the reviewer saw. Fetching a new ID at submission time
could apply an old answer to a different action. In a loop, each review gets a
fresh ID. With a configured store, `Resume` always loads the latest snapshot.
Use `WithCheckpoint` only when the host manages its own snapshots. Never accept a raw checkpoint or run ID as proof of identity.
`WithResumeValue(pause.PauseID, "ask", "city", "Paris")` writes an input **and
approves** its node. If the answer activates another guard, review the expanded
group together. `WithStateUpdates` applies only to unpaused runs. Supplying updates on a completed
run intentionally starts a new turn from the entry points.

## Recover a failed review

Before running an after-guard, a configured store saves the completed nodes
and pending writes. This also happens for nodes without updates and between
scheduled checkpoints. If the guard fails, call `Resume` without edits. The
runtime restores the post-action state and runs the guard again. Successors
wait for any required approval. Make guards safe to repeat.

A failed save is an error. Reconcile any external effect that may have occurred
before the last successful save. Apply `WithStateUpdates` only after a step is
committed and any review has been resolved.

## Recover a shipment after a process exit

Give each logical shipment a stable business key such as `order-7/shipment-1`.
Save that key in a planning step. In the next step send the key with the shipping
request. The shipping service must record the key and the shipment together,
return the existing receipt on an identical retry and reject a different request
under the same key. A second shipment needs a new key.

The [recovery test](https://github.com/hupe1980/agentmesh/blob/v0.1.0/integration_test/process_recovery_test.go)
stops a process at four points. A separate SQLite file stands in for the
shipping service. These are counts after the replacement process finishes.

| Exit point | Requests | Shipments |
| --- | ---: | ---: |
| Before dispatch | 1 | 1 |
| After acceptance, before the next save | 2 | 1 |
| After saving pending writes | 1 | 1 |
| After the final commit | 1 | 1 |
| After acceptance, with deduplication disabled | 2 | 2 |

```sh
go test -count=1 -run 'Test(ProcessRecovery|ShipmentBindsPayloadToReceipt)' ./integration_test
```

The fixture saves the destination, quantity and business key before dispatch.
Reusing the key with a different destination or quantity returns a conflict
and leaves the original receipt intact. A new shipment needs a new key.
If the service cannot deduplicate, check its records before retrying. A pause ID
identifies a review and can change independently of the shipment.

## Triage pending reviews

`ListPendingApprovals` returns at most one group per run. Only the newest step
can qualify. Groups sort by the earliest pending request, with the checkpoint
time as a fallback. Undated groups come last. Run IDs break ties. Encrypted
readers sort after decryption.

SQL filters current pending rows. DynamoDB scans keys and pending flags, then
reloads each candidate. Keep scans off the request path. A queue can change
while you read it. Authorize the reviewer and verify the current pause before
submitting a decision.

## Store and inspect history

- Use one writer per run and a fresh table or namespace. A run ID must contain
  1–1,020 UTF-8 bytes with no NUL. Case and trailing spaces matter.
- SQL replaces the payload and pending flag together at `(run_id, superstep)`.
  Reopen a graph with matching node names and typed keys.
- `List` returns newest steps first. `LoadAtSuperstep` reads a single step.
  `GetApprovalHistory` collects saved decisions. Log rejected attempts separately.
- DynamoDB deletes oldest steps first. If deletion stops midway, retry under
  the same writer. History may be shorter. Earlier pauses stay superseded.
- Encrypted readers require protected records. AWS KMS wraps a per-record data
  key and Vault uses transit. Run ID, step, timestamp and pending status remain
  visible to the store.
