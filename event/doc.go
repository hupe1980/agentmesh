// Package event publishes graph and node lifecycle events.
//
// Subscribe to specific event types or omit the type list to receive all
// events. [Bus.Publish] invokes matching handlers and then general handlers
// synchronously. A slow handler delays its publisher. Concurrent publishers
// may call a handler concurrently. Keep handlers short and protect shared data.
//
// A cancelled context suppresses publication. Report handler failures in the
// handler itself. Publishing ignores returned errors.
package event
