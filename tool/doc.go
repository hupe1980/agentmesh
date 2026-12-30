// Package tool exposes operations to models and dispatches requested calls.
//
// [NewFuncTool] derives a schema from a typed input. Validate business rules
// and authorize the requested operation inside trusted code. A schema
// describes input shape and does not grant permission.
//
// Use sequential execution for dependent operations. For independent calls,
// cap concurrency and propagate the caller's context. Match results to calls
// by ID. An external system can complete a request even when its caller
// observes a timeout.
package tool
