// Package viz serves a local workflow inspector.
//
// [NewServer] binds to 127.0.0.1:8080 by default. Register workflows before
// calling Start. Graph state, tool arguments, errors and event histories may
// contain private information. Use trusted data locally and authenticate
// access before sharing the inspector.
//
// [EventStore] retains a bounded number of events per run. Clear runs when
// finished. [StatusDenied] and [StatusClosed] indicate a stopped run.
// [StatusReconciliationRequired] means the host must check external effects.
// These are local observations. Authorize the caller and load the latest
// checkpoint before taking any action.
package viz
