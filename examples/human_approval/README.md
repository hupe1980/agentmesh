# Review a shipping request

Pause before the shipping step and inspect the saved task. Each command starts a new job. No shipment is sent.

```sh
go run ./examples/human_approval
go run ./examples/human_approval deny
```

Approval resumes the graph. `Reject` ends the whole job. To defer, leave the pause pending.
Authorize the reviewer in the host, serialize writers per run and keep the original pause ID with the displayed action.

[Source](main.go) · [Guide](../../site/content/docs/checkpointing.md)
