// Package redis provides Redis-backed mailboxes for the pregel runtime.
//
// Use [NewMessageBus] with a namespace unique to the computation. The runtime
// coordinates rounds. A mailbox by itself cannot coordinate workers on
// different hosts. Handle backend errors, partial delivery and cleanup
// explicitly.
package redis
