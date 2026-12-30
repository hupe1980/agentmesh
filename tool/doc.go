// Package tool exposes operations to models and dispatches requested calls.
//
// [NewFuncTool] derives a schema from a typed input. Validate business rules
// and authorize the requested operation inside trusted code. A schema
// describes input shape and does not grant permission.
//
// Build a [Registry] and supply one distinct ID and one JSON object per
// call. The built-in executors run [ValidateCalls] before invoking any tool.
// Failed validation returns a batch error and no results. A standalone
// executor leaves batch size limits to its caller.
//
// [HandoffToAgent] runs a worker once per task. Check the returned error
// before using its answer. A parent can request multiple handoffs.
//
// Use [NewSequentialExecutor] for dependent operations. For independent
// calls, use [NewParallelExecutor] with [WithMaxConcurrency]. Check both the
// batch error and ordered results. Check [ErrOutcomeUnknown] first. A remote
// effect might have completed, so reconcile such writes before retrying.
// Otherwise [ErrSkipped] means the executor never invoked that call.
package tool
