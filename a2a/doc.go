// Package a2a connects graph workflows to Agent2Agent clients and servers.
//
// [NewExecutor] and [NewStreamingExecutor] adapt compiled graphs to server
// execution. [NewClient] discovers an agent from a card. Validate the remote
// endpoint and choose transport credentials before sending messages. See
// examples/a2a_integration for a loopback setup.
package a2a
