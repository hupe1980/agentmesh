# Review an order label before printing

Run `go run ./examples/reviewed_tools` from the repository root. The scripted
model proposes one call. The host displays the saved batch, simulates approval
and rechecks permission before the tool prints the order number.

```text
Review first label {"order":"7"}
Printed 7
```

In a service, authenticate the reviewer and keep the pause ID they saw.
Bind the approval to the authorized job and tool revision. Use a persistent
checkpointer if the process can restart while waiting.

[Source](main.go) · [Review guide](../../site/content/docs/checkpointing.md#review-agent-tools)
