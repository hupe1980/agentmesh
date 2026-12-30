+++
title = "Checkpointing, human approval and recovery"
description = "Save a workflow, review exact tool arguments and resume at the next safe step after a restart."
weight = 100
[extra]
group = "Data and state"
example = "human_approval"
+++

## Configure storage

Use a persistent store to resume a job after a restart. The in-memory store below lasts only for the life of the process. A scheduled deadline uses checkpoint format 4. Other records use format 3. Keep incompatible formats in separate stores.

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

## Inspect a job after restart

Authorize the caller for the run ID first. Rebuild the graph with the same
workflow revision and store. `Inspect` loads the latest checkpoint once,
checks its workflow, position and registered keys, and reports the phase, step, remaining allowance and any saved deadline.
It skips typed state decoding, managed resources, guards and execution.

```go
summary, err := g.Inspect(ctx, runID)
if err != nil {
    return err
}
fmt.Printf("%s at step %d (%d steps left)\n",
    summary.Phase, summary.Superstep, summary.RemainingSteps)
```

| Saved phase | Meaning |
| --- | --- |
| `waiting` | The successor has a saved deadline. It may already be due |
| `frontier` | Successors remain. Dispatch needs a positive step allowance |
| `prepared` | A completed step awaits settlement. Resume can apply its saved writes |
| `before_review` | A group awaits input or approval before execution |
| `after_review` | The group already ran and awaits a decision |
| `denied` | A reviewer ended the job |
| `reconciliation_required` | A reviewed batch may have run. Wait for the worker and check the receiver |
| `closed` | An operator recorded an external resolution |
| `finished` | The turn completed successfully |

Only the latest record controls recovery. An older unresolved batch can
remain in a finished job's history. A missing job returns
`graph.ErrCheckpointNotFound`. Treat incompatible, invalid or failed reads
as errors. A summary can become stale while a worker is running. Before
acting, settle the writer, acquire exclusive ownership and recheck the
original displayed review against the current checkpoint.

