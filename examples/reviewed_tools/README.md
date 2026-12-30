# Review an order label

Run from the repository root. Each command starts a separate offline job with a scripted model, an in-memory checkpoint and a simulated printer.

| Command | Result |
| --- | --- |
| `go run ./examples/reviewed_tools defer` | Display the request and leave it pending |
| `go run ./examples/reviewed_tools deny` | End the job before printing |
| `go run ./examples/reviewed_tools approve` | Recheck permission and print once |
| `go run ./examples/reviewed_tools reconcile` | Lose the printer response, compare the saved request with the printer receipt and close the case |

In a service, authenticate the reviewer, authorize the job before loading it and keep one writer through iterator completion. Retain the displayed pause ID. Use durable storage for both the job and the receiving service’s business keys. A lost response is a reason to inspect the receipt.

[Source](main.go) · [Review guide](../../site/content/docs/checkpointing.md#review-agent-tools)
