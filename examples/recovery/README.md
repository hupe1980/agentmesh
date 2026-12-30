# Recover an order after a lost response

Each command starts a new process. A scripted model requests one shipping
label. The graph saves the order in `jobs.db`. A separate SQLite receiver
saves its own receipt in `receipts.db`. Both files live in the directory
you supply. No API credentials or server are needed.

Run from the repository root with Go 1.26.10 or later, CGO enabled and a C
compiler. Start with a private, empty directory.

```sh
dir=$(mktemp -d)
review=$(go run ./examples/recovery "$dir" start)
printf '%s\n' "$review"
id=$(printf '%s\n' "$review" | awk 'NR == 1 {print $2}')
go run ./examples/recovery "$dir" inspect
```

Check the displayed request. Keep the ID from that review for the rest
of the exercise. Inspection omits both the ID and the request.

```text
Review <pause ID>
call-7 label {"order":"7","key":"label-7"}
{"phase":"before_review","superstep":1,"remaining_steps":2}
```

Approve the request and simulate losing the response after the receiver
records it. Read the independent receipt, then check the job again.

```sh
go run ./examples/recovery "$dir" lose-response "$id"
go run ./examples/recovery "$dir" receipt "$id"
go run ./examples/recovery "$dir" inspect
```

```text
{"phase":"reconciliation_required","superstep":1,"remaining_steps":2}
Matched shop-a/label-v1 label-7 {"order":"7","key":"label-7"}
{"phase":"reconciliation_required","superstep":1,"remaining_steps":2}
```

The case stays open until you explicitly close it. Closure rechecks the
displayed occurrence and the receiver's scope, operation key and exact
request. Missing or conflicting evidence keeps the case open.

```sh
go run ./examples/recovery "$dir" close "$id"
go run ./examples/recovery "$dir" inspect
```

Both commands print `{"phase":"closed","superstep":1,"remaining_steps":2}`.
The operator resolved `case-7` outside the workflow. No tool ran again.
For a successful turn, repeat the start block in a fresh directory, then run
`go run ./examples/recovery "$dir" approve "$id"`. The job finishes at step 3.

## What the host owns

- The demo trusts its local directory and fixes the tenant, reviewer, order,
  request and case. A service must authenticate the caller, authorize the
  job before reading it and get these details from trusted business records.
- A local `writer.lock` file serializes all commands except `inspect`. A crash
  can leave the file behind. Verify the worker has stopped and all writes
  have settled before clearing it. Inspection can race a live worker.
- If SQLite loses a closure acknowledgement, the operator reloads the job
  and confirms the same occurrence, reviewer and case. An uncertain result
  needs investigation. Never resend an approved batch to find out what happened.

Run `go test ./examples/recovery` to exercise restarts, stale reviews,
conflicting receipts and failed writes.

[Source](main.go) · [Checkpoint guide](../../site/content/docs/checkpointing.md#inspect-a-job-after-restart)