[Recover a SQLite job across process exits](https://github.com/hupe1980/agentmesh/blob/v0.3.0/examples/recovery/README.md)
to see how a lost response and a receiver receipt affect closure.

## Schedule a follow-up

Return `graph.Cmd().WaitUntil(due).To("followup")` from a single scheduling
node. Configure checkpoint storage. Use a separate step for parallel work,
reviewed dispatch or an after-review. The deadline applies to the whole next step.

```go
_, err := graph.Collect(g.Resume(ctx, runID))
var wait *graph.WaitError
if errors.As(err, &wait) {
    return scheduleWakeup(runID, wait.Until)
}
return err
```

Handle the same error on the initial `Run`. A committed wait releases the
worker. Your scheduler owns delivery. To recover a missed notification, inspect
known jobs and use `summary.WaitUntil` for `graph.PhaseWaiting`. Authorize the
job and hold its writer lock through each resume. Timers never enter the review queue.

An early resume of a committed wait returns the same UTC deadline without a
write or step. At or after it, normal guards and remaining step limits apply.
Run middleware can still execute. Keep host clocks synchronized. `WithClock`
on the builder allows a controlled clock for tests.
[Try a SQLite restart](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/scheduled_followup).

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
| Defer | Send nothing. The same pause remains pending |
| Deny the group | Call `g.Reject(ctx, runID, pauseID, reviewerID)`. A later bare resume returns `graph.ErrApprovalRejected` |
| Before-pause approved | Run the saved group, including unguarded siblings |
| After-pause approved | Continue at the saved successors |
| Completed run | No work or messages on ordinary resume |
| Missing run | `graph.ErrCheckpointNotFound` |
| Store fails | A wrapped error by default. Saving a pause is mandatory |

`Reject` runs immediately and ends the job. A before-pause stops the whole group,
including unguarded siblings. An after-pause preserves completed effects.
A denied job cannot continue. A repeated decision returns `graph.ErrStaleApproval`.

Use the pause ID the reviewer saw. Fetching a new ID at submission time
could approve a different action. With a configured store, `Resume` loads
the latest snapshot. Use `WithCheckpoint` only for host-managed snapshots.

## Review agent tools

Pass `agent.WithToolReview` to `agent.NewReAct`. Provide the store, a
`checkpoint.Workflow` and an `Authorize` function. Start the job with
`graph.WithRunID("order-7")`. Each proposed tool batch pauses before the first call.
Use [`ValidateBatch`](@/docs/agents.md#review-before-dispatch) to check rules
across calls, such as a single shipment per order.

1. Authorize the operator and job before loading the checkpoint. Display every
   ID, name and argument string from `agent.PendingToolCalls(cp)` in order.
   Keep the displayed pause ID with the decision.
2. To approve, set `decision.User` to the authenticated reviewer ID (1–128 UTF-8 bytes,
   no surrounding whitespace or controls). Submit `graph.WithApproval(cp.PauseID, "tool", decision)`
   on resume. To deny, use `Reject`.
3. The host policy runs again before dispatch. Refuse disallowed calls. For
   allowed calls return a stable, non-secret scope and tool revision such as
   `shop-7/label-v2`. A change to the request, scope or tool invalidates approval.

Reviewed ReAct batches run sequentially. The graph consumes approval in
storage before the first send. Recovery cannot dispatch that batch again.
A crash before sending can leave **zero** effects. A lost response can
leave a completed effect. Give each action its own stable business key.

### Will a review fit in storage?

For a store implementing `checkpoint.SizedStore`, the graph checks room for
denial before exposing a pause and room for outcomes and closure before
consuming tool approval. DynamoDB checks the encoded item locally. Keep
the storage limit and envelope settings stable throughout the job.

`checkpoint.ErrTooLarge` and `checkpoint.ErrSizeUnknown` indicate local
refusals. A store wrapper must forward the size check and include its own
overhead. The built-in wrapper rejects unknown expansion over a declared
limit. A store with no declared limit has no reservation. Existing jobs and
future results can still exceed capacity. Check the latest head and any
receiver receipts before moving an oversized job to larger storage.

## Resolve a stopped batch

Keep a single writer per run through iterator cleanup. Wait for the worker and
any outstanding writes to settle. After `graph.ErrReviewSave`, cancellation or
a crash, reload the latest checkpoint using a live context. A lost acknowledgement
can hide a successful save.

- **Pending** — Recheck the displayed request before accepting a decision.
- **Reconciliation required** — `graph.ErrReconciliationRequired` or a latest
  `cp.Stop.Kind == checkpoint.StopReconcile` means the batch may have run.
  Use `agent.UnresolvedToolCalls(cp)` to match each call to the receiver's records.
  Returned, failed, unknown and skipped describe local execution. If no statuses
  could be saved, every call reads as unknown.
- **Resolved externally** — After checking receipts and settling outstanding work,
  call `g.CloseReview(ctx, runID, cp.Stop.PauseID, reviewerID, "case-7")` once.
  Use an opaque case ID of 1–128 ASCII letters, digits, dots, underscores or hyphens.
  The job stays closed. A bare resume returns `graph.ErrReviewClosed`.

Only the latest head controls recovery. A newer prepared step supersedes the
consumed approval and can resume normally. Older steps may still show the stop.
Protect checkpoints and keep credentials out of arguments.

[Try the offline receipt example](https://github.com/hupe1980/agentmesh/blob/v0.3.0/examples/reviewed_tools/main.go)
with `go run ./examples/reviewed_tools reconcile` from a checkout.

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

In a regular graph node, a crash between acceptance and the next save can produce two requests.
In the [process recovery test](https://github.com/hupe1980/agentmesh/blob/v0.3.0/integration_test/process_recovery_test.go),
the receiver creates one shipment with deduplication and two without it.
The pause ID identifies a review and can change independently of the shipment.

## Triage pending reviews

`ListPendingApprovals` shows at most one group per run, ordered by the
earliest pending request. Only the latest step qualifies. Track jobs awaiting
reconciliation separately by run ID. DynamoDB scans
keys and pending flags, so keep listing off the request path. Recheck
the current pause before accepting a decision.

### Speed up a sparse review queue

On SQLite or PostgreSQL, an administrator can call `store.EnsurePendingIndex(ctx)`
during a maintenance window. Creation can block writers. Repeated setup verifies
the index and returns `sqlcp.ErrPendingIndexConflict` for an incompatible definition.
The index adds write cost and helps most when few rows are pending. Measure with
your own mix of updates and historical pauses before enabling it. Continue to
authorize every job and reload the current head before acting.

## Store and inspect history

- Use one writer per run and a fresh table or namespace. A run ID must contain
  1–1,020 UTF-8 bytes with no NUL. Case and trailing spaces matter.
- SQL replaces the payload and pending flag together at `(run_id, superstep)`.
  Reopen a graph with matching node names and typed keys.
- `List` returns newest steps first. `LoadAtSuperstep` reads a single step.
  `GetApprovalHistory` collects saved decisions. Log stale submissions separately.
- DynamoDB deletes oldest steps first. If deletion stops midway, retry under
  the same writer. History may be shorter. Earlier pauses stay superseded.
- Encrypted readers require protected records. AWS KMS wraps a per-record data
  key and Vault uses transit. Run ID, step, timestamp and pending status remain
  visible to the store.
