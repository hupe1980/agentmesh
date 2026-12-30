# Resume a scheduled follow-up

Save a deadline in a temporary SQLite database, close it and inspect the job after reopening. This example needs cgo and a C compiler.

```sh
go run ./examples/scheduled_followup
```

A test clock advances to 2 January 2030 at 12:00 UTC. The program prints `Check the delivery status.` without sleeping. In a service, authorize the job and hold its writer lock through each resume.

[Source](main.go) · [Guide](../../site/content/docs/checkpointing.md#schedule-a-follow-up)
