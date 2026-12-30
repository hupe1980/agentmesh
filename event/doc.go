// Package event publishes graph and node lifecycle events.
//
// Subscribe to specific event types or omit the type list to receive all
// events. [Bus.Publish] invokes matching handlers and then general handlers
// synchronously. A slow handler delays its publisher. Concurrent publishers
// may call a handler concurrently. Keep handlers short and protect shared data.
//
// [EventReviewDenied] and [EventReviewClosed] describe confirmed stops.
// [EventReconciliationRequired] signals unresolved effects. Their payloads
// contain the review phase and count only. Consult the saved run for details.
//
// A cancelled context suppresses publication. Report handler failures in the
// handler itself. Publishing ignores returned errors.
package event
