// Package pregel runs vertex programs in bulk synchronous parallel rounds.
//
// A vertex reads messages from the preceding round. The runtime stages
// outgoing messages until the active vertices succeed. A scheduler orders work
// within a round. Worker completion order is independent of that scheduling
// order.
//
// Create a runtime with [NewRuntime]. Range over Run and check each error.
// Stop iteration to cancel cooperative work. Seed messages between runs. Give
// each independent computation its own runtime and mailbox namespace.
package pregel
