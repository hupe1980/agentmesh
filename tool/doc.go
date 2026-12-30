// Package tool exposes operations to models and dispatches requested calls.
//
// [NewFuncTool] derives a schema from a typed input. Validate business rules
// and authorize the requested operation inside trusted code. A schema
// describes input shape and does not grant permission.
//
// Build a [Registry] and supply one distinct ID and one JSON object per
// call. The built-in executors run [ValidateCalls] before invoking any tool.
// Failed validation returns a batch error and no results.
//
// Use [NewSequentialExecutor] for dependent operations. For independent
// calls, use [NewParallelExecutor] with [WithMaxConcurrency]. Check both the
// batch error and ordered results. [ErrSkipped] means the call never ran.
// [ErrOutcomeUnknown] means a remote effect might have completed despite a
// local interruption. Reconcile such writes before retrying them.
package tool
