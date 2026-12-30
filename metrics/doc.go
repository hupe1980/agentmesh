// Package metrics defines instrumentation interfaces for workflow operations.
//
// Keep labels bounded. Node names and outcomes work well. Use traces or
// application logs for individual run IDs. The opentelemetry subpackage
// integrates with a host meter.
package metrics
