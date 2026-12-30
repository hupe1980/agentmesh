// Package middleware provides reusable middleware for tool executors.
//
// [TimeoutMiddleware] propagates a single deadline through a batch and
// waits for the executor to return. Tools must honor context cancellation.
// [CircuitBreakerMiddleware] rejects work while open and returns a skipped
// result with the original ID and name for each call.
//
// Each admitted batch runs against the current tools. A call ID correlates
// a request and its result within that batch. Put any reuse of pure reads
// inside the tool, after authorization, where the application can check
// freshness and isolate tenants.
// [AuditMiddleware] records batch summaries without request or result data.
package middleware
