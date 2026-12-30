# Review a shipping request

The program simulates one reviewer and prints the approved task. No shipment is sent.
The first iterator stops before approval. The second submits the original `PauseID` with
a named decision.

Run from the repository root.

```sh
go run ./examples/human_approval
```

To try denial, change `ApprovalApproved` to `ApprovalRejected`. The run returns
`ErrApprovalRejected` without reaching the shipping step. In a host application
authorize the reviewer, serialize writers per run, and keep the original ID with the
displayed action. A stale response must trigger a new review.

[Source](main.go) · [Guide](../../site/content/docs/checkpointing.md)
