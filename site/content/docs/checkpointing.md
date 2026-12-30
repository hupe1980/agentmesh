+++
title = "Checkpointing, human approval and recovery"
description = "Save a workflow, review exact tool arguments and resume at the next safe step after a restart."
weight = 100
[extra]
group = "Data and state"
example = "human_approval"
+++

## Configure storage

Configure the builder before calling `Build`. Use a fresh run ID for each independent job. A persistent `Run` checks the store and returns `graph.ErrRunExists` if the ID already has saved progress.

```go
store := checkpoint.NewInMemoryCheckpointer()
builder.WithWorkflow("orders", 1).WithCheckpointer(store, "order-7").InterruptBefore("ship")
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

Keep the workflow name and revision stable across compatible deployments.
Change the revision when state, routes, guard rules or actions change.
A mismatch returns `graph.ErrIncompatibleCheckpoint` before any node runs.

For recovery after a process exit, use a durable store such as
`sqlcp.NewSQLiteCheckpointer(ctx, db)`. Import `checkpoint/sql` as `sqlcp`.
The in-memory store lasts only for the life of the process.

## How many steps remain after resume?

A parallel group costs one step. With a limit of three, pausing after the
model requests a tool leaves two steps for the batch and the final answer.

`graph.WithMaxIterations(n)` can lower the saved ceiling. A larger value
cannot replenish it. At the limit the graph saves progress even between
scheduled checkpoints. A review of completed work can still finish. Pending
successors return `pregel.ErrMaxIterationsExceeded` before dispatch.

`Continue` starts a fresh allowance on a finished run. Count external requests,
retries, child graphs and token use separately.

## Request human approval and resume

Authorize the reviewer. Under a single-writer lock, confirm that the displayed
request is current with `store.Load(ctx, "order-7")`. Submit all decisions for
a parallel pause together. This example approves one pending node.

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

Use the pause ID the reviewer saw. Fetching a new ID at submission time
could approve a different action. With a configured store, `Resume` loads
the latest snapshot. Use `WithCheckpoint` only for host-managed snapshots.

## Review agent tools

Pass `agent.WithToolReview` to `agent.NewReAct`. Provide the store, a
`checkpoint.Workflow` and an `Authorize` function. Start the job with
`graph.WithRunID("order-7")`. Each proposed tool batch pauses before the first call.

1. Authenticate the reviewer and load the authorized run. Use `agent.PendingToolCalls(cp)`
   to display **every** call ID, name and argument string in order. Retain the displayed pause ID.
2. Submit one decision with `graph.WithApproval(cp.PauseID, cp.PausedNodes[0], decision)`.
   Rejection blocks this attempt. The host decides whether to close the request permanently.
3. The host policy runs again before dispatch. Return an error for disallowed calls.
   For allowed calls return a stable, non-secret scope and tool revision, such as
   `shop-7/label-v2`. A changed scope, definition or request invalidates approval.

Reviewed calls run sequentially. Reconcile earlier effects if a later call
fails. Protect checkpoint contents and keep credentials out of arguments.
[Run the offline example](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/reviewed_tools/main.go).

## Collect input or start a new turn

Register a typed key, then declare it on the waiting node with
`builder.InterruptBefore("ask", graph.WithInputKey(city))`. Supply
`graph.WithResumeValue(pause.PauseID, "ask", city.Name(), "Paris")` on resume.
The answer approves that input node only. If the same group includes an action,
review it under the new pause ID after the answer is applied.

To start a new turn, read the finished checkpoint under the run's writer lock.
Use `g.Continue(ctx, runID, cp.Superstep, map[string]any{city.Name(): "Rome"})`.
Consume its iterator. A stale step, unfinished head or empty input returns
`graph.ErrInvalidContinuation`. The step protects against a delayed request
after the next save. A crash before that save can still repeat work. Never
reuse a deleted run ID.

## Recover a failed review

The store saves completed nodes and pending writes before evaluating an
after-guard. If the guard fails, call `Resume` without edits. The runtime
rechecks the guard on restored state without repeating the completed group.
Make guards safe to repeat. If a save fails, reconcile external effects first.

## Recover a shipment after a process exit

Give each logical shipment a stable business key such as `order-7/shipment-1`.
Save that key in a planning step. In the next step send the key with the shipping
request. The shipping service must record the key and the shipment together,
return the existing receipt on an identical retry and reject a different request
under the same key. A second shipment needs a new key.

A crash between acceptance and the next save can produce two requests.
In the [process recovery test](https://github.com/hupe1980/agentmesh/blob/v0.2.0/integration_test/process_recovery_test.go),
the receiver creates one shipment with deduplication and two without it.
The pause ID identifies a review and can change independently of the shipment.

## Triage pending reviews

`ListPendingApprovals` shows at most one group per run, ordered by the
earliest pending request. Only the latest step qualifies. DynamoDB scans
keys and pending flags, so keep listing off the request path. Recheck
the current pause before accepting a decision.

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
